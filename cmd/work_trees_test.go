package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
)

// treesCrew is afterMergeCrew whose crew file asks for worktrees to be collected (worktree_gc: daily).
func treesCrew(t *testing.T) (string, func(dir string, args ...string) string) {
	t.Helper()

	file, git := afterMergeCrew(t)
	raw := mustRead(t, file)
	require.NoError(t, os.WriteFile(file, []byte(strings.Replace(string(raw), "roles:\n", "worktree_gc: daily\nroles:\n", 1)), 0o600))

	return file, git
}

// branchThere reports whether repo has branch.
func branchThere(t *testing.T, repo, branch string) bool {
	t.Helper()

	return exec.Command("git", "-C", repo, "show-ref", "--verify", "--quiet", "refs/heads/"+branch).Run() == nil
}

// workTreeOf is the record work id keeps of step's branch.
func workTreeOf(t *testing.T, file, id, step string) work.Tree {
	t.Helper()

	for _, tr := range getWork(t, file, id).Trees {
		if tr.Task == step {
			return tr
		}
	}

	require.Failf(t, "no branch recorded", "%s has no branch of %s", id, step)

	return work.Tree{}
}

// A work whose step landed rebased (never an ancestor of main) closes as done and takes the step's branch and worktree with it,
// judged by the landing it records on the task; the work page says what went.
func TestWorkCloseRemovesARebasedLanding(t *testing.T) {
	file, git := treesCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")
	tk := afterMergeTask(t, file, "T-1")
	require.Equal(t, []string{"W-1"}, tk.Works)

	reachedCommit(t, git, repo, "other")
	git(repo, "cherry-pick", tk.Fork+".."+tk.Branch)
	reachedDone(t, file, "T-1")

	workBeatRun(t, file, time.Now())

	w := getWork(t, file, "W-1")
	require.Equal(t, work.Done, w.State)
	assert.False(t, w.TreesAt.IsZero())
	assert.False(t, branchThere(t, repo, tk.Branch), "the branch went")
	assert.NoDirExists(t, tk.Worktree)

	tr := workTreeOf(t, file, "W-1", "T-1")
	assert.Equal(t, work.TreeWent, tr.State)
	assert.Contains(t, tr.Why, "by patch")

	r := afterMergeTask(t, file, "T-1").Reached
	require.NotNil(t, r, "the landing it was judged by is recorded")
	assert.Equal(t, task.ReachedPatch, r.How)

	out, _, err := zm(t, file, "work", "show", "W-1")
	require.NoError(t, err)
	assert.Contains(t, out, "branches (on its close)")
	assert.Contains(t, out, "T-1  "+tk.Branch+" went: main")

	// A later beat leaves the record as it is: nothing stayed.
	workBeatRun(t, file, time.Now().Add(2*work.TreesEvery))
	assert.Equal(t, w.TreesAt, getWork(t, file, "W-1").TreesAt)
}

// A step whose work did not land, or whose worktree has changes, keeps its branch and worktree, and the work page says why.
func TestWorkCloseKeepsWhatDidNotLandOrIsDirty(t *testing.T) {
	file, git := treesCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")
	tk := afterMergeTask(t, file, "T-1")

	reachedDone(t, file, "T-1")
	workBeatRun(t, file, time.Now())

	require.Equal(t, work.Done, getWork(t, file, "W-1").State)
	assert.True(t, branchThere(t, repo, tk.Branch))
	assert.DirExists(t, tk.Worktree)

	tr := workTreeOf(t, file, "W-1", "T-1")
	assert.Equal(t, work.TreeStayed, tr.State)
	assert.Equal(t, "its work did not land in main", tr.Why)

	out, _, err := zm(t, file, "work", "show", "W-1")
	require.NoError(t, err)
	assert.Contains(t, out, "T-1  "+tk.Branch+" stayed: its work did not land in main")

	// It lands, with a file left in the worktree: it stays for the changes, looked at again only after work.TreesEvery.
	git(repo, "merge", "-q", "--ff-only", tk.Branch)
	require.NoError(t, os.WriteFile(filepath.Join(tk.Worktree, "notes"), []byte("x"), 0o600))

	workBeatRun(t, file, time.Now().Add(time.Minute))
	assert.Equal(t, "its work did not land in main", workTreeOf(t, file, "W-1", "T-1").Why, "not looked at again so soon")

	workBeatRun(t, file, time.Now().Add(2*work.TreesEvery))
	assert.Equal(t, "uncommitted changes in "+tk.Worktree, workTreeOf(t, file, "W-1", "T-1").Why)
	assert.True(t, branchThere(t, repo, tk.Branch))

	// Clean, it goes.
	require.NoError(t, os.Remove(filepath.Join(tk.Worktree, "notes")))
	workBeatRun(t, file, time.Now().Add(4*work.TreesEvery))
	assert.Equal(t, work.TreeWent, workTreeOf(t, file, "W-1", "T-1").State)
	assert.False(t, branchThere(t, repo, tk.Branch))
}

