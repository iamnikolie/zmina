package worktree

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A landing planned from one head of the branch does not move it once it moved to another: nothing changes and the error says
// where it is now. Planned again over the new head, it moves.
func TestLandMovesOnlyFromTheHeadItRead(t *testing.T) {
	repo := t.TempDir()
	run(t, repo, "init", "-q", "-b", "main")
	run(t, repo, "commit", "-q", "--allow-empty", "-m", "a")
	run(t, repo, "branch", "next")

	wt := filepath.Join(t.TempDir(), "wt")
	run(t, repo, "worktree", "add", "-q", "-b", "slice", wt, "next")
	run(t, wt, "commit", "-q", "--allow-empty", "-m", "slice")

	rev := func(dir, ref string) string {
		t.Helper()

		out, err := exec.Command("git", "-C", dir, "rev-parse", ref).Output()
		require.NoError(t, err)

		return strings.TrimSpace(string(out))
	}

	ctx := context.Background()

	l, err := PlanLand(ctx, wt, "next", repo)
	require.NoError(t, err)
	assert.Equal(t, rev(repo, "next"), l.Prev)
	assert.Equal(t, rev(wt, "HEAD"), l.Commit)

	// Another seat lands first: next moves on under this plan.
	other := filepath.Join(t.TempDir(), "other")
	run(t, repo, "worktree", "add", "-q", "-b", "other", other, "next")
	run(t, other, "commit", "-q", "--allow-empty", "-m", "other")
	run(t, repo, "update-ref", "refs/heads/next", rev(other, "HEAD"))

	err = l.Move(ctx)
	require.ErrorIs(t, err, ErrMoved)
	assert.Equal(t, rev(other, "HEAD"), rev(repo, "next"), "the other landing stands")

	_, err = PlanLand(ctx, wt, "next", repo)
	require.ErrorIs(t, err, ErrNotIn, "the new next is not merged in yet")

	run(t, wt, "merge", "-q", "--no-edit", "next")

	l, err = PlanLand(ctx, wt, "next", repo)
	require.NoError(t, err)
	require.NoError(t, l.Move(ctx))
	assert.Equal(t, rev(wt, "HEAD"), rev(repo, "next"))

	_, err = PlanLand(ctx, wt, "next", t.TempDir())
	require.Error(t, err, "a directory that is no checkout of the task's repository")

	_, err = PlanLand(ctx, wt, "no-such", repo)
	require.ErrorContains(t, err, "there is no branch no-such")
}

// A branch made a symbolic ref to another is never landed into: the move would go through it and move the branch it names (main).
// The plan refuses it, and a move planned before it became one replaces the link and leaves main where it was.
func TestLandNeverMovesThroughASymbolicRef(t *testing.T) {
	repo := t.TempDir()
	run(t, repo, "init", "-q", "-b", "main")
	run(t, repo, "commit", "-q", "--allow-empty", "-m", "a")
	run(t, repo, "branch", "next")

	wt := filepath.Join(t.TempDir(), "wt")
	run(t, repo, "worktree", "add", "-q", "-b", "slice", wt, "next")
	run(t, wt, "commit", "-q", "--allow-empty", "-m", "slice")

	rev := func(ref string) string {
		t.Helper()

		out, err := exec.Command("git", "-C", repo, "rev-parse", ref).Output()
		require.NoError(t, err)

		return strings.TrimSpace(string(out))
	}

	ctx := context.Background()
	main := rev("main")

	l, err := PlanLand(ctx, wt, "next", repo)
	require.NoError(t, err)

	run(t, repo, "symbolic-ref", "refs/heads/next", "refs/heads/main")

	_, err = PlanLand(ctx, wt, "next", repo)
	require.ErrorContains(t, err, "next is a symbolic ref to refs/heads/main")
	assert.Equal(t, main, rev("main"))

	require.NoError(t, l.Move(ctx))
	assert.Equal(t, main, rev("main"), "main stays where it was")
	assert.Equal(t, rev("refs/heads/slice"), rev("next"))
}
