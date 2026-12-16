package cmd

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/cockpit"
	"github.com/iamnikolie/zmina/internal/cli/working"
	"github.com/iamnikolie/zmina/internal/reached"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/workops"
)

// branchesCrew is afterMergeCrew with a work W-1 whose step is T-1 (open, a commit on its branch); it returns the crew file, the
// repository and the git runner.
func branchesCrew(t *testing.T) (string, string, func(dir string, args ...string) string) {
	t.Helper()

	file, git := afterMergeCrew(t)

	_, _, err := zm(t, file, "work", "new", "--title", "The login works again", "--why", "alex asked", "--done-when", "alex logs in")
	require.NoError(t, err)

	_, _, err = zm(t, file, "work", "add", "W-1", "T-1")
	require.NoError(t, err)

	return file, filepath.Join(filepath.Dir(file), "api"), git
}

// workBranchesOf is the branches work show --json lists for W-1, by the task that made each.
func workBranchesOf(t *testing.T, file string) map[string]workops.WorkBranch {
	t.Helper()

	out, _, err := zm(t, file, "work", "show", "W-1", "--json")
	require.NoError(t, err)

	var v working.View
	require.NoError(t, json.Unmarshal([]byte(out), &v))

	got := map[string]workops.WorkBranch{}
	for _, b := range v.Branches {
		got[b.Task] = b
	}

	return got
}

// An open step's branch is live: its head and its worktree are named.
func TestWorkBranchLive(t *testing.T) {
	file, repo, _ := branchesCrew(t)
	tk := afterMergeTask(t, file, "T-1")

	b := workBranchesOf(t, file)["T-1"]
	assert.Equal(t, workops.BranchLive, b.State)
	assert.Equal(t, "dev", b.Role)
	assert.Equal(t, tk.Branch, b.Branch)
	assert.Equal(t, tk.Worktree, b.Worktree)
	assert.Equal(t, reachedRev(t, repo, tk.Branch), b.Head)
	assert.False(t, b.BranchGone)
	assert.False(t, b.WorktreeGone)

	out, _, err := zm(t, file, "work", "show", "W-1")
	require.NoError(t, err)
	assert.Contains(t, out, "\nbranches\n  T-1  live     api "+tk.Branch+" · head "+txt.ShortSHA(b.Head)+" · worktree "+tk.Worktree)
}

// A step whose landing record covers its branch is landed, with where, at which commit and how zmina knows, though its branch is
// not an ancestor of main; a branch that went on past the record is not landed for the work after it.
func TestWorkBranchLandedByTheRecord(t *testing.T) {
	file, repo, git := branchesCrew(t)
	tk := afterMergeTask(t, file, "T-1")

	reachedCommit(t, git, repo, "other")
	git(repo, "cherry-pick", tk.Fork+".."+tk.Branch)
	reachedDone(t, file, "T-1")
	afterMergeBeatAt(t, file, time.Now())

	r := afterMergeTask(t, file, "T-1").Reached
	require.NotNil(t, r)

	b := workBranchesOf(t, file)["T-1"]
	assert.Equal(t, workops.BranchLanded, b.State)
	require.NotNil(t, b.Reached)
	assert.Equal(t, *r, *b.Reached)
	assert.Nil(t, b.Stale)

	out, _, err := zm(t, file, "work", "show", "W-1")
	require.NoError(t, err)
	assert.Contains(t, out, "T-1  landed   api "+tk.Branch+" · "+reached.Words(*r)+", recorded by ticker · worktree")
	assert.Contains(t, out, "main "+txt.ShortSHA(r.Commit)+" by patch")

	// New work on the branch, after the record: the record says nothing of it.
	reachedCommit(t, git, tk.Worktree, "more")

	b = workBranchesOf(t, file)["T-1"]
	assert.Equal(t, workops.BranchUnlanded, b.State)
	assert.Nil(t, b.Reached)
	require.NotNil(t, b.Stale)
	assert.Equal(t, r.Head, b.Stale.Head)

	out, _, err = zm(t, file, "work", "show", "W-1")
	require.NoError(t, err)
	assert.Contains(t, out, "T-1  unlanded api "+tk.Branch+" · went on past its landing at "+txt.ShortSHA(r.Head))
}

