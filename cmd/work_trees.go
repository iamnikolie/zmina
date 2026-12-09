package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// A work closed as done takes its branches and worktrees with it: each of its steps' branches goes once its landing is recorded
// (task.Reached, never ancestry) and its worktree is clean. One that did not land, one with changes, one whose step is still open,
// and one another live branch or open batch builds on stays, and the work says why (work.Tree). What stayed is looked at again
// now and then while the close is recent, so a branch kept for the one built on it goes once that one is gone; the daily sweep
// takes what is left after that.

const (
	// workTreesEvery is how often the branches a closed work kept are looked at again.
	workTreesEvery = time.Hour
	// workTreesFor is how long after a work's close its branches are looked at: the daily sweep has the rest.
	workTreesFor = 14 * 24 * time.Hour
	// workTreesPass bounds one pass over the works whose branches are due; what it did not reach is the next beat's.
	workTreesPass = 3 * time.Minute
)

// treesDue reports whether the branches of w are to be looked at now: it was closed as done within workTreesFor, and they were
// not looked at since, or some stayed and workTreesEvery has passed.
func treesDue(w work.Work, now time.Time) bool {
	if w.State != work.Done || w.Closed == nil || now.Sub(w.Closed.At) > workTreesFor {
		return false
	}

	return w.TreesAt.IsZero() || w.Stays() && now.Sub(w.TreesAt) >= workTreesEvery
}

