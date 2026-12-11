package coord

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/worktree"
)

type Tip struct {
	Ref    string `json:"ref"`
	Role   string `json:"role"`
	Branch string `json:"branch"`
	Head   string `json:"head"`
}

type Pair struct {
	Left   Tip      `json:"left"`
	Right  Tip      `json:"right"`
	Status string   `json:"status"`
	Files  []string `json:"files,omitempty"`
}

type Comparison struct {
	// Retired counts completed tasks whose branch and checkout are both gone,
	// with no landing receipt. They have no live pair to compare.
	Retired  int      `json:"retired_without_receipt,omitempty"`
	Problems []string `json:"problems"`
	Pairs    []Pair   `json:"pairs"`
}

// Parallel considers only the committed tips of unswept branches in the
// same local repository. No checkout, fetch, commit or branch update.
func Parallel(ctx context.Context, tasks map[string]task.Task, limit int) Comparison {
	var report Comparison
	groups := map[string][]Tip{}
	roots := map[string]os.FileInfo{}
	for _, ref := range slices.Sorted(maps.Keys(tasks)) {
		t := tasks[ref]
		if t.Worktree == "" || t.State != task.Open && t.State != task.Waiting && t.State != task.Done {
			continue
		}
		if err := ctx.Err(); err != nil {
			report.Problems = append(report.Problems, "branch scan interrupted")
			break
		}
		if t.Repo == "" || t.Branch == "" || !filepath.IsAbs(t.Repo) || !filepath.IsAbs(t.Worktree) {
			report.Problems = append(report.Problems, ref+": missing repository or branch")
			continue
		}
		repo := worktree.Resolved(t.Repo)
		if stat, e := os.Stat(repo); e == nil {
			for known, root := range roots {
				if os.SameFile(stat, root) {
					repo = known
					break
				}
			}
			roots[repo] = stat
		}
		head, merged, err := worktree.MergedHead(ctx, repo, t.Branch, t.Base, t.Fork)
		if err == nil && (merged || head == t.Fork && head != "" || head == "" && t.State == task.Done && t.Reached != nil) {
			continue
		}
		if err == nil && head == "" && t.State == task.Done {
			if _, statErr := os.Stat(t.Worktree); os.IsNotExist(statErr) {
				report.Retired++
				continue
			}
		}
		if err != nil || !worktree.IsSHA(head) || worktree.Check(repo, t.Worktree, t.Branch) != nil {
			report.Problems = append(report.Problems, ref+": cannot confirm branch and worktree")
			continue
		}
		groups[repo] = append(groups[repo], Tip{ref, t.Role, t.Branch, head})
	}
	for _, repo := range slices.Sorted(maps.Keys(groups)) {
		tips := groups[repo]
		if len(tips) < 2 {
			continue
		}
		start := len(report.Pairs)
		if err := checkPairs(ctx, repo, tips, limit, &report); err != nil {
			report.Problems = append(report.Problems, fmt.Sprintf("%s: %v", tips[0].Ref, err))
		}
		changed := map[string]bool{}
		for _, tip := range tips {
			head, err := worktree.BranchHead(ctx, repo, tip.Branch)
			if err != nil || head != tip.Head {
				changed[tip.Ref] = true
				report.Problems = append(report.Problems, tip.Ref+": branch changed or unreadable after comparison")
			}
		}
		for i := start; i < len(report.Pairs); i++ {
			p := &report.Pairs[i]
			if changed[p.Left.Ref] || changed[p.Right.Ref] {
				p.Status, p.Files = "unknown", nil
			}
		}
	}
	return report
}

// Run merge-tree in a disposable bare repository that can only see the
// original objects as alternates. No synthetic tree or conflict blob lands
// in the user's object database. Custom merge drivers are out of scope.
func checkPairs(ctx context.Context, repo string, tips []Tip, limit int, r *Comparison) error {
	run := func(dir string, args ...string) ([]byte, error) {
		timeout, cancel := context.WithTimeout(ctx, worktree.Timeout)
		defer cancel()
		cmd := exec.CommandContext(timeout, "git", args...)
		cmd.Dir = dir
		cmd.WaitDelay = time.Second
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0"}
		out, err := cmd.Output()
		if timeout.Err() != nil {
			return nil, timeout.Err()
		}
		return out, err
	}
	if _, err := run(repo, "config", "--get-regexp", `^merge\..*\.driver$`); !exitOne(err) {
		return errors.New("custom or unreadable merge driver configuration")
	}
	objects, err := run(repo, "rev-parse", "--path-format=absolute", "--git-path", "objects")
	if err != nil {
		return errors.New("cannot locate git objects")
	}
	objectPath := strings.TrimSuffix(string(objects), "\n")
	if !filepath.IsAbs(objectPath) || strings.ContainsAny(objectPath, "\r\n") {
		return errors.New("unsupported object directory")
	}
	dir, err := os.MkdirTemp("", "zmina-compare-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	format := "sha1"
	if len(tips[0].Head) == 64 {
		format = "sha256"
	}
	if _, err = run(dir, "init", "--bare", "--quiet", "--template=", "--object-format="+format); err != nil {
		return errors.New("cannot create temporary object directory")
	}
	if err = os.WriteFile(filepath.Join(dir, "objects", "info", "alternates"), []byte(objectPath+"\n"), 0600); err != nil {
		return err
	}
	for i, left := range tips {
		for _, right := range tips[i+1:] {
			if len(r.Pairs) >= limit {
				return fmt.Errorf("pair limit %d reached, raise --limit to inspect the rest", limit)
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if left.Branch == right.Branch || left.Head == right.Head {
				continue
			}
			raw, err := run(dir, "merge-tree", "--write-tree", "--name-only", "--no-messages", "-z", left.Head, right.Head)
			pair := Pair{Left: left, Right: right, Status: "unknown"}
			fields := bytes.Split(bytes.TrimSuffix(raw, []byte{0}), []byte{0})
			if worktree.IsSHA(string(fields[0])) {
				switch {
				case err == nil && len(fields) == 1:
					pair.Status = "clean"
				case exitOne(err) && len(fields) > 1:
					pair.Status = "conflict"
					for _, f := range fields[1:] {
						if len(f) > 0 {
							pair.Files = append(pair.Files, string(f))
						}
					}
					if len(pair.Files) == 0 {
						pair.Status = "unknown"
					}
				}
			}
			if pair.Status == "unknown" {
				r.Problems = append(r.Problems, left.Ref+" and "+right.Ref+": merge-tree unavailable or inconclusive")
			}
			r.Pairs = append(r.Pairs, pair)
		}
	}
	return nil
}

func exitOne(err error) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == 1
}

func (p Pair) String() string {
	var files []string
	for _, f := range p.Files {
		files = append(files, strconv.Quote(f))
	}
	return strings.TrimSpace(fmt.Sprintf("%s · %s %s %.12s + %s %s %.12s %s", p.Status, p.Left.Ref, p.Left.Role, p.Left.Head, p.Right.Ref, p.Right.Role, p.Right.Head, strings.Join(files, ", ")))
}
