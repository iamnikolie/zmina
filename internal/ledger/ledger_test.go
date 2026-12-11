package ledger

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// fakeTrees is git without git: worktrees are directories, branches a set.
type fakeTrees struct {
	addErr   error
	checkErr error
	dirty    map[string]string
	merged   map[string]bool
	branches map[string]bool
	removed  []string
	// onRemove runs after each removal; mergedErr, when set, is what Merged answers.
	onRemove  func()
	mergedErr error
	// repaired lists the repos Repair was asked about; topErr, when set, is what TopLevel answers.
	repaired []string
	topErr   error
	// heads is the commit of each worktree (by path), ahead the commits each branch has beyond its base; a worktree
	// with no entry stands at fakeHead.
	heads map[string]string
	ahead map[string]int
	// since is the commits each branch has since the commit it was made at (by branch), created what the reflog says it
	// was made at; sinceErr, when set, is what Since answers.
	since    map[string]int
	created  map[string]string
	sinceErr error
	// dirtyFn, when set, answers Dirty from the worktree's directory (a check that leaves files there is seen).
	dirtyFn func(path string) string
	// kept is what Preserve answers for a branch, preserveErr the error it answers when set; calls is every Preserve and
	// Remove in the order they were asked, "preserve <branch> as <id>" and "remove <branch>".
	kept        map[string]worktree.Preserved
	preserveErr error
	calls       []string
}

// fakeHead is the commit a fake worktree stands at until a test moves it.
const fakeHead = "0123456789abcdef0123456789abcdef01234567"

func (f *fakeTrees) Head(t worktree.Tree) (string, error) {
	if h, ok := f.heads[t.Path]; ok {
		return h, nil
	}

	return fakeHead, nil
}

func (f *fakeTrees) Ahead(t worktree.Tree) (int, error) { return f.ahead[t.Branch], nil }

func (f *fakeTrees) Since(t worktree.Tree, _ string) (int, error) {
	return f.since[t.Branch], f.sinceErr
}

func (f *fakeTrees) Created(t worktree.Tree) (string, error) { return f.created[t.Branch], nil }

func (f *fakeTrees) TopLevel(dir string) (string, error) {
	if f.topErr != nil {
		return "", f.topErr
	}

	return dir, nil
}

func (f *fakeTrees) Repair(_ context.Context, repo string) (string, error) {
	f.repaired = append(f.repaired, repo)

	return "", nil
}

func (f *fakeTrees) ResolveBase(_, base string) (string, error) {
	if base == "" {
		return "main", nil
	}

	return base, nil
}

func (f *fakeTrees) Add(_, path, branch, _ string) error {
	if f.addErr != nil {
		return f.addErr
	}

	f.branches[branch] = true

	return os.MkdirAll(path, 0o700)
}

// Check takes a directory Add made (its branch known) as a finished worktree, and any other as one git does not list, or answers
// checkErr when set.
func (f *fakeTrees) Check(_, path, branch string) error {
	if f.checkErr != nil {
		return f.checkErr
	}

	if f.branches[branch] && !missing(path) {
		return nil
	}

	return fmt.Errorf("%s: %w", path, worktree.ErrNotAWorktree)
}

func (f *fakeTrees) Dirty(t worktree.Tree) (string, error) {
	if f.dirtyFn != nil {
		return f.dirtyFn(t.Path), nil
	}

	return f.dirty[t.Path], nil
}
func (f *fakeTrees) Merged(t worktree.Tree) (bool, error) {
	if f.mergedErr != nil {
		return false, f.mergedErr
	}

	return f.merged[t.Branch] || !f.branches[t.Branch], nil
}

func (f *fakeTrees) Preserve(t worktree.Tree, id string) (worktree.Preserved, error) {
	f.calls = append(f.calls, "preserve "+t.Branch+" as "+id)

	return f.kept[t.Branch], f.preserveErr
}

func (f *fakeTrees) Remove(t worktree.Tree, _ bool) error {
	f.calls = append(f.calls, "remove "+t.Branch)
	f.removed = append(f.removed, t.Branch)
	delete(f.branches, t.Branch)

	if f.onRemove != nil {
		defer f.onRemove()
	}

	return os.RemoveAll(t.Path)
}