// workTrees removes the branches and worktrees of the works closed as done that are due (only: that one work alone, due or not
// looked at since its close), and says in lines what went and what stayed. It reads the ledger under the lock for a moment,
// judges in git with no lock, removes each branch under the lock alone, and records on each work what became of its branches. A
// pass that runs holds a lock of its own: another finds it busy and leaves the works to it, or to the next beat.
func (a *app) workTrees(now time.Time, only string) []string {
	var (
		c      *crew.Crew
		due    []work.Work
		tasks  []task.Task
		items  []asks.Ask
		unlock func()
	)

	if a.readState(func(s *shift.Shift) error {
		// The crew's switch for collecting worktrees (worktree_gc) covers a work's close as it covers the daily sweep.
		if !s.Crew.WorktreeGCOn() {
			return nil
		}

		works, _, err := workStore(s.Crew).Scan()
		if err != nil {
			return err
		}

		for _, w := range works {
			if only != "" && w.ID == only && w.State == work.Done && w.TreesAt.IsZero() || only == "" && treesDue(w, now) {
				due = append(due, w)
			}
		}

		if len(due) == 0 {
			return nil
		}

		if unlock, err = tryLockFile(s.Crew.Layout().WorkTreesLock()); err != nil {
			return nil //nolint:nilerr // busy: the pass that runs takes these
		}

		c = s.Crew

		if tasks, _, err = taskStore(c).ScanFiles(); err != nil {
			return err
		}

		// The accept items say which batch was taken in; a list that does not read finds no landing by a batch this pass.
		items, _, _ = askStore(c).Scan()

		return nil
	}) != nil || c == nil {
		if unlock != nil {
			unlock()
		}

		return nil
	}

	defer unlock()

	s, err := a.newShift()
	if err != nil {
		return []string{"work branches: " + err.Error()}
	}

	s.By = "zmina"

	ctx, cancel := context.WithTimeout(context.Background(), workTreesPass)
	defer cancel()

	v := newReachView(tasks, items)
	b := &work.Book{Node: nodeHere(), Crew: a.crewKey(), Works: due, Tasks: tasks}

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
func (a *app) keepTrees(w work.Work, trees []work.Tree, found []reachedFound, now time.Time) string {
	line := ""

	_ = a.withState(func(s *shift.Shift) error {
		s.By = "zmina"

		for _, f := range found {
			keepReached(s, f.id, f.r, f.stale)
		}

		store := workStore(s.Crew)

		cur, err := store.Get(w.ID)
		if err != nil || cur.State != work.Done || cur.Closed == nil || !cur.Closed.At.Equal(w.Closed.At) {
			return nil //nolint:nilerr // reopened or gone since: nothing of this pass is its
		}

		cur.Trees, cur.TreesAt = mergeTrees(cur.Trees, trees), now
		if err := store.Put(cur); err != nil {
			s.Log("", "work-failed", w.ID, err.Error())

			return nil
		}

		if len(trees) == 0 || slices.EqualFunc(w.Trees, cur.Trees, sameTree) {
			return nil
		}

		line = w.ID + " branches: " + treesWords(cur.Trees)
		s.Log("", "work", w.ID, "branches: "+treesWords(cur.Trees))

		return nil
	})

	return line
}

// mergeTrees is what a pass found over what an earlier one recorded: a branch that went earlier keeps that record (it is gone
// now, and this pass knows no more of it).
func mergeTrees(was, now []work.Tree) []work.Tree {
	out := make([]work.Tree, 0, len(now))

	for _, t := range now {
		i := slices.IndexFunc(was, func(o work.Tree) bool { return o.Task == t.Task && o.Branch == t.Branch })
		if i >= 0 && was[i].State == work.TreeWent {
			t = was[i]
		}

		out = append(out, t)
	}

	return out
}

func sameTree(a, b work.Tree) bool {
	return a.Task == b.Task && a.Branch == b.Branch && a.State == b.State && a.Why == b.Why
}

// treesWords is a work's branches in a few words: `2 went; stayed: zmina/t-3 (did not land in main)`.
func treesWords(trees []work.Tree) string {
	went := 0

	var stayed []string

	for _, t := range trees {
		if t.State == work.TreeWent {
			went++
		} else {
			stayed = append(stayed, t.Branch+" ("+t.Why+")")
		}
	}

	w := fmt.Sprintf("%d went", went)
	if len(stayed) > 0 {
		w += "; stayed: " + strings.Join(stayed, "; ")
	}

	return w
}

// treeVerdict is what a pass made of one step's branch: the record for the work, the branch's head it was judged at, the landing
// it was judged by when one was seen that the task does not record yet, and whether it may go or stays for a branch built on it.
type treeVerdict struct {
	t       task.Task
	tree    work.Tree
	head    string
	found   *reachedFound
	removes bool
	builtOn bool
}

// tearDown judges the branches of a work's steps and removes those that may go. A branch kept only because another builds on it
// is judged again once something went in the same pass: that one may have been it.
func (a *app) tearDown(ctx context.Context, s *shift.Shift, v reachView, tasks, steps []task.Task, w work.Work, now time.Time) (
	[]work.Tree, []reachedFound) {
	var vs []treeVerdict

	judge := func(t task.Task) treeVerdict {
		if why := a.treeHeld(s, t); why != "" {
			return treeVerdict{t: t, tree: work.Tree{Task: t.ID, Repo: t.Repo, Branch: t.Branch, Worktree: t.Worktree,
				State: work.TreeStayed, Why: why, At: now}}
		}

		return judgeTree(ctx, v, tasks, t, now)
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
			if !vs[i].removes || vs[i].tree.State != "" {
				continue
			}

			a.removeTree(s, w, &vs[i])
			went = went || vs[i].tree.State == work.TreeWent
		}

		if !went {
			break
		}

		for i := range vs {
			if vs[i].builtOn && vs[i].tree.State == work.TreeStayed {
				vs[i] = judge(vs[i].t)
			}
		}
	}

	var (
		trees []work.Tree
		found []reachedFound
	)

	for _, vd := range vs {
		if vd.tree.State == "" {
			// Judged to go and never removed: the pass was cut.
			continue
		}

		trees = append(trees, vd.tree)

		if vd.found != nil {
			found = append(found, *vd.found)
		}
	}

	return trees, found
}

// treeHeld is why a done step's branch is held for something else of zmina's, as the daily sweep holds it: its check after merge
// finds its merge by the branch and has not yet, or its review reads the worktree and is not over. Empty: nothing holds it.
func (a *app) treeHeld(s *shift.Shift, t task.Task) string {
	if t.State == task.Done && t.AfterMerge.Pending() && t.AfterMerge.Merged.IsZero() {
		return "its check after merge has not seen the merge yet"
	}

	pending, err := a.ledger(s).ReviewPending(t)

	switch {
	case err != nil:
		return err.Error()
	case pending:
		return "its review is still under way"
	}

	return ""
}

