package workops

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// Every branch and worktree of the crew's repositories has an owner: a task (its own branch and worktree, recorded on it) or a
// work (Work.Adopted: an integration branch a step landed in, one adopted by hand, one the pass over the ownerless put there).
// A line (main, the main checkout's branch, a task's base) and a kept copy of dropped work (zmina-preserve/) need none.

// LooseItem is a branch or worktree no task and no work owns: its repository, branch, worktree (when there is one on it),
// head, how its work stands against the repository's main line, and the works the pass would give it (Works, sure) or why it
// is unsure.
type LooseItem struct {
	Repo     string   `json:"repo"`
	Branch   string   `json:"branch,omitempty"`
	Worktree string   `json:"worktree,omitempty"`
	Head     string   `json:"head,omitempty"`
	Prunable bool     `json:"prunable,omitempty"`
	In       string   `json:"in,omitempty"`
	Works    []string `json:"works,omitempty"`
	Why      string   `json:"why"`
}

// Owned is the item as a work owns it.
func (l LooseItem) Owned(how, from, by string, at time.Time) work.Owned {
	return work.Owned{Repo: l.Repo, Branch: l.Branch, Worktree: l.Worktree, How: how, From: from, By: by, At: at}
}

// Name is the item in words: `branch ui/board`, `worktree /x (branch ui/board)`, `worktree /x (detached)`.
func (l LooseItem) Name() string {
	switch {
	case l.Worktree == "":
		return "branch " + l.Branch
	case l.Branch == "":
		return "worktree " + l.Worktree + " (detached)"
	}

	return "worktree " + l.Worktree + " (branch " + l.Branch + ")"
}

// Key names the item once, for the sweep's tell-once mark.
func (l LooseItem) Key() string { return l.Repo + "\x00" + l.Branch + "\x00" + l.Worktree }

// repoTops maps each repository the crew's tasks name (as written on the task) to its main checkout; one gone is left out.
func repoTops(tasks []task.Task) map[string]string {
	tops := map[string]string{}
	seen := map[string]bool{}

	for _, t := range tasks {
		if t.Repo == "" || seen[t.Repo] {
			continue
		}

		seen[t.Repo] = true

		if fi, err := os.Stat(t.Repo); err != nil || !fi.IsDir() {
			continue
		}

		if top, err := worktree.MainCheckout(t.Repo); err == nil {
			tops[t.Repo] = worktree.Resolved(top)
		}
	}

	return tops
}

// Ownerless lists the branches and worktrees of the crew's repositories (those its tasks name) that no task and no work owns,
// each with how its work stands against the main line and the works the pass would give it. A repository git cannot read is a
// problem, and the rest are listed.
func Ownerless(ctx context.Context, tasks []task.Task, works []work.Work) (items []LooseItem, problems []string) {
	tops := repoTops(tasks)

	var repos []string

	for _, top := range tops {
		if !slices.Contains(repos, top) {
			repos = append(repos, top)
		}
	}

	sort.Strings(repos)

	for _, repo := range repos {
		var here []task.Task

		for _, t := range tasks {
			if tops[t.Repo] == repo {
				here = append(here, t)
			}
		}

		got, err := ownerlessIn(ctx, repo, here, works)
		if err != nil {
			problems = append(problems, repo+": "+err.Error())

			if ctx.Err() != nil {
				break
			}

			continue
		}

		items = append(items, got...)
	}

	return items, problems
}

// ownerlessIn is Ownerless for one repository, its main checkout, and the tasks of it.
func ownerlessIn(ctx context.Context, repo string, tasks []task.Task, works []work.Work) ([]LooseItem, error) {
	branches, err := worktree.Branches(ctx, repo)
	if err != nil {
		return nil, err
	}

	trees, err := worktree.Worktrees(ctx, repo)
	if err != nil {
		return nil, err
	}

	mainLine := ""
	lines := map[string]bool{loop.Main: true, "master": true}

	if len(trees) > 0 && trees[0].Branch != "" {
		lines[trees[0].Branch] = true
		mainLine = trees[0].Branch
	}

	if slices.ContainsFunc(branches, func(b worktree.BranchAt) bool { return b.Name == loop.Main }) {
		mainLine = loop.Main
	}

	// Paths are compared as the files are, links resolved, and a task's worktree that is gone as written.
	ownBranch, ownTree := map[string]bool{}, map[string]bool{}

	for _, t := range tasks {
		if t.Branch != "" {
			ownBranch[t.Branch] = true
		}

		if t.Base != "" {
			lines[t.Base] = true
		}

		if t.Worktree != "" {
			ownTree[worktree.Resolved(t.Worktree)] = true
		}
	}

	for _, w := range works {
		for _, o := range w.Adopted {
			if !SameDir(o.Repo, repo) {
				continue
			}

			if o.Branch != "" {
				ownBranch[o.Branch] = true
			}

			if o.Worktree != "" {
				ownTree[worktree.Resolved(o.Worktree)] = true
			}
		}
	}

	owned := func(b string) bool {
		return lines[b] || ownBranch[b] || strings.HasPrefix(b, "zmina-preserve/")
	}

	var items []LooseItem

	looseTree := map[string]bool{}

	for _, wt := range trees {
		// The merge gate's worktree stays between its runs (loop.IsGateDir: the user's cache dir, or the temp dir); it holds no work.
		if wt.Main || loop.IsGateDir(wt.Path) {
			continue
		}

		if ownTree[worktree.Resolved(wt.Path)] {
			// A branch checked out in a worktree a task or a work owns goes with it.
			if wt.Branch != "" {
				ownBranch[wt.Branch] = true
			}

			continue
		}

		if wt.Branch != "" && owned(wt.Branch) {
			continue
		}

		looseTree[wt.Branch] = wt.Branch != ""
		items = append(items, LooseItem{Repo: repo, Branch: wt.Branch, Worktree: wt.Path, Head: wt.Head, Prunable: wt.Prunable})
	}

	for _, b := range branches {
		if owned(b.Name) || looseTree[b.Name] {
			continue
		}

		items = append(items, LooseItem{Repo: repo, Branch: b.Name, Head: b.Head})
	}

	for i := range items {
		items[i].In = standing(ctx, repo, mainLine, items[i].Head)
		items[i].Works, items[i].Why = placeLoose(items[i], tasks, works)
	}

	return items, nil
}