func fixture(t *testing.T, crew string) (*Ledger, *fakeTrees) {
	t.Helper()

	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "api"), 0o700))

	trees := &fakeTrees{dirty: map[string]string{}, merged: map[string]bool{}, branches: map[string]bool{},
		heads: map[string]string{}, ahead: map[string]int{}, since: map[string]int{}, created: map[string]string{}}
	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)

	return &Ledger{Store: &task.Store{Dir: filepath.Join(dir, "tasks")}, Trees: trees, Dir: dir,
		Worktrees: filepath.Join(dir, "worktrees"), Crew: crew, Now: func() time.Time { return now }}, trees
}

// A task made paced waits on the pace from its making; a change that leaves it waiting on the pace keeps the wait, one that opens it
// (or closes it, or has it wait on someone else) drops it.
func TestNewPacedWaitsOnThePaceUntilItIsOpened(t *testing.T) {
	l, _ := fixture(t, "")

	tk, err := l.New(NewTask{Role: "dev", Asked: "tidy the readme", Paced: &task.Paced{Why: "background work waits"}})
	require.NoError(t, err)
	assert.Equal(t, task.Waiting, tk.State)
	assert.Equal(t, task.PacedOn, tk.On)
	require.NotNil(t, tk.Paced)
	assert.Equal(t, l.Now(), tk.Paced.Since, "since its making")
	assert.True(t, tk.WaitsForPace())

	tk, err = l.Set(tk.ID, Change{Class: "urgent", By: "dispatcher"})
	require.NoError(t, err)
	assert.True(t, tk.WaitsForPace(), "a class change keeps the wait")

	tk, err = l.Set(tk.ID, Change{State: task.Open, By: "zmina"})
	require.NoError(t, err)
	assert.Nil(t, tk.Paced)
	assert.Empty(t, tk.On)

	got, err := l.Store.Get(tk.ID)
	require.NoError(t, err)
	assert.Nil(t, got.Paced)
}

func TestNewWithWorktree(t *testing.T) {
	l, trees := fixture(t, "")

	tk, err := l.New(NewTask{Role: "dev", Asked: "fix the login", Repo: "api", Worktree: true})
	require.NoError(t, err)
	assert.Equal(t, "T-1", tk.ID)
	assert.Equal(t, "zmina/t-1", tk.Branch)
	assert.Equal(t, "main", tk.Base)
	assert.Equal(t, filepath.Join(l.Worktrees, "api-T-1"), tk.Worktree)
	assert.True(t, trees.branches["zmina/t-1"])

	got, err := l.Store.Get("T-1")
	require.NoError(t, err)
	assert.Equal(t, tk.Worktree, got.Worktree, "the ledger knows the worktree")
}

func TestNamedCrewBranches(t *testing.T) {
	l, _ := fixture(t, "ops")

	tk, err := l.New(NewTask{Role: "dev", Asked: "x", Repo: "api", Worktree: true})
	require.NoError(t, err)
	assert.Equal(t, "zmina/ops-t-1", tk.Branch, "two crews never pick the same branch")
}

// A crew that declares nodes: puts the node in the branch: two nodes that push to one remote never meet on a branch, and
// a crew that declares none keeps the names it always had.
func TestNodeIsInTheBranchOfACrewThatDeclaresNodes(t *testing.T) {
	for name, c := range map[string]struct{ crew, node, want string }{
		"a named crew":   {"ops", "alpha", "zmina/alpha-ops-t-1"},
		"the default":    {"", "beta", "zmina/beta-t-1"},
		"no nodes: ":     {"ops", "", "zmina/ops-t-1"},
		"no nodes, none": {"", "", "zmina/t-1"},
	} {
		t.Run(name, func(t *testing.T) {
			l, trees := fixture(t, c.crew)
			l.Node = c.node

			tk, err := l.New(NewTask{Role: "dev", Asked: "x", Repo: "api", Worktree: true})
			require.NoError(t, err)
			assert.Equal(t, c.want, tk.Branch)
			assert.True(t, trees.branches[c.want])
		})
	}
}