// A branch another live branch builds on stays, named, while the branch on it is there, and goes once it is gone; an open batch
// holds it the same way until an accept record took the batch in at the head it has.
func TestWorkCloseKeepsABranchOthersBuildOn(t *testing.T) {
	file, git := treesCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")
	tk := afterMergeTask(t, file, "T-1")
	base := reachedRev(t, repo, "main")

	// A task of another work stacked on T-1's branch, and a batch with T-1's work and more.
	_, _, err := zm(t, file, "task", "new", "dev", "--repo", "api", "--worktree", "--base", tk.Branch, "--title", "More", "more")
	require.NoError(t, err)

	stacked := afterMergeTask(t, file, "T-2")
	require.Equal(t, tk.Branch, stacked.Base)
	require.NotEqual(t, tk.Works, stacked.Works)

	git(repo, "branch", "next", tk.Branch)
	reachedCommit(t, git, repo, "on-main")
	git(repo, "checkout", "-q", "next")
	reachedCommit(t, git, repo, "batch")
	git(repo, "checkout", "-q", "main")

	git(repo, "cherry-pick", tk.Fork+".."+tk.Branch)
	reachedDone(t, file, "T-1")

	now := time.Now()
	workBeatRun(t, file, now)

	tr := workTreeOf(t, file, "W-1", "T-1")
	assert.Equal(t, work.TreeStayed, tr.State)
	assert.Contains(t, tr.Why, "T-2 ("+stacked.Branch+")")
	assert.Contains(t, tr.Why, "branch next")
	assert.True(t, branchThere(t, repo, tk.Branch))

	// The stacked branch goes: the open batch still holds it.
	git(repo, "worktree", "remove", stacked.Worktree)
	git(repo, "branch", "-D", stacked.Branch)

	now = now.Add(2 * work.TreesEvery)
	workBeatRun(t, file, now)

	tr = workTreeOf(t, file, "W-1", "T-1")
	assert.Equal(t, work.TreeStayed, tr.State)
	assert.Equal(t, "branch next builds on it", tr.Why)

	// The batch taken in at its head is not open: T-1's branch goes.
	_, err = cli.AskStore(mustCrew(t, file)).Add(asks.Ask{Kind: asks.Decided, Text: "Took next into local main", Reason: "green",
		Rule: &asks.Rule{Kind: rule.KindAccept, Branch: "next", Head: reachedRev(t, repo, "next"), Base: base}}, time.Now())
	require.NoError(t, err)

	workBeatRun(t, file, now.Add(2*work.TreesEvery))
	assert.Equal(t, work.TreeWent, workTreeOf(t, file, "W-1", "T-1").State)
	assert.False(t, branchThere(t, repo, tk.Branch))
	assert.True(t, branchThere(t, repo, "next"), "not the work's")
}

// Two steps of one work, the second stacked on the first, both landed: one pass takes both, the one built on after the one on it.
func TestWorkCloseRemovesAStackInOnePass(t *testing.T) {
	file, git := treesCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")
	tk := afterMergeTask(t, file, "T-1")

	_, _, err := zm(t, file, "task", "new", "dev", "--work", "W-1", "--repo", "api", "--worktree", "--base", tk.Branch, "--title", "More",
		"more")
	require.NoError(t, err)

	stacked := afterMergeTask(t, file, "T-2")
	reachedCommit(t, git, stacked.Worktree, "more")

	git(repo, "cherry-pick", tk.Fork+".."+stacked.Branch)
	reachedDone(t, file, "T-1")
	reachedDone(t, file, "T-2")

	workBeatRun(t, file, time.Now())

	require.Equal(t, work.Done, getWork(t, file, "W-1").State)
	assert.Equal(t, work.TreeWent, workTreeOf(t, file, "W-1", "T-1").State)
	assert.Equal(t, work.TreeWent, workTreeOf(t, file, "W-1", "T-2").State)
	assert.False(t, branchThere(t, repo, tk.Branch))
	assert.False(t, branchThere(t, repo, stacked.Branch))
}

