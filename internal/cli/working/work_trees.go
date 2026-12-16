package working

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/worklist"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/reached"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/iamnikolie/zmina/internal/workops"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// A work closed as done takes its branches and worktrees with it: each of its steps' branches goes once its landing is recorded
// (task.Reached, never ancestry) and its worktree is clean. One that did not land, one with changes, one whose step is still open,
// and one another live branch or open batch builds on stays, and the work says why (work.Tree). What stayed is looked at again
// now and then while the close is recent, so a branch kept for the one built on it goes once that one is gone; the daily sweep
// takes what is left after that.

// workTrees removes the branches and worktrees of the works closed as done that are due (only: that one work alone, due or not
// looked at since its close), and says in lines what went and what stayed. It reads the ledger under the lock for a moment,
// judges in git with no lock, removes each branch under the lock alone, and records on each work what became of its branches. A
// pass that runs holds a lock of its own: another finds it busy and leaves the works to it, or to the next beat.
func (a *area) workTrees(now time.Time, only string) []string {
	var (
		c      *crew.Crew
		due    []work.Work
		tasks  []task.Task
		items  []asks.Ask
		unlock func()
	)

	if a.ReadState(func(s *shift.Shift) error {
		// The crew's switch for collecting worktrees (worktree_gc) covers a work's close as it covers the daily sweep.
		if !s.Crew.WorktreeGCOn() {
			return nil
		}

		works, _, err := worklist.WorkStore(s.Crew).Scan()
		if err != nil {
			return err
		}

		for _, w := range works {
			if only != "" && w.ID == only && w.State == work.Done && w.TreesAt.IsZero() || only == "" && work.TreesDue(w, now) {
				due = append(due, w)
			}
		}

		if len(due) == 0 {
			return nil
		}

		if unlock, err = cli.TryLockFile(s.Crew.Layout().WorkTreesLock()); err != nil {
			return nil //nolint:nilerr // busy: the pass that runs takes these
		}

		c = s.Crew

		if tasks, _, err = cli.TaskStore(c).ScanFiles(); err != nil {
			return err
		}

		// The accept items say which batch was taken in; a list that does not read finds no landing by a batch this pass.
		items, _, _ = cli.AskStore(c).Scan()

		return nil
	}) != nil || c == nil {
		if unlock != nil {
			unlock()
		}

		return nil
	}

	defer unlock()

	s, err := a.NewShift()
	if err != nil {
		return []string{"work branches: " + err.Error()}
	}

	s.By = "zmina"

	ctx, cancel := context.WithTimeout(context.Background(), work.TreesPass)
	defer cancel()

	v := reached.NewView(tasks, items)
	b := &work.Book{Node: localnode.NodeHere(), Crew: a.CrewKey(), Works: due, Tasks: tasks}

	var lines []string

	for _, w := range due {
		if ctx.Err() != nil {
			break
		}

		trees, found := a.tearDown(ctx, s, v, tasks, b.Steps(w.ID), w, now)
		if ctx.Err() != nil {
			// A pass the deadline cut is not recorded: the next one judges this work again, and what went is gone by then.
			break
		}

		if line := a.keepTrees(w, trees, found, now); line != "" {
			lines = append(lines, line)
		}
	}

	return lines
}

// keepTrees records on work w (under the lock) what became of its branches, and the landings seen on the way on their tasks,
// unless the work was reopened or closed again since it was read. It says the record in a line; empty when there was nothing.
func (a *area) keepTrees(w work.Work, trees []work.Tree, found []reached.Found, now time.Time) string {
	line := ""

	_ = a.WithState(func(s *shift.Shift) error {
		s.By = "zmina"

		for _, f := range found {
			reached.Keep(s, f.ID, f.R, f.Stale)
		}

		store := worklist.WorkStore(s.Crew)

		cur, err := store.Get(w.ID)
		if err != nil || cur.State != work.Done || cur.Closed == nil || !cur.Closed.At.Equal(w.Closed.At) {
			return nil //nolint:nilerr // reopened or gone since: nothing of this pass is its
		}

		cur.Trees, cur.TreesAt = work.MergeTrees(cur.Trees, trees), now
		if err := store.Put(cur); err != nil {
			s.Log("", "work-failed", w.ID, err.Error())

			return nil
		}

		if len(trees) == 0 || slices.EqualFunc(w.Trees, cur.Trees, work.SameTree) {
			return nil
		}

		line = w.ID + " branches: " + work.TreesWords(cur.Trees)
		s.Log("", "work", w.ID, "branches: "+work.TreesWords(cur.Trees))

		return nil
	})

	return line
}