// A node's name may hold dots that git would refuse in a branch name: two in a row, one at the end, a trailing .lock. The branch
// is made safe and is a name git accepts (git check-ref-format says so when git is there).
func TestNodeNameIsMadeSafeForAGitBranch(t *testing.T) {
	for node, want := range map[string]string{
		"a..b":      "zmina/a.b-t-1",
		"a...b":     "zmina/a.b-t-1",
		"box.":      "zmina/box-t-1",
		"box..":     "zmina/box-t-1",
		"x.lock":    "zmina/x-t-1",
		"x.lock.":   "zmina/x-t-1",
		"a.b.lock.": "zmina/a.b-t-1",
		"box.local": "zmina/box.local-t-1",
		"alpha":     "zmina/alpha-t-1",
		"a-b_c":     "zmina/a-b_c-t-1",
	} {
		l, _ := fixture(t, "")
		l.Node = node

		got := l.branch("T-1")
		assert.Equal(t, want, got, node)

		if git, err := exec.LookPath("git"); err == nil {
			out, err := exec.Command(git, "check-ref-format", "--branch", got).CombinedOutput()
			assert.NoError(t, err, "%s: %s", got, out)
		}
	}
}

func TestFailedWorktreeLeavesADroppedRecord(t *testing.T) {
	l, trees := fixture(t, "")
	trees.addErr = errors.New("fatal: a branch named 'zmina/t-1' already exists")

	tk, err := l.New(NewTask{Role: "dev", Asked: "x", Repo: "api", Worktree: true})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "T-1 recorded as dropped")

	got, err := l.Store.Get("T-1")
	require.NoError(t, err)
	assert.Equal(t, task.Dropped, got.State)
	assert.Contains(t, got.Note, "already exists")
	assert.Equal(t, tk.Worktree, got.Worktree, "where it was meant to be is on record")
}

func TestCloseRefusesUncommittedWork(t *testing.T) {
	l, trees := fixture(t, "")

	tk, err := l.New(NewTask{Role: "dev", Asked: "x", Repo: "api", Worktree: true})
	require.NoError(t, err)

	trees.dirty[tk.Worktree] = "?? b"

	_, err = l.Set("1", Change{State: task.Done})
	require.ErrorIs(t, err, ErrDirty)

	got, err := l.Set("1", Change{State: task.Done, Force: true, Note: "shipped"})
	require.NoError(t, err)
	assert.Equal(t, task.Done, got.State)

	_, err = l.Set("1", Change{})
	assert.Error(t, err, "nothing to change")
}

func TestGCRemovesOnlyMergedCleanWork(t *testing.T) {
	l, trees := fixture(t, "")

	merged, _ := l.New(NewTask{Role: "dev", Asked: "merged", Repo: "api", Worktree: true})
	open, _ := l.New(NewTask{Role: "dev", Asked: "unmerged", Repo: "api", Worktree: true})
	dirty, _ := l.New(NewTask{Role: "dev", Asked: "dirty", Repo: "api", Worktree: true})
	active, _ := l.New(NewTask{Role: "dev", Asked: "still open", Repo: "api", Worktree: true})

	trees.merged[merged.Branch] = true
	trees.merged[dirty.Branch] = true
	trees.dirty[dirty.Worktree] = " M a"

	for _, id := range []string{merged.ID, open.ID, dirty.ID} {
		_, err := l.Set(id, Change{State: task.Done, Force: true})
		require.NoError(t, err)
	}

	got, err := l.GC(false, false)
	require.NoError(t, err)

	byID := map[string]Collected{}
	for _, c := range got {
		byID[c.ID] = c
	}

	assert.True(t, byID[merged.ID].Removed)
	assert.Contains(t, byID[open.ID].Kept, "not merged")
	assert.Contains(t, byID[dirty.ID].Kept, "uncommitted")
	assert.NotContains(t, byID, active.ID, "an active task is never touched")
	assert.Equal(t, []string{merged.Branch}, trees.removed)

	_, err = l.Set(open.ID, Change{State: task.Dropped})
	require.NoError(t, err)

	got, _ = l.GC(true, true)
	require.Len(t, got, 2)
	assert.Equal(t, []string{merged.Branch}, trees.removed, "a dry run removes nothing")

	_, _ = l.GC(false, true)
	assert.Contains(t, trees.removed, open.Branch, "force takes a dropped task's unmerged branch")
	assert.NotContains(t, trees.removed, dirty.Branch, "force never takes a done task's work")
}

