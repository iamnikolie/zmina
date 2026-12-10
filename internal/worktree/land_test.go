package worktree

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A landing planned from one head of the branch does not move it once it moved to another: nothing changes and the error says
// where it is now. Planned again over the new head, it moves.
func TestLandMovesOnlyFromTheHeadItRead(t *testing.T) {
	repo := t.TempDir()
	testgit.Run(t, repo, "init", "-q", "-b", "main")
	testgit.Run(t, repo, "commit", "-q", "--allow-empty", "-m", "a")
	testgit.Run(t, repo, "branch", "next")

	wt := filepath.Join(t.TempDir(), "wt")
	testgit.Run(t, repo, "worktree", "add", "-q", "-b", "slice", wt, "next")
	testgit.Run(t, wt, "commit", "-q", "--allow-empty", "-m", "slice")

	rev := func(dir, ref string) string {
		t.Helper()

		return testgit.Run(t, dir, "rev-parse", ref)
	}

	ctx := context.Background()

	l, err := PlanLand(ctx, wt, "next", repo)
	require.NoError(t, err)
	assert.Equal(t, rev(repo, "next"), l.Prev)
	assert.Equal(t, rev(wt, "HEAD"), l.Commit)

	// Another seat lands first: next moves on under this plan.
	other := filepath.Join(t.TempDir(), "other")
	testgit.Run(t, repo, "worktree", "add", "-q", "-b", "other", other, "next")
	testgit.Run(t, other, "commit", "-q", "--allow-empty", "-m", "other")
	testgit.Run(t, repo, "update-ref", "refs/heads/next", rev(other, "HEAD"))

	err = l.Move(ctx)
	require.ErrorIs(t, err, ErrMoved)
	assert.Equal(t, rev(other, "HEAD"), rev(repo, "next"), "the other landing stands")

	_, err = PlanLand(ctx, wt, "next", repo)
	require.ErrorIs(t, err, ErrNotIn, "the new next is not merged in yet")

	testgit.Run(t, wt, "merge", "-q", "--no-edit", "next")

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
	testgit.Run(t, repo, "init", "-q", "-b", "main")
	testgit.Run(t, repo, "commit", "-q", "--allow-empty", "-m", "a")
	testgit.Run(t, repo, "branch", "next")

	wt := filepath.Join(t.TempDir(), "wt")
	testgit.Run(t, repo, "worktree", "add", "-q", "-b", "slice", wt, "next")
	testgit.Run(t, wt, "commit", "-q", "--allow-empty", "-m", "slice")

	rev := func(ref string) string {
		t.Helper()

		return testgit.Run(t, repo, "rev-parse", ref)
	}

	ctx := context.Background()
	main := rev("main")

	l, err := PlanLand(ctx, wt, "next", repo)
	require.NoError(t, err)

	testgit.Run(t, repo, "symbolic-ref", "refs/heads/next", "refs/heads/main")

	_, err = PlanLand(ctx, wt, "next", repo)
	require.ErrorContains(t, err, "next is a symbolic ref to refs/heads/main")
	assert.Equal(t, main, rev("main"))

	require.NoError(t, l.Move(ctx))
	assert.Equal(t, main, rev("main"), "main stays where it was")
	assert.Equal(t, rev("refs/heads/slice"), rev("next"))
}