// tearDown judges the branches of a work's steps and removes those that may go. A branch kept only because another builds on it
// is judged again once something went in the same pass: that one may have been it.
func (a *area) tearDown(ctx context.Context, s *shift.Shift, v reached.View, tasks, steps []task.Task, w work.Work, now time.Time) (
	[]work.Tree, []reached.Found) {
	var vs []workops.TreeVerdict

	judge := func(t task.Task) workops.TreeVerdict {
		if why := a.treeHeld(s, t); why != "" {
			return workops.TreeVerdict{T: t, Tree: work.Tree{Task: t.ID, Repo: t.Repo, Branch: t.Branch, Worktree: t.Worktree,
				State: work.TreeStayed, Why: why, At: now}}
		}

		return workops.JudgeTree(ctx, v, tasks, t, now)
	}

	for _, t := range steps {
		if t.Branch == "" || t.Repo == "" {
			continue
		}

		vs = append(vs, judge(t))
	}

	for ctx.Err() == nil {
		went := false

		for i := range vs {
			if !vs[i].Removes || vs[i].Tree.State != "" {
				continue
			}

			a.removeTree(s, w, &vs[i])
			went = went || vs[i].Tree.State == work.TreeWent
		}

		if !went {
			break
		}

		for i := range vs {
			if vs[i].BuiltOn && vs[i].Tree.State == work.TreeStayed {
				vs[i] = judge(vs[i].T)
			}
		}
	}

	var (
		trees []work.Tree
		found []reached.Found
	)

	for _, vd := range vs {
		if vd.Tree.State == "" {
			// Judged to go and never removed: the pass was cut.
			continue
		}

		trees = append(trees, vd.Tree)

		if vd.Found != nil {
			found = append(found, *vd.Found)
		}
	}

	return trees, found
}

// treeHeld is why a done step's branch is held for something else of zmina's, as the daily sweep holds it: its check after merge
// finds its merge by the branch and has not yet, or its review reads the worktree and is not over. Empty: nothing holds it.
func (a *area) treeHeld(s *shift.Shift, t task.Task) string {
	if t.State == task.Done && t.AfterMerge.Pending() && t.AfterMerge.Merged.IsZero() {
		return "its check after merge has not seen the merge yet"
	}

	pending, err := a.Ledger(s).ReviewPending(t)

	switch {
	case err != nil:
		return err.Error()
	case pending:
		return "its review is still under way"
	}

	return ""
}

// errTreeMoved is a step whose record or branch changed after it was judged.
var errTreeMoved = errors.New("its step or branch changed while it was judged; looked at again on the next pass")

// removeTree removes one judged branch and its worktree under the lock, for it alone, once the task's record and the branch's
// head are still what it was judged by, and says in the verdict whether it went. Each removal is an event.
func (a *area) removeTree(s *shift.Shift, w work.Work, vd *workops.TreeVerdict) {
	t := vd.T

	err := a.HoldState(s)(func() error {
		cur, err := s.Tasks.Get(t.ID)
		if err != nil {
			return err
		}

		if !work.SameTreeRecord(cur, t) {
			return errTreeMoved
		}

		head, err := worktree.BranchHead(context.Background(), t.Repo, t.Branch)
		if err != nil {
			return err
		}

		if head != vd.Head {
			return errTreeMoved
		}

		tr := worktree.Tree{Repo: t.Repo, Path: t.Worktree, Branch: t.Branch, Base: t.Base}

		return tr.RemoveLanded()
	})
	if err != nil {
		vd.Tree.State, vd.Tree.Why = work.TreeStayed, err.Error()

		return
	}

	vd.Tree.State = work.TreeWent

	what := "branch " + t.Branch
	if t.Worktree != "" {
		what = t.Worktree + " and " + what
	}

	s.Log(t.Role, "task", t.ID, "worktree removed: "+what+" (work "+w.ID+" done; landed "+vd.Tree.Why+")")
}