// A branch whose base is gone and that no main line holds is kept as one that cannot be judged merged, with the words that say so
// and a kind of its own to count by: not a failed git, and never removed without force (which keeps the work first).
func TestGCKeepsABranchWhoseBaseIsGone(t *testing.T) {
	l, trees := fixture(t, "")

	done, _ := l.New(NewTask{Role: "dev", Asked: "stacked", Repo: "api", Worktree: true})
	_, err := l.Set(done.ID, Change{State: task.Done, Force: true})
	require.NoError(t, err)

	gone := &worktree.BaseGoneError{Branch: done.Branch, Base: "zmina/t-0", Lines: []string{"main"}}
	trees.mergedErr = fmt.Errorf("judging: %w", gone)

	got, err := l.GC(false, false)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.False(t, got[0].Removed)
	assert.Equal(t, KeptBaseGone, got[0].Why, "counted by its kind, not a failure with no kind")
	assert.Equal(t, gone.Error(), got[0].Kept)
	assert.Empty(t, trees.removed)

	// A done task's work is not forced away, as for any unmerged one.
	got, err = l.GC(false, true)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, KeptBaseGone, got[0].Why)
	assert.Empty(t, trees.removed)

	// A dropped task's is, after it is kept in git, as for any unmerged one.
	dropped, _ := l.New(NewTask{Role: "dev", Asked: "dropped", Repo: "api", Worktree: true})
	_, err = l.Set(dropped.ID, Change{State: task.Dropped})
	require.NoError(t, err)

	got, err = l.GC(false, true)
	require.NoError(t, err)

	byID := map[string]Collected{}
	for _, c := range got {
		byID[c.ID] = c
	}

	assert.True(t, byID[dropped.ID].Removed)
	assert.Equal(t, KeptBaseGone, byID[done.ID].Why)
	assert.Equal(t, []string{"preserve " + dropped.Branch + " as " + strings.ToLower(dropped.ID), "remove " + dropped.Branch}, trees.calls)

	// An error that is not one of these is a git that failed, as it was.
	trees.mergedErr = errors.New("git merge-base: bad object")
	got, err = l.GC(false, false)
	require.NoError(t, err)
	require.Len(t, got, 2, "the fake answers the same for both")

	for _, c := range got {
		assert.Empty(t, c.Why)
		assert.Contains(t, c.Kept, "bad object")
	}
}

// A collection has no deadline of its own: over a pile of closed tasks (as many as a live crew left, 95) it runs to the
// end, and says of each kept one why.
func TestGCRunsToTheEndOfAPile(t *testing.T) {
	l, trees := fixture(t, "")

	const pile = 95

	var merged []string

	for i := range pile {
		tk, err := l.New(NewTask{Role: "dev", Asked: fmt.Sprintf("work %d", i), Repo: "api", Worktree: true})
		require.NoError(t, err)

		switch i % 3 {
		case 0, 1:
			trees.merged[tk.Branch] = true
			merged = append(merged, tk.Branch)
		}

		if i%3 == 1 {
			trees.dirty[tk.Worktree] = " M a"
		}

		_, err = l.Set(tk.ID, Change{State: task.Done, Force: true})
		require.NoError(t, err)
	}

	got, err := l.GCContext(t.Context(), false, false)
	require.NoError(t, err)
	require.Len(t, got, pile, "every closed task is reached")

	by := map[KeptWhy]int{}
	removed := 0

	for _, c := range got {
		if c.Removed {
			removed++

			continue
		}

		by[c.Why]++
	}

	assert.Equal(t, 32, removed)
	assert.Equal(t, map[KeptWhy]int{KeptDirty: 32, KeptUnmerged: 31}, by)
	assert.Len(t, trees.removed, 32)
	assert.Subset(t, merged, trees.removed)
}

