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

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/tasking"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/testgit"
)

// zmina task land moves the integration branch only to a HEAD that holds it, records the landing on the task and in the log, and
// refuses a branch not merged in, a HEAD already landed, a branch checked out, and a caller that is not the task's.
func TestTaskLandMovesTheBranchOnlyOverItsOwnHead(t *testing.T) {
	file, git := afterMergeCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")
	wt := afterMergeTask(t, file, "T-1").Worktree

	rev := func(dir, ref string) string {
		t.Helper()

		return testgit.Run(t, dir, "rev-parse", ref)
	}

	// next has a commit the worktree does not hold yet.
	git(repo, "branch", "next", "main")
	other := git(repo, "commit-tree", "main^{tree}", "-p", "main", "-m", "other")
	git(repo, "update-ref", "refs/heads/next", other)
	old := rev(repo, "next")

	t.Chdir(wt)

	t.Setenv("ZMINA_ROLE", "designer")
	_, _, err := zm(t, file, "task", "land", "T-1", "--into", "next")
	require.ErrorContains(t, err, "only the task's role (dev), the dispatcher or the owner lands it")
	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err = zm(t, file, "task", "land", "T-1", "--into", "next")
	require.ErrorContains(t, err, "is not in HEAD")
	assert.Equal(t, old, rev(repo, "next"), "next stays where it was")
	assert.Nil(t, afterMergeTask(t, file, "T-1").Landed)

	_, _, err = zm(t, file, "task", "land", "T-1", "--into", "main")
	require.ErrorContains(t, err, "main is not landed on: a task lands on the integration branch")

	git(wt, "merge", "--no-edit", "-q", "next")
	head := rev(wt, "HEAD")

	// A zmina a done check started acts for no one: it lands nothing, even where the role itself would.
	t.Setenv("ZMINA_IN_CHECK", "1")
	_, _, err = zm(t, file, "task", "land", "T-1", "--into", "next")
	require.ErrorContains(t, err, "acts for no one")
	assert.Equal(t, old, rev(repo, "next"), "next stays where it was")
	assert.Nil(t, afterMergeTask(t, file, "T-1").Landed)
	t.Setenv("ZMINA_IN_CHECK", "")

	out, _, err := zm(t, file, "task", "land", "T-1", "--into", "next")
	require.NoError(t, err)
	assert.Equal(t, "T-1 landed: next "+head[:7]+" (was "+old[:7]+")\n", out)
	assert.Equal(t, head, rev(repo, "next"))

	l := afterMergeTask(t, file, "T-1").Landed
	require.NotNil(t, l)
	assert.Equal(t, "next", l.Into)
	assert.Equal(t, head, l.Commit)
	assert.Equal(t, old, l.Prev)
	assert.False(t, l.At.IsZero())

	raw, err := os.ReadFile(mustCrew(t, file).Layout().Events())
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"landed"`)

	out, _, err = zm(t, file, "task", "show", "T-1")
	require.NoError(t, err)
	assert.Contains(t, out, "landed: next "+head[:7]+" (was "+old[:7]+") at ")

	_, _, err = zm(t, file, "task", "land", "T-1", "--into", "next")
	require.ErrorContains(t, err, "T-1 not landed: it landed already (next "+head[:7]+" (was "+old[:7]+"))",
		"a land run again after it was recorded is refused")
	assert.Equal(t, l, afterMergeTask(t, file, "T-1").Landed)
}

// A landing whose record fails after the branch moved is written down before the move, and the same land run again from the same
// HEAD records it once; a land of another task, or of another commit, onto the branch already at HEAD is still refused.
func TestTaskLandRecordsOnARetryALandingWhoseRecordFailed(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a directory without write permission")
	}

	file, git := afterMergeCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")
	wt := afterMergeTask(t, file, "T-1").Worktree
	git(repo, "branch", "next", "main")
	old := testgit.Run(t, repo, "rev-parse", "next")
	head := testgit.Run(t, wt, "rev-parse", "HEAD")

	_, _, err := zm(t, file, "task", "new", "dev", "--repo", "api", "--title", "Fix the logout", "fix the logout")
	require.NoError(t, err)

	t.Chdir(wt)
	t.Setenv("ZMINA_ROLE", "dev")

	dir := cli.TaskStore(mustCrew(t, file)).Dir
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	tasking.LandMoved = func() { require.NoError(t, os.Chmod(dir, 0o500)) }
	t.Cleanup(func() { tasking.LandMoved = func() {} })

	_, _, err = zm(t, file, "task", "land", "T-1", "--into", "next")
	require.ErrorContains(t, err, "landing is not recorded")
	assert.Equal(t, head, testgit.Run(t, repo, "rev-parse", "next"), "the branch moved")

	tasking.LandMoved = func() {}
	require.NoError(t, os.Chmod(dir, 0o700))

	tk := afterMergeTask(t, file, "T-1")
	assert.Nil(t, tk.Landed)
	require.NotNil(t, tk.Landing)
	assert.Equal(t, task.Landed{Into: "next", Commit: head, Prev: old}, *tk.Landing)

	_, _, err = zm(t, file, "task", "land", "T-2", "--into", "next")
	require.ErrorContains(t, err, "nothing to land", "another task's land does not take T-1's landing")
	assert.Nil(t, afterMergeTask(t, file, "T-2").Landed)

	other := tk
	other.Landing = &task.Landed{Into: "next", Commit: old, Prev: head}
	require.NoError(t, cli.TaskStore(mustCrew(t, file)).Put(other))

	_, _, err = zm(t, file, "task", "land", "T-1", "--into", "next")
	require.ErrorContains(t, err, "nothing to land", "a landing under way to another commit is not this one")
	require.NoError(t, cli.TaskStore(mustCrew(t, file)).Put(tk))

	out, _, err := zm(t, file, "task", "land", "T-1", "--into", "next")
	require.NoError(t, err)
	assert.Equal(t, "T-1 landed: next "+head[:7]+" (was "+old[:7]+"), recorded on a retry\n", out)

	tk = afterMergeTask(t, file, "T-1")
	assert.Nil(t, tk.Landing)
	require.NotNil(t, tk.Landed)
	assert.Equal(t, "next", tk.Landed.Into)
	assert.Equal(t, head, tk.Landed.Commit)
	assert.Equal(t, old, tk.Landed.Prev)

	_, _, err = zm(t, file, "task", "land", "T-1", "--into", "next")
	require.ErrorContains(t, err, "it landed already")

	raw, err := os.ReadFile(mustCrew(t, file).Layout().Events())
	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(string(raw), `"landed"`), "recorded once")
}

// A landing under way whose branch never moved there (the run stopped before the move) does not stand in the way of a land, and a
// land whose own move fails puts it back.
func TestTaskLandIgnoresALandingThatNeverMoved(t *testing.T) {
	file, git := afterMergeCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")
	tk := afterMergeTask(t, file, "T-1")
	git(repo, "branch", "next", "main")
	old := testgit.Run(t, repo, "rev-parse", "next")
	head := testgit.Run(t, tk.Worktree, "rev-parse", "HEAD")
	aside := testgit.Run(t, repo, "commit-tree", old+"^{tree}", "-p", old, "-m", "aside")

	prior := &task.Landed{Into: "next", Commit: aside, Prev: old}
	tk.Landing = prior
	require.NoError(t, cli.TaskStore(mustCrew(t, file)).Put(tk))

	t.Chdir(tk.Worktree)
	t.Setenv("ZMINA_ROLE", "dev")

	path := os.Getenv("PATH")
	gitBeforeUpdateRef(t, "exit 1")
	_, _, err := zm(t, file, "task", "land", "T-1", "--into", "next")
	require.ErrorContains(t, err, "did not move")
	t.Setenv("PATH", path)
	assert.Equal(t, prior, afterMergeTask(t, file, "T-1").Landing, "the landing before the failed move is put back")

	out, _, err := zm(t, file, "task", "land", "T-1", "--into", "next")
	require.NoError(t, err)
	assert.Equal(t, "T-1 landed: next "+head[:7]+" (was "+old[:7]+")\n", out)
	assert.Equal(t, head, testgit.Run(t, repo, "rev-parse", "next"))

	tk = afterMergeTask(t, file, "T-1")
	assert.Nil(t, tk.Landing)
	require.NotNil(t, tk.Landed)
	assert.Equal(t, old, tk.Landed.Prev)
}

// main is never landed on, checked out or not, by any spelling git takes for it on a case-blind disk: nothing moves, and the
// refusal names the way main does move.
func TestTaskLandIntoMainIsRefused(t *testing.T) {
	file, git := afterMergeCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")
	wt := afterMergeTask(t, file, "T-1").Worktree
	git(repo, "branch", "next", "main")
	git(repo, "checkout", "-q", "--detach")
	mainWas, nextWas := testgit.Run(t, repo, "rev-parse", "main"), testgit.Run(t, repo, "rev-parse", "next")

	t.Chdir(wt)
	t.Setenv("ZMINA_ROLE", "dev")

	for _, into := range []string{"main", "MAIN"} {
		_, _, err := zm(t, file, "task", "land", "T-1", "--into", into)
		require.ErrorContains(t, err, "main is not landed on: a task lands on the integration branch (--into next), and its "+
			"lander merges main by hand after the batch rule", into)
	}

	assert.Equal(t, mainWas, testgit.Run(t, repo, "rev-parse", "main"), "main stays where it was")
	assert.Equal(t, nextWas, testgit.Run(t, repo, "rev-parse", "next"), "next stays where it was")

	tk := afterMergeTask(t, file, "T-1")
	assert.Nil(t, tk.Landed)
	assert.Nil(t, tk.Landing)
}

// A done task lands only at the commit its closing check ran at: closed at another head (or with no check), the land is refused
// before any write and next stays; at that very head it lands. An open task lands with no check (the test above).
func TestTaskLandOfADoneTaskOnlyAtItsCheckedHead(t *testing.T) {
	file, git := afterMergeCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")
	tk := afterMergeTask(t, file, "T-1")
	git(repo, "branch", "next", "main")
	old := testgit.Run(t, repo, "rev-parse", "next")
	head := testgit.Run(t, tk.Worktree, "rev-parse", "HEAD")
	store := cli.TaskStore(mustCrew(t, file))

	t.Chdir(tk.Worktree)
	t.Setenv("ZMINA_ROLE", "dev")

	tk.State = task.Done
	tk.Closed = &task.Closure{By: "dev", State: task.Done, At: time.Now().Add(-30 * 24 * time.Hour)}

	for _, check := range []*donecheck.Result{nil, {Run: "true", Commit: old}} {
		tk.Closed.Check = check
		require.NoError(t, store.Put(tk))

		_, _, err := zm(t, file, "task", "land", "T-1", "--into", "next")
		require.ErrorContains(t, err, "T-1 not landed: it is done and its closing check did not run at "+head[:7])
		assert.Equal(t, old, testgit.Run(t, repo, "rev-parse", "next"), "next stays where it was")

		got := afterMergeTask(t, file, "T-1")
		assert.Nil(t, got.Landing, "nothing is written")
		assert.Nil(t, got.Landed)
	}

	checkedAtHead(t, file, "T-1")

	out, _, err := zm(t, file, "task", "land", "T-1", "--into", "next")
	require.NoError(t, err)
	assert.Equal(t, "T-1 landed: next "+head[:7]+" (was "+old[:7]+")\n", out)
	assert.Equal(t, head, testgit.Run(t, repo, "rev-parse", "next"))
}

// checkedAtHead gives done task id the closing check a close at this directory's HEAD writes, so that it may land there.
func checkedAtHead(t *testing.T, file, id string) {
	t.Helper()

	store := cli.TaskStore(mustCrew(t, file))
	tk, err := store.Get(id)
	require.NoError(t, err)
	require.NotNil(t, tk.Closed)

	tk.Closed.Check = &donecheck.Result{Run: "true", Commit: testgit.Run(t, ".", "rev-parse", "HEAD")}
	require.NoError(t, store.Put(tk))
}

// gitBeforeUpdateRef puts a git on PATH that runs before (shell, with $REAL_GIT the real git) ahead of each update-ref zmina asks
// for, then the real git: another writer at the compare-and-swap.
func gitBeforeUpdateRef(t *testing.T, before string) {
	t.Helper()

	real, err := exec.LookPath("git")
	require.NoError(t, err)

	dir := t.TempDir()
	t.Setenv("REAL_GIT", real)
	script := "#!/bin/sh\nif [ \"$3\" = update-ref ]; then\n" + before + "\nfi\nexec \"$REAL_GIT\" \"$@\"\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o700))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}