// standing says how head's work stands against line, as the landing record judges it (a merge, or every commit's patch in
// it): `in main (merge)`, `in main (patch)`, `3 commits not in main`; empty when git cannot tell.
func standing(ctx context.Context, repo, line, head string) string {
	if line == "" || head == "" || strings.Trim(head, "0") == "" {
		return ""
	}

	how, _, err := worktree.Reach(ctx, repo, line, head, "")
	if err != nil {
		return ""
	}

	if how != "" {
		return "in " + line + " (" + how + ")"
	}

	n, err := worktree.Ahead(ctx, repo, line, head)
	if err != nil {
		return ""
	}

	return strconv.Itoa(n) + " " + txt.Plural(n, "commit", "commits") + " not in " + line
}

// looseIDRe is a task's id in a branch's or a worktree's name: zmina/t-12, next-T-12, zmina-T-12.
var looseIDRe = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])t-(\d+)(?:$|[^0-9])`)

// placeLoose is the works an item goes to when the pass is sure, else none and why not: every task its name names, or that
// landed in it (an integration branch), is a step of works of this crew, and the item goes to them all.
func placeLoose(l LooseItem, tasks []task.Task, works []work.Work) ([]string, string) {
	byID := map[string]task.Task{}
	for _, t := range tasks {
		byID[t.ID] = t
	}

	var (
		from []string
		why  string
	)

	for _, name := range []string{l.Branch, filepath.Base(l.Worktree)} {
		if name == "" || name == "." {
			continue
		}

		for _, m := range looseIDRe.FindAllStringSubmatch(name, -1) {
			id := "T-" + m[1]
			if _, ok := byID[id]; ok && !slices.Contains(from, id) {
				from = append(from, id)
			}
		}
	}

	if len(from) > 0 {
		why = "its name names " + strings.Join(from, ", ")
	}

	if l.Branch != "" {
		var landed []string

		for _, t := range tasks {
			if (t.Landed != nil && t.Landed.Into == l.Branch || t.Landing != nil && t.Landing.Into == l.Branch) &&
				!slices.Contains(from, t.ID) {
				landed = append(landed, t.ID)
			}
		}

		if len(landed) > 0 {
			from = append(from, landed...)

			if why != "" {
				why += "; "
			}

			why += strings.Join(landed, ", ") + " landed in it"
		}
	}

	if len(from) == 0 {
		return nil, "no task names it or landed in it"
	}

	var out []string

	for _, id := range from {
		var local []string

		for _, ref := range byID[id].Works {
			if slices.ContainsFunc(works, func(w work.Work) bool { return w.ID == ref }) {
				local = append(local, ref)
			}
		}

		if len(local) == 0 {
			return nil, why + ", and " + id + " is a step of no work here"
		}

		for _, ref := range local {
			if !slices.Contains(out, ref) {
				out = append(out, ref)
			}
		}
	}

	sort.Slice(out, func(i, j int) bool { return workNum(out[i]) < workNum(out[j]) })

	return out, why
}

func workNum(id string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(work.Normalize(id), "W-"))

	return n
}

// ReadOwnerless lists the crew's ownerless branches and worktrees from the files as they are, no lock held while git reads.
func ReadOwnerless(ctx context.Context, s *shift.Shift) ([]LooseItem, []string, error) {
	tasks, _, err := (&task.Store{Dir: s.Crew.Layout().Tasks(), Rename: s.Crew.Canonical}).Scan()
	if err != nil {
		return nil, nil, err
	}

	works, _, err := (&work.Store{Dir: s.Crew.Layout().Works()}).Scan()
	if err != nil {
		return nil, nil, err
	}

	items, problems := Ownerless(ctx, tasks, works)

	return items, problems, nil
}

// LooseLine is an item in one line: what it is, its head, where its work stands, where it goes.
func LooseLine(l LooseItem) string {
	line := l.Name()

	if l.Head != "" {
		line += " " + txt.ShortSHA(l.Head)
	}

	if l.Prunable {
		line += " · prunable"
	}

	if l.In != "" {
		line += " · " + l.In
	}

	if len(l.Works) > 0 {
		return line + " → " + strings.Join(l.Works, ", ") + " (" + l.Why + ")"
	}

	return line + " → unsure: " + l.Why
}