// A collection holds no state lock while git reads: a task reopened after it was read keeps its worktree, and one
// whose record did not change goes.
func TestGCLeavesATaskReopenedWhileItWasCollected(t *testing.T) {
	l, trees := fixture(t, "")

	reopened, _ := l.New(NewTask{Role: "dev", Asked: "reopened", Repo: "api", Worktree: true})
	other, _ := l.New(NewTask{Role: "dev", Asked: "left alone", Repo: "api", Worktree: true})

	for _, tk := range []task.Task{reopened, other} {
		trees.merged[tk.Branch] = true
		_, err := l.Set(tk.ID, Change{State: task.Done, Force: true})
		require.NoError(t, err)
	}

	// Another command reopens it while git reads its worktree.
	trees.dirtyFn = func(path string) string {
		if path == reopened.Worktree {
			cur, err := l.Store.Get(reopened.ID)
			require.NoError(t, err)

			cur.State = task.Open
			require.NoError(t, l.Store.Put(cur))
		}

		return ""
	}

	// The record is read again and the worktree removed under the lock: nothing reopens it in between.
	inHold, holds := false, 0
	l.Hold = func(fn func() error) error {
		inHold, holds = true, holds+1
		defer func() { inHold = false }()

		return fn()
	}
	trees.onRemove = func() { assert.True(t, inHold, "a removal runs under the lock") }

	got, err := l.GC(false, false)
	require.NoError(t, err)
	assert.Equal(t, 2, holds, "the lock is taken for each task alone")

	byID := map[string]Collected{}
	for _, c := range got {
		byID[c.ID] = c
	}

	assert.False(t, byID[reopened.ID].Removed)
	assert.Contains(t, byID[reopened.ID].Kept, "changed while it was collected")
	assert.DirExists(t, reopened.Worktree)
	assert.True(t, byID[other.ID].Removed)
	assert.Equal(t, []string{other.Branch}, trees.removed)
}

// A sweep under a deadline begins no task and starts no removal once the deadline is past, and hands back what it
// did with the context's error.
func TestGCContextStopsAtItsDeadline(t *testing.T) {
	l, trees := fixture(t, "")

	var made []task.Task

	for _, asked := range []string{"one", "two", "three"} {
		tk, err := l.New(NewTask{Role: "dev", Asked: asked, Repo: "api", Worktree: true})
		require.NoError(t, err)

		trees.merged[tk.Branch] = true
		_, err = l.Set(tk.ID, Change{State: task.Done, Force: true})
		require.NoError(t, err)

		made = append(made, tk)
	}

	// The deadline falls with the first removal.
	ctx, cancel := context.WithCancel(context.Background())
	trees.onRemove = cancel

	got, err := l.GCContext(ctx, false, false)
	require.ErrorIs(t, err, context.Canceled)
	require.Len(t, got, 1, "the first task was collected, the others were not begun")
	assert.True(t, got[0].Removed)
	assert.Len(t, trees.removed, 1)

	for _, tk := range made[1:] {
		assert.DirExists(t, tk.Worktree, "a task past the deadline keeps its worktree for the next sweep")
	}

	// A deadline already past: nothing is begun.
	got, err = l.GCContext(ctx, false, false)
	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, got)
	assert.Len(t, trees.removed, 1)

	// Without one the rest goes.
	trees.onRemove = nil

	got, err = l.GCContext(context.Background(), false, false)
	require.NoError(t, err)
	assert.Len(t, got, 2)

	for _, tk := range made {
		assert.NoDirExists(t, tk.Worktree)
	}
}

// What a cut git call said is not what the task is: a read the deadline ended is no reason to report it kept.
func TestGCContextReportsNothingOfACutTask(t *testing.T) {
	l, trees := fixture(t, "")

	tk, err := l.New(NewTask{Role: "dev", Asked: "x", Repo: "api", Worktree: true})
	require.NoError(t, err)
	_, err = l.Set(tk.ID, Change{State: task.Done, Force: true})
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	trees.mergedErr = errors.New("git merge-base: stopped: context canceled")

	// The deadline falls while Merged runs.
	l.Trees = cancelOnMerged{trees, cancel}

	got, err := l.GCContext(ctx, false, false)
	require.NoError(t, err, "the cut task was the last one: nothing was left undone")
	assert.Empty(t, got, "not reported as kept")
	assert.Empty(t, trees.removed)

	// The same error with the deadline not passed is a real answer.
	trees.mergedErr = errors.New("git merge-base: bad object")
	l.Trees = trees

	got, err = l.GCContext(context.Background(), false, false)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Contains(t, got[0].Kept, "bad object")
}

