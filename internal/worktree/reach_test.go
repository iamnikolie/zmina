package worktree

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// reachRepo is a repository with one commit on main and a branch work from it with two commits of its own; it returns the
// repository, a reader of a commit's name, and the branch's head.
func reachRepo(t *testing.T) (repo string, rev func(string) string, head string) {
	t.Helper()

	repo = t.TempDir()
	testgit.Run(t, repo, "init", "-q", "-b", "main")
	testgit.Run(t, repo, "commit", "-q", "--allow-empty", "-m", "a")

	rev = func(ref string) string {
		t.Helper()

		return testgit.Run(t, repo, "rev-parse", ref)
	}

	testgit.Run(t, repo, "checkout", "-q", "-b", "work")
	commitFile(t, repo, "one", "1")
	commitFile(t, repo, "two", "2")
	testgit.Run(t, repo, "checkout", "-q", "main")

	return repo, rev, rev("work")
}

// commitFile writes name with body in dir's checkout and commits it.
func commitFile(t *testing.T, dir, name, body string) {
	t.Helper()

	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600))
	testgit.Run(t, dir, "add", name)
	testgit.Run(t, dir, "commit", "-q", "-m", name)
}

// A head merged into the line is in by merge; one rebased onto it (its commits applied again, the branch left where it was) by
// patch; a squash, or a landing of only some of its commits, is not seen.
func TestReachTellsAMergeFromARebaseAndSeesNoSquash(t *testing.T) {
	ctx := context.Background()

	t.Run("merge", func(t *testing.T) {
		repo, rev, head := reachRepo(t)
		testgit.Run(t, repo, "merge", "-q", "--no-ff", "-m", "merge", "work")

		how, at, err := Reach(ctx, repo, "main", head, rev("main~1"))
		require.NoError(t, err)
		assert.Equal(t, ReachMerge, how)
		assert.Equal(t, rev("main"), at)
	})

	t.Run("rebase", func(t *testing.T) {
		repo, rev, head := reachRepo(t)
		fork := rev("main")
		commitFile(t, repo, "other", "o")
		testgit.Run(t, repo, "cherry-pick", fork+"..work")

		how, at, err := Reach(ctx, repo, "main", head, fork)
		require.NoError(t, err)
		assert.Equal(t, ReachPatch, how)
		assert.Equal(t, rev("main"), at)

		how, _, err = Reach(ctx, repo, "main", head, "")
		require.NoError(t, err)
		assert.Equal(t, ReachPatch, how, "with no fork every commit main lacks is judged")
	})

	t.Run("squash", func(t *testing.T) {
		repo, rev, head := reachRepo(t)
		fork := rev("main")
		testgit.Run(t, repo, "merge", "-q", "--squash", "work")
		testgit.Run(t, repo, "commit", "-q", "-m", "squash")

		how, _, err := Reach(ctx, repo, "main", head, fork)
		require.NoError(t, err)
		assert.Empty(t, how)
	})

	t.Run("part of it", func(t *testing.T) {
		repo, rev, head := reachRepo(t)
		fork := rev("main")
		testgit.Run(t, repo, "cherry-pick", "work~1")

		how, _, err := Reach(ctx, repo, "main", head, fork)
		require.NoError(t, err)
		assert.Empty(t, how)
	})

	t.Run("nothing of its own", func(t *testing.T) {
		repo, rev, _ := reachRepo(t)
		fork := rev("main")
		commitFile(t, repo, "other", "o")

		how, _, err := Reach(ctx, repo, "main", fork, fork)
		require.NoError(t, err)
		assert.Equal(t, ReachMerge, how, "Reach judges the head it is given; the caller leaves a fork out")
	})

	t.Run("no line", func(t *testing.T) {
		repo, rev, head := reachRepo(t)

		_, _, err := Reach(ctx, repo, "nope", head, rev("main"))
		require.ErrorIs(t, err, ErrNoLine)
	})
}

// A branch stacked on another's, both taken into the line rebased: its own commits (fork..head) are there by patch, whatever
// became of the branch under it.
func TestReachFindsAStackedBranchRebasedIn(t *testing.T) {
	ctx := context.Background()
	repo, rev, parent := reachRepo(t)
	base := rev("main")

	testgit.Run(t, repo, "checkout", "-q", "-b", "child", "work")
	commitFile(t, repo, "three", "3")
	testgit.Run(t, repo, "checkout", "-q", "main")

	head := rev("child")

	commitFile(t, repo, "other", "o")
	testgit.Run(t, repo, "cherry-pick", base+"..child")
	testgit.Run(t, repo, "branch", "-D", "work")

	how, _, err := Reach(ctx, repo, "main", head, parent)
	require.NoError(t, err)
	assert.Equal(t, ReachPatch, how)

	in, err := Holds(ctx, repo, head, "main")
	require.NoError(t, err)
	assert.False(t, in, "no ancestry: only the patches say it")
}

// Commit names a commit in full and refuses what names none; Holds is ancestry.
func TestCommitAndHolds(t *testing.T) {
	ctx := context.Background()
	repo, rev, head := reachRepo(t)

	got, err := Commit(ctx, repo, head[:8])
	require.NoError(t, err)
	assert.Equal(t, head, got)

	_, err = Commit(ctx, repo, "nope")
	require.Error(t, err)

	_, err = Commit(ctx, repo, "--all")
	require.Error(t, err)

	in, err := Holds(ctx, repo, rev("main"), "work")
	require.NoError(t, err)
	assert.True(t, in)
}
