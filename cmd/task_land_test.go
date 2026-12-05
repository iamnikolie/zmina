package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/task"
)

// zmina task land moves the integration branch only to a HEAD that holds it, records the landing on the task and in the log, and
// refuses a branch not merged in, a HEAD already landed, a branch checked out, and a caller that is not the task's.
func TestTaskLandMovesTheBranchOnlyOverItsOwnHead(t *testing.T) {
	file, git := afterMergeCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")
	wt := afterMergeTask(t, file, "T-1").Worktree

	rev := func(dir, ref string) string {
		t.Helper()

		out, err := exec.Command("git", "-C", dir, "rev-parse", ref).Output()
		require.NoError(t, err)

		return strings.TrimSpace(string(out))
	}

	// next has a commit the worktree does not hold yet.
	git(repo, "branch", "next", "main")
	other, err := exec.Command("git", "-C", repo, "-c", "user.email=t@t", "-c", "user.name=t", "commit-tree", "main^{tree}", "-p", "main",
		"-m", "other").Output()
	require.NoError(t, err)
	git(repo, "update-ref", "refs/heads/next", strings.TrimSpace(string(other)))
	old := rev(repo, "next")

	t.Chdir(wt)

	t.Setenv("ZMINA_ROLE", "designer")
	_, _, err = zm(t, file, "task", "land", "T-1", "--into", "next")
	require.ErrorContains(t, err, "only the task's role (dev), the dispatcher or the owner lands it")
	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err = zm(t, file, "task", "land", "T-1", "--into", "next")
	require.ErrorContains(t, err, "is not in HEAD")
	assert.Equal(t, old, rev(repo, "next"), "next stays where it was")
	assert.Nil(t, afterMergeTask(t, file, "T-1").Landed)

	_, _, err = zm(t, file, "task", "land", "T-1", "--into", "main")
	require.ErrorContains(t, err, "main is checked out in")

	git(wt, "merge", "--no-edit", "-q", "next")
	head := rev(wt, "HEAD")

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

	out, _, err = zm(t, file, "task", "land", "T-1", "--into", "next")
	require.NoError(t, err, "a land run again after it was recorded changes nothing")
	assert.Equal(t, "T-1 already landed: next "+head[:7]+" (was "+old[:7]+"); nothing to do\n", out)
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
	old := gitOut(t, repo, "rev-parse", "next")
	head := gitOut(t, wt, "rev-parse", "HEAD")

	_, _, err := zm(t, file, "task", "new", "dev", "--repo", "api", "--title", "Fix the logout", "fix the logout")
	require.NoError(t, err)

	t.Chdir(wt)
	t.Setenv("ZMINA_ROLE", "dev")

	dir := taskStore(mustCrew(t, file)).Dir
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	landMoved = func() { require.NoError(t, os.Chmod(dir, 0o500)) }
	t.Cleanup(func() { landMoved = func() {} })

	_, _, err = zm(t, file, "task", "land", "T-1", "--into", "next")
	require.ErrorContains(t, err, "landing is not recorded")
	assert.Equal(t, head, gitOut(t, repo, "rev-parse", "next"), "the branch moved")

	landMoved = func() {}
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
	require.NoError(t, taskStore(mustCrew(t, file)).Put(other))

	_, _, err = zm(t, file, "task", "land", "T-1", "--into", "next")
	require.ErrorContains(t, err, "nothing to land", "a landing under way to another commit is not this one")
	require.NoError(t, taskStore(mustCrew(t, file)).Put(tk))

	out, _, err := zm(t, file, "task", "land", "T-1", "--into", "next")
	require.NoError(t, err)
	assert.Equal(t, "T-1 landed: next "+head[:7]+" (was "+old[:7]+"), recorded on a retry\n", out)

	tk = afterMergeTask(t, file, "T-1")
	assert.Nil(t, tk.Landing)
	require.NotNil(t, tk.Landed)
	assert.Equal(t, "next", tk.Landed.Into)
	assert.Equal(t, head, tk.Landed.Commit)
	assert.Equal(t, old, tk.Landed.Prev)

	out, _, err = zm(t, file, "task", "land", "T-1", "--into", "next")
	require.NoError(t, err)
	assert.Equal(t, "T-1 already landed: next "+head[:7]+" (was "+old[:7]+"); nothing to do\n", out)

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
	old := gitOut(t, repo, "rev-parse", "next")
	head := gitOut(t, tk.Worktree, "rev-parse", "HEAD")
	aside := gitOut(t, repo, "-c", "user.email=t@t", "-c", "user.name=t", "commit-tree", old+"^{tree}", "-p", old, "-m", "aside")

	prior := &task.Landed{Into: "next", Commit: aside, Prev: old}
	tk.Landing = prior
	require.NoError(t, taskStore(mustCrew(t, file)).Put(tk))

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
	assert.Equal(t, head, gitOut(t, repo, "rev-parse", "next"))

	tk = afterMergeTask(t, file, "T-1")
	assert.Nil(t, tk.Landing)
	require.NotNil(t, tk.Landed)
	assert.Equal(t, old, tk.Landed.Prev)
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