// cancelOnMerged ends its context while Merged runs.
type cancelOnMerged struct {
	*fakeTrees
	cancel context.CancelFunc
}

func (c cancelOnMerged) Merged(t worktree.Tree) (bool, error) {
	defer c.cancel()

	return c.fakeTrees.Merged(t)
}

// The whole path once against real git.
func TestWithRealGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}

	dir := t.TempDir()
	repo := filepath.Join(dir, "api")
	require.NoError(t, os.MkdirAll(repo, 0o700))

	run := testgit.For(t)

	run(repo, "init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a"), []byte("a"), 0o600))
	run(repo, "add", ".")
	run(repo, "commit", "-q", "-m", "a")

	now := time.Now()
	l := &Ledger{Store: &task.Store{Dir: filepath.Join(dir, "tasks")}, Trees: Git{}, Dir: dir,
		Worktrees: filepath.Join(dir, "wt"), Now: func() time.Time { return now }}

	tk, err := l.New(NewTask{Role: "dev", Asked: "x", Repo: "api", Worktree: true})
	require.NoError(t, err)

	require.NoError(t, os.WriteFile(filepath.Join(tk.Worktree, "b"), []byte("b"), 0o600))
	_, err = l.Set(tk.ID, Change{State: task.Done})
	require.ErrorIs(t, err, ErrDirty)

	run(tk.Worktree, "add", ".")
	run(tk.Worktree, "commit", "-q", "-m", "b")
	_, err = l.Set(tk.ID, Change{State: task.Done})
	require.NoError(t, err)

	got, err := l.GC(false, false)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Contains(t, got[0].Kept, "not merged")

	run(repo, "merge", "-q", "--ff-only", tk.Branch)

	got, err = l.GC(false, false)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.True(t, got[0].Removed)

	_, err = os.Stat(tk.Worktree)
	assert.True(t, os.IsNotExist(err))

	// The same branch name again fails cleanly and leaves a dropped record.
	run(repo, "branch", "zmina/t-2")

	_, err = l.New(NewTask{Role: "dev", Asked: "y", Repo: "api", Worktree: true})
	require.Error(t, err)

	t2, _ := l.Store.Get("T-2")
	assert.Equal(t, task.Dropped, t2.State)
}

func TestNewKeepsWhatTheRoutesSaid(t *testing.T) {
	l, _ := fixture(t, "")

	plain, err := l.New(NewTask{Role: "dev", Asked: "x"})
	require.NoError(t, err)
	assert.Nil(t, plain.Route)

	routed, err := l.New(NewTask{Role: "dev2", Asked: "y", Route: &task.Route{Rule: 6, Name: "pool by limits", Why: "w", Said: "dev", Override: "o"}})
	require.NoError(t, err)

	got, err := l.Store.Get(routed.ID)
	require.NoError(t, err)
	assert.Equal(t, &task.Route{Rule: 6, Name: "pool by limits", Why: "w", Said: "dev", Override: "o"}, got.Route)
}