// A landed step's branch stays landed when the branch and the worktree are gone: the record says where its work went.
func TestWorkBranchLandedAndRemoved(t *testing.T) {
	file, repo, git := branchesCrew(t)
	tk := afterMergeTask(t, file, "T-1")

	git(repo, "merge", "-q", "--no-ff", "-m", "merge", tk.Branch)
	reachedDone(t, file, "T-1")
	afterMergeBeatAt(t, file, time.Now())
	r := afterMergeTask(t, file, "T-1").Reached
	require.NotNil(t, r)

	git(repo, "worktree", "remove", "--force", tk.Worktree)
	git(repo, "branch", "-D", tk.Branch)

	b := workBranchesOf(t, file)["T-1"]
	assert.Equal(t, workops.BranchLanded, b.State)
	assert.Equal(t, task.ReachedMerge, b.Reached.How)
	assert.True(t, b.BranchGone)
	assert.True(t, b.WorktreeGone)
	assert.Empty(t, b.Head)

	out, _, err := zm(t, file, "work", "show", "W-1")
	require.NoError(t, err)
	assert.Contains(t, out, "T-1  landed   api "+tk.Branch+" · "+reached.Words(*r)+", recorded by ticker · worktree removed · branch removed\n")
}

// A closed step whose work is not landed, with an open task's branch stacked on it, is kept, and says which task builds on it.
func TestWorkBranchKeptByAStackedBranch(t *testing.T) {
	file, _, git := branchesCrew(t)
	parent := afterMergeTask(t, file, "T-1")
	reachedDone(t, file, "T-1")

	_, _, err := zm(t, file, "task", "new", "dev", "--work", "W-1", "--repo", "api", "--worktree", "--base", parent.Branch,
		"--title", "More", "more")
	require.NoError(t, err)
	reachedCommit(t, git, afterMergeTask(t, file, "T-2").Worktree, "more")

	got := workBranchesOf(t, file)
	assert.Equal(t, workops.BranchKept, got["T-1"].State)
	assert.Equal(t, []string{"T-2"}, got["T-1"].KeptBy)
	assert.Equal(t, workops.BranchLive, got["T-2"].State)

	out, _, err := zm(t, file, "work", "show", "W-1")
	require.NoError(t, err)
	assert.Contains(t, out, "T-1  kept     api "+parent.Branch+" · head ")
	assert.Contains(t, out, " · T-2 builds on it · ")

	// The task on top closed: the branch under it is kept no more.
	reachedDone(t, file, "T-2")
	assert.Equal(t, workops.BranchUnlanded, workBranchesOf(t, file)["T-1"].State)
}

// A closed step's branch that is still there and that nothing records landed is unlanded.
func TestWorkBranchUnlanded(t *testing.T) {
	file, _, _ := branchesCrew(t)
	reachedDone(t, file, "T-1")

	b := workBranchesOf(t, file)["T-1"]
	assert.Equal(t, workops.BranchUnlanded, b.State)
	assert.Nil(t, b.Reached)
	assert.NotEmpty(t, b.Head)
}

// A step's branch and worktree removed with no landing recorded are removed, whatever ancestry says.
func TestWorkBranchRemoved(t *testing.T) {
	file, repo, git := branchesCrew(t)
	tk := afterMergeTask(t, file, "T-1")
	reachedDone(t, file, "T-1")

	git(repo, "worktree", "remove", "--force", tk.Worktree)
	git(repo, "branch", "-D", tk.Branch)

	b := workBranchesOf(t, file)["T-1"]
	assert.Equal(t, workops.BranchRemoved, b.State)
	assert.True(t, b.BranchGone)
	assert.True(t, b.WorktreeGone)

	out, _, err := zm(t, file, "work", "show", "W-1")
	require.NoError(t, err)
	assert.Contains(t, out, "T-1  removed  api "+tk.Branch+" · worktree removed\n")
}

// The board's work page carries the same list.
func TestWorkPageListsItsBranches(t *testing.T) {
	file, _, _ := branchesCrew(t)
	tk := afterMergeTask(t, file, "T-1")

	var out bytes.Buffer

	a := &app{App: &cli.App{Out: &out, Err: &out, CrewFile: file}}

	p, err := cockpit.WorkPage(a.App, "here", "W-1", nil)
	require.NoError(t, err)
	require.Len(t, p.Branches, 1)
	assert.Equal(t, "T-1", p.Branches[0].Task)
	assert.Equal(t, tk.Branch, p.Branches[0].Branch)
	assert.Equal(t, workops.BranchLive, p.Branches[0].State)
}

// A work whose steps made no branch lists none, and work show prints no branches section.
func TestWorkBranchesNoneWithoutAWorktree(t *testing.T) {
	crewFile := testCrew(t, workCrewRoles)

	_, _, err := zm(t, crewFile, "work", "new", "--title", "A new release of the tool is out", "--why", "alex asked", "--done-when", "x")
	require.NoError(t, err)

	_, _, err = zm(t, crewFile, "task", "new", "dev", "--work", "W-1", "build the release")
	require.NoError(t, err)

	assert.Empty(t, workBranchesOf(t, crewFile))

	out, _, err := zm(t, crewFile, "work", "show", "W-1")
	require.NoError(t, err)
	assert.NotContains(t, out, "branches")
}