// zmina work done takes the branches at once and says so; a reopen clears the record, and a work dropped keeps its branches.
func TestWorkDoneByHandRemovesAtOnce(t *testing.T) {
	file, git := treesCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")
	tk := afterMergeTask(t, file, "T-1")

	git(repo, "merge", "-q", "--ff-only", tk.Branch)
	reachedDone(t, file, "T-1")

	out, _, err := zm(t, file, "work", "done", "W-1")
	require.NoError(t, err)
	assert.Contains(t, out, "W-1 branches: 1 went")
	assert.False(t, branchThere(t, repo, tk.Branch))

	_, _, err = zm(t, file, "work", "reopen", "W-1")
	require.NoError(t, err)

	w := getWork(t, file, "W-1")
	assert.Empty(t, w.Trees)
	assert.True(t, w.TreesAt.IsZero())
}

// A dropped work is not torn down here: its branches stay for the preserve that keeps them first.
func TestWorkDroppedKeepsItsBranches(t *testing.T) {
	file, git := treesCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")
	tk := afterMergeTask(t, file, "T-1")

	git(repo, "merge", "-q", "--ff-only", tk.Branch)
	reachedDone(t, file, "T-1")

	_, _, err := zm(t, file, "work", "drop", "W-1")
	require.NoError(t, err)

	workBeatRun(t, file, time.Now())
	assert.True(t, branchThere(t, repo, tk.Branch))
	assert.Empty(t, getWork(t, file, "W-1").Trees)
}

// A landed step whose check after merge has not seen the merge yet keeps its branch, as the daily sweep does: the check finds the
// merge by it. Once the check saw it, the branch goes on the next look.
func TestWorkCloseWaitsForTheCheckAfterMerge(t *testing.T) {
	file, git := treesCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")
	tk := afterMergeTask(t, file, "T-1")

	git(repo, "merge", "-q", "--ff-only", tk.Branch)
	reachedDone(t, file, "T-1")

	store := cli.TaskStore(mustCrew(t, file))
	tk = afterMergeTask(t, file, "T-1")
	tk.AfterMerge = &task.AfterMerge{By: "dev", Set: time.Now()}
	require.NoError(t, store.Put(tk))

	now := time.Now()
	workBeatRun(t, file, now)

	tr := workTreeOf(t, file, "W-1", "T-1")
	assert.Equal(t, work.TreeStayed, tr.State)
	assert.Equal(t, "its check after merge has not seen the merge yet", tr.Why)
	assert.True(t, branchThere(t, repo, tk.Branch))

	tk = afterMergeTask(t, file, "T-1")
	tk.AfterMerge.Merged = time.Now()
	require.NoError(t, store.Put(tk))

	workBeatRun(t, file, now.Add(2*work.TreesEvery))
	assert.Equal(t, work.TreeWent, workTreeOf(t, file, "W-1", "T-1").State)
	assert.False(t, branchThere(t, repo, tk.Branch))
}

// A crew that does not collect worktrees (no worktree_gc, or off) keeps a closed work's branches: its switch covers the close too.
func TestWorkCloseKeepsBranchesUnlessTheCrewCollects(t *testing.T) {
	file, git := afterMergeCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")
	tk := afterMergeTask(t, file, "T-1")

	git(repo, "merge", "-q", "--ff-only", tk.Branch)
	reachedDone(t, file, "T-1")

	workBeatRun(t, file, time.Now())
	require.Equal(t, work.Done, getWork(t, file, "W-1").State)
	assert.True(t, branchThere(t, repo, tk.Branch))
	assert.Empty(t, getWork(t, file, "W-1").Trees)
}
