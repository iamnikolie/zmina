package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

	_, _, err = zm(t, file, "task", "land", "T-1", "--into", "next")
	require.ErrorContains(t, err, "nothing to land")
}