func TestNewKeepsCriteriaAndRefusesABadOne(t *testing.T) {
	l, _ := fixture(t, "")

	tk, err := l.New(NewTask{Role: "dev", Asked: "x", Criteria: []string{" tests pass ", "docs name the flag"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"tests pass", "docs name the flag"}, tk.Criteria)

	got, err := l.Store.Get(tk.ID)
	require.NoError(t, err)
	assert.Equal(t, tk.Criteria, got.Criteria)

	_, err = l.New(NewTask{Role: "dev", Asked: "x", Criteria: []string{"one\ntwo"}})
	require.ErrorContains(t, err, "one line")
	_, err = l.New(NewTask{Role: "dev", Asked: "x", Criteria: []string{""}})
	require.ErrorContains(t, err, "not empty")

	all, err := l.Store.All()
	require.NoError(t, err)
	assert.Len(t, all, 1, "a refused task leaves no record")
}

func TestSetReplacesAndClearsCriteria(t *testing.T) {
	l, _ := fixture(t, "")

	tk, err := l.New(NewTask{Role: "dev", Asked: "x", Criteria: []string{"a"}})
	require.NoError(t, err)

	next := []string{"b", "c"}
	got, err := l.Set(tk.ID, Change{Criteria: &next})
	require.NoError(t, err)
	assert.Equal(t, []string{"b", "c"}, got.Criteria, "the list is replaced, not added to")

	none := []string{}
	got, err = l.Set(tk.ID, Change{Criteria: &none})
	require.NoError(t, err)
	assert.Empty(t, got.Criteria)

	stored, err := l.Store.Get(tk.ID)
	require.NoError(t, err)
	assert.Empty(t, stored.Criteria)

	_, err = l.Set(tk.ID, Change{})
	assert.ErrorContains(t, err, "nothing to change", "no criteria given is no change")

	bad := []string{"a", ""}
	_, err = l.Set(tk.ID, Change{Criteria: &bad})
	assert.ErrorContains(t, err, "not empty")
}

func TestDoneNeedsAResultWhenTheTaskHasCriteria(t *testing.T) {
	l, _ := fixture(t, "")

	tk, err := l.New(NewTask{Role: "dev", Asked: "x", Criteria: []string{"tests pass"}})
	require.NoError(t, err)

	_, err = l.Set(tk.ID, Change{State: task.Done})
	require.ErrorIs(t, err, ErrNoResult)
	assert.Equal(t, "T-1: has criteria and no saved result: save one with zmina task result T-1 --file <json> "+
		"(--force closes it anyway)", err.Error())

	_, err = l.Set(tk.ID, Change{State: task.Dropped})
	require.NoError(t, err, "dropping gives the work up: no result to show")

	_, err = l.Set(tk.ID, Change{State: task.Open})
	require.NoError(t, err)

	got, err := l.Set(tk.ID, Change{State: task.Done, Force: true})
	require.NoError(t, err)
	assert.Equal(t, task.Done, got.State, "--force closes it anyway")

	_, err = l.Set(tk.ID, Change{State: task.Open})
	require.NoError(t, err)

	stored, err := l.Store.Get(tk.ID)
	require.NoError(t, err)

	stored.Result = &record.Ref{Revision: "abc123", Task: stored.ID}
	require.NoError(t, l.Store.Put(stored))

	got, err = l.Set(tk.ID, Change{State: task.Done})
	require.NoError(t, err)
	assert.Equal(t, task.Done, got.State, "a saved result lets it close")
}

func TestDoneWithoutCriteriaNeedsNoResult(t *testing.T) {
	l, _ := fixture(t, "")

	tk, err := l.New(NewTask{Role: "dev", Asked: "x"})
	require.NoError(t, err)

	got, err := l.Set(tk.ID, Change{State: task.Done})
	require.NoError(t, err)
	assert.Equal(t, task.Done, got.State)
}

func TestRefsAddedTakenAndRepeatedChangeNothing(t *testing.T) {
	l, _ := fixture(t, "")

	tk, err := l.New(NewTask{Role: "dev", Asked: "x", Refs: []string{"ISS-7", " ISS-7 "}})
	require.NoError(t, err)
	assert.Equal(t, []string{"ISS-7"}, tk.Refs)

	got, err := l.Set(tk.ID, Change{Refs: []string{"acme/shop!12", "ISS-7"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"ISS-7", "acme/shop!12"}, got.Refs)

	_, err = l.Set(tk.ID, Change{Refs: []string{"ISS-7"}, Unrefs: []string{"Q-1"}})
	require.ErrorIs(t, err, ErrRefsAsAsked, "every ref already as asked: nothing written, not a failure")

	_, err = l.Set(tk.ID, Change{Refs: []string{"Q-1"}, Unrefs: []string{"Q-1"}})
	require.ErrorContains(t, err, "both added and taken away")

	_, err = l.Set(tk.ID, Change{Refs: []string{"has space"}})
	require.ErrorContains(t, err, "one word")

	got, err = l.Set(tk.ID, Change{Unrefs: []string{"ISS-7", "acme/shop!12"}})
	require.NoError(t, err)
	assert.Nil(t, got.Refs, "the last ref taken leaves none")

	read, err := l.Store.Get(tk.ID)
	require.NoError(t, err)
	assert.Nil(t, read.Refs)

	_, err = l.Set(tk.ID, Change{})
	require.ErrorContains(t, err, "--ref")
}
