package workops

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/reached"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// TreeVerdict is what a pass made of one step's branch: the record for the work, the branch's head it was judged at, the landing
// it was judged by when one was seen that the task does not record yet, and whether it may go or stays for a branch built on it.
type TreeVerdict struct {
	T       task.Task
	Tree    work.Tree
	Head    string
	Found   *reached.Found
	Removes bool
	BuiltOn bool
}

// JudgeTree says what becomes of step t's branch and worktree, with no lock: it stays while the step is open, when its landing
// is not seen, when its worktree has changes, or when another live branch or open batch builds on it; it went already when
// neither is there; else it may go (Removes, its State left for removeTree).
func JudgeTree(ctx context.Context, v reached.View, tasks []task.Task, t task.Task, now time.Time) TreeVerdict {
	vd := TreeVerdict{T: t, Tree: work.Tree{Task: t.ID, Repo: t.Repo, Branch: t.Branch, Worktree: t.Worktree, At: now}}

	stay := func(why string) TreeVerdict {
		vd.Tree.State, vd.Tree.Why = work.TreeStayed, why

		return vd
	}

	if t.State.Active() || t.State == task.Parked {
		return stay("its step " + t.ID + " is still open")
	}

	if missing(t.Repo) {
		return stay("repository moved or gone: " + t.Repo)
	}

	head, err := worktree.BranchHead(ctx, t.Repo, t.Branch)
	if err != nil {
		return stay(err.Error())
	}

	vd.Head = head

	if head == "" && (t.Worktree == "" || missing(t.Worktree)) {
		vd.Tree.State = work.TreeWent

		return vd
	}

	r, _, stale, err := reached.Now(ctx, v, t, "zmina", now)

	switch {
	case err != nil:
		return stay(err.Error())
	case r == nil && t.State == task.Dropped:
		return stay("its step was dropped and its work did not land in " + v.Line(t))
	case r == nil:
		return stay("its work did not land in " + v.Line(t))
	}

	if t.Reached == nil || stale != nil {
		vd.Found = &reached.Found{ID: t.ID, R: r, Stale: stale}
	}

	if t.Worktree != "" {
		tr := worktree.Tree{Repo: t.Repo, Path: t.Worktree, Branch: t.Branch, Base: t.Base, Ctx: ctx}

		dirty, err := tr.Dirty()
		if err != nil {
			return stay(err.Error())
		}

		if dirty != "" {
			return stay("uncommitted changes in " + t.Worktree)
		}
	}

	on, err := buildsOn(ctx, v, tasks, t, head)
	if err != nil {
		return stay(err.Error())
	}

	if len(on) > 0 {
		vd.BuiltOn = true

		return stay(strings.Join(on, ", ") + " builds on it")
	}

	vd.Tree.Why = reached.Words(*r)
	vd.Removes = true

	return vd
}

// buildsOn names the live branches and open batches that build on t's branch: a branch of another task whose base it is, and,
// while its head is not in its line, every other branch that holds its head and has work of its own past it (a batch the accept
// record took in at the head it has now is not open, and a preserve branch is zmina's own keep).
func buildsOn(ctx context.Context, v reached.View, tasks []task.Task, t task.Task, head string) ([]string, error) {
	var out []string

	name := func(branch string) string {
		if o, ok := v.Branches[[2]string{t.Repo, branch}]; ok {
			return o.ID + " (" + branch + ")"
		}

		return "branch " + branch
	}

	for _, o := range tasks {
		if o.ID == t.ID || o.Repo != t.Repo || o.Base != t.Branch || o.Branch == "" {
			continue
		}

		live, err := worktree.BranchHead(ctx, o.Repo, o.Branch)
		if err != nil {
			return nil, err
		}

		if live != "" {
			out = append(out, name(o.Branch))
		}
	}

	line := v.Line(t)
	if head == "" || line == "" {
		return out, nil
	}

	if in, err := worktree.Holds(ctx, t.Repo, head, line); err != nil || in {
		return out, err
	}

	refs, err := worktree.Containing(ctx, t.Repo, head)
	if err != nil {
		return nil, err
	}

	for _, r := range refs {
		if r.Name == t.Branch || r.Name == line || r.Head == head || strings.HasPrefix(r.Name, worktree.PreserveBranchPrefix) ||
			batchTaken(v, r) || slices.Contains(out, name(r.Name)) {
			continue
		}

		out = append(out, name(r.Name))
	}

	return out, nil
}

// batchTaken reports whether an accept record took the batch branch r in at the head it has now.
func batchTaken(v reached.View, r worktree.Ref) bool {
	return slices.ContainsFunc(v.Batches, func(a asks.Ask) bool { return a.Rule.Branch == r.Name && a.Rule.Head == r.Head })
}

// missing reports whether nothing is at path (not: it cannot be read).
func missing(path string) bool {
	_, err := os.Stat(path)

	return errors.Is(err, os.ErrNotExist)
}