// judgeTree says what becomes of step t's branch and worktree, with no lock: it stays while the step is open, when its landing
// is not seen, when its worktree has changes, or when another live branch or open batch builds on it; it went already when
// neither is there; else it may go (removes, its State left for removeTree).
func judgeTree(ctx context.Context, v reachView, tasks []task.Task, t task.Task, now time.Time) treeVerdict {
	vd := treeVerdict{t: t, tree: work.Tree{Task: t.ID, Repo: t.Repo, Branch: t.Branch, Worktree: t.Worktree, At: now}}

	stay := func(why string) treeVerdict {
		vd.tree.State, vd.tree.Why = work.TreeStayed, why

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

	vd.head = head

	if head == "" && (t.Worktree == "" || missing(t.Worktree)) {
		vd.tree.State = work.TreeWent

		return vd
	}

	r, _, stale, err := reachedNow(ctx, v, t, "zmina", now)

	switch {
	case err != nil:
		return stay(err.Error())
	case r == nil && t.State == task.Dropped:
		return stay("its step was dropped and its work did not land in " + v.line(t))
	case r == nil:
		return stay("its work did not land in " + v.line(t))
	}

	if t.Reached == nil || stale != nil {
		vd.found = &reachedFound{id: t.ID, r: r, stale: stale}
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
		vd.builtOn = true

		return stay(strings.Join(on, ", ") + " builds on it")
	}

	vd.tree.Why = reachedWords(*r)
	vd.removes = true

	return vd
}

// buildsOn names the live branches and open batches that build on t's branch: a branch of another task whose base it is, and,
// while its head is not in its line, every other branch that holds its head and has work of its own past it (a batch the accept
// record took in at the head it has now is not open, and a preserve branch is zmina's own keep).
func buildsOn(ctx context.Context, v reachView, tasks []task.Task, t task.Task, head string) ([]string, error) {
	var out []string

	name := func(branch string) string {
		if o, ok := v.branches[[2]string{t.Repo, branch}]; ok {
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

	line := v.line(t)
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
func batchTaken(v reachView, r worktree.Ref) bool {
	return slices.ContainsFunc(v.batches, func(a asks.Ask) bool { return a.Rule.Branch == r.Name && a.Rule.Head == r.Head })
}

// errTreeMoved is a step whose record or branch changed after it was judged.
var errTreeMoved = errors.New("its step or branch changed while it was judged; looked at again on the next pass")

// removeTree removes one judged branch and its worktree under the lock, for it alone, once the task's record and the branch's
// head are still what it was judged by, and says in the verdict whether it went. Each removal is an event.
func (a *app) removeTree(s *shift.Shift, w work.Work, vd *treeVerdict) {
	t := vd.t

	err := a.holdState(s)(func() error {
		cur, err := s.Tasks.Get(t.ID)
		if err != nil {
			return err
		}

		if !sameTreeRecord(cur, t) {
			return errTreeMoved
		}

		head, err := worktree.BranchHead(context.Background(), t.Repo, t.Branch)
		if err != nil {
			return err
		}

		if head != vd.head {
			return errTreeMoved
		}

		tr := worktree.Tree{Repo: t.Repo, Path: t.Worktree, Branch: t.Branch, Base: t.Base}

		return tr.RemoveLanded()
	})
	if err != nil {
		vd.tree.State, vd.tree.Why = work.TreeStayed, err.Error()

		return
	}

	vd.tree.State = work.TreeWent

	what := "branch " + t.Branch
	if t.Worktree != "" {
		what = t.Worktree + " and " + what
	}

	s.Log(t.Role, "task", t.ID, "worktree removed: "+what+" (work "+w.ID+" done; landed "+vd.tree.Why+")")
}

// sameTreeRecord reports whether a task's record still names the branch and worktree it was judged by, in the same state.
func sameTreeRecord(a, b task.Task) bool {
	return a.State == b.State && a.Repo == b.Repo && a.Worktree == b.Worktree && a.Branch == b.Branch && a.Base == b.Base
}

// missing reports whether nothing is at path (not: it cannot be read).
func missing(path string) bool {
	_, err := os.Stat(path)

	return errors.Is(err, os.ErrNotExist)
}
