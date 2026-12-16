package taskproof

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/iamnikolie/zmina/internal/claim"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// MarksAsked is how many of what is only claimed a review task's text lists.
const MarksAsked = 12

// World is what is so for a task's record: git in the task's repo for commits, the task's worktree for relative paths.
type World struct {
	t        task.Task
	head     string
	headErr  error
	headRead bool
	// Lstat and Readlink look at one path without following a link at its end (os.Lstat, os.Readlink); a test counts the looks.
	Lstat    func(string) (fs.FileInfo, error)
	Readlink func(string) (string, error)
}

func NewWorld(t task.Task) *World {
	return &World{t: t, Lstat: os.Lstat, Readlink: os.Readlink}
}

// repo is the repository to ask git in: the task's repo, else its worktree.
func (w *World) repo() string {
	if w.t.Repo != "" {
		return w.t.Repo
	}

	return w.t.Worktree
}

func (w *World) Commit(name string) (string, error) {
	repo := w.repo()
	if repo == "" {
		return "", errors.New("the task has no repo to look in")
	}

	return worktree.RevParse(repo, name)
}

func (w *World) Where(id string) (string, bool, bool, error) {
	branch := w.t.Branch
	if branch == "" {
		return "", false, false, nil
	}

	if !w.headRead {
		w.headRead = true
		w.head, w.headErr = worktree.Branch(w.repo(), branch)

		if w.headErr == nil && w.head == "" {
			w.headErr = fmt.Errorf("the branch %s is gone", branch)
		}
	}

	if w.headErr != nil {
		return branch, false, false, w.headErr
	}

	on, err := worktree.IsAncestor(w.repo(), id, w.head)
	if err != nil || !on {
		return branch, false, false, err
	}

	before := false
	if worktree.IsSHA(w.t.Fork) {
		before, _ = worktree.IsAncestor(w.repo(), id, w.t.Fork)
	}

	return branch, true, before, nil
}

func (w *World) Exists(p string) (bool, error) {
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return false, err
		}

		p = filepath.Join(home, rest)
	}

	if !filepath.IsAbs(p) {
		base := w.t.Worktree
		if base == "" {
			base = w.t.Repo
		}

		if base == "" {
			return false, errors.New("the task has no worktree to look in")
		}

		if ok, err := w.walk(base); err != nil || !ok {
			if err != nil && strings.Contains(err.Error(), GuardedWords) {
				return false, err
			}

			return false, fmt.Errorf("its worktree %s is gone", base)
		}

		p = filepath.Join(base, p)
	}

	return w.walk(p)
}

// walk says whether the absolute path p is there, one component at a time: each is checked against the guarded places before
// it is looked at (Lstat, never following it), and a symbolic link is read and its target walked in its place. So a link that
// points into a guarded place, at any component, is refused before anything there is touched.
func (w *World) walk(p string) (bool, error) {
	for hops := 0; ; {
		p = filepath.Clean(p)
		if err := NotGuarded(p); err != nil {
			return false, err
		}

		at := string(filepath.Separator)
		rest := strings.Split(strings.TrimPrefix(p, at), string(filepath.Separator))
		relinked := false

		for i, part := range rest {
			if part == "" {
				continue
			}

			next := filepath.Join(at, part)
			if err := NotGuarded(next); err != nil {
				return false, err
			}

			fi, err := w.Lstat(next)

			switch {
			case errors.Is(err, fs.ErrNotExist):
				return false, nil
			case err != nil:
				return false, err
			}

			if fi.Mode()&fs.ModeSymlink == 0 {
				at = next
				continue
			}

			if hops++; hops > 40 {
				return false, fmt.Errorf("too many links in %s", p)
			}

			target, err := w.Readlink(next)
			if err != nil {
				return false, err
			}

			if !filepath.IsAbs(target) {
				target = filepath.Join(at, target)
			}

			p, relinked = filepath.Join(append([]string{target}, rest[i+1:]...)...), true

			break
		}

		if !relinked {
			return true, nil
		}
	}
}

// JudgeRecord marks what a record of the task says, as it is now.
func JudgeRecord(t task.Task, d record.Document) []claim.Mark {
	return claim.Judge(claim.Input{Values: d.Values, Order: SectionNames(d.Shape), Criteria: t.Criteria, Result: d.Kind == "result"},
		NewWorld(t))
}

func SectionNames(shape crew.HandoffShape) []string {
	names := make([]string, 0, len(shape.Sections))
	for _, s := range shape.Sections {
		names = append(names, s.Name)
	}

	return names
}

// CheckOf is the done check the task was closed on, for claim.Overlay; nil when none ran.
func CheckOf(t task.Task) *claim.Check {
	if t.Closed == nil || t.Closed.Check == nil {
		return nil
	}

	c := t.Closed.Check

	// A check that found nothing to check exited 0 too, and backs nothing.
	return &claim.Check{Run: c.Run, Commit: c.Commit, Passed: c.Passed() && !c.Nothing(), Nothing: c.Nothing()}
}

// MacGuarded are the places macOS asks the owner's leave to read (TCC), under the home directory and absolute. A record that
// names a path there is marked unchecked, never looked at: every look by a zmina build (ad-hoc signed, so a grant does not
// outlive the next build) would ask the owner again, and the cockpit marks records over and over.
var MacGuarded = []string{"~/Documents", "~/Desktop", "~/Downloads", "~/Pictures", "~/Movies", "~/Music",
	"~/Library/Mobile Documents", "~/Library/CloudStorage", "/Volumes"}

// GuardedWords end the refusal of a guarded place.
const GuardedWords = "zmina does not look there"

// NotGuarded is nil unless p, cleaned, is in a place of macGuarded on macOS: then it says that zmina does not look there.
func NotGuarded(p string) error {
	if runtime.GOOS != "darwin" {
		return nil
	}

	home, _ := os.UserHomeDir()
	if where := GuardedPlace(p, home); where != "" {
		return fmt.Errorf("it is under %s, which macOS asks the owner's leave to read: %s", where, GuardedWords)
	}

	return nil
}

// GuardedPlace is the place of macGuarded that p is in, with home as ~, "" when it is in none. Letter case does not count: a
// macOS volume is case-insensitive as a rule, so ~/documents is ~/Documents there.
func GuardedPlace(p, home string) string {
	p = strings.ToLower(filepath.Clean(p))

	for _, g := range MacGuarded {
		dir := g
		if rest, ok := strings.CutPrefix(g, "~/"); ok {
			if home == "" {
				continue
			}

			dir = filepath.Join(home, rest)
		}

		dir = strings.ToLower(dir)
		if p == dir || strings.HasPrefix(p, dir+string(filepath.Separator)) {
			return g
		}
	}

	return ""
}
