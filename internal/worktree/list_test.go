package worktree

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Branches lists every local branch with its head; Worktrees the main checkout first, then the others with their branch, a
// detached one with none; Ahead counts the commits a head has that a line does not.
func TestBranchesWorktreesAndAhead(t *testing.T) {
	ctx := context.Background()
	repo, rev, head := reachRepo(t)

	other := filepath.Join(t.TempDir(), "other")
	testgit.Run(t, repo, "worktree", "add", "-q", "-b", "side", other, "main")
	detached := filepath.Join(t.TempDir(), "detached")
	testgit.Run(t, repo, "worktree", "add", "-q", "--detach", detached, "main")

	branches, err := Branches(ctx, repo)
	require.NoError(t, err)
	assert.Equal(t, []BranchAt{{Name: "main", Head: rev("main")}, {Name: "side", Head: rev("main")}, {Name: "work", Head: head}},
		branches)

	trees, err := Worktrees(ctx, repo)
	require.NoError(t, err)
	require.Len(t, trees, 3)
	assert.True(t, trees[0].Main)
	assert.True(t, SamePath(repo, trees[0].Path))
	assert.Equal(t, "main", trees[0].Branch)
	assert.False(t, trees[1].Main)
	assert.True(t, SamePath(other, trees[1].Path))
	assert.Equal(t, "side", trees[1].Branch)
	assert.True(t, SamePath(detached, trees[2].Path))
	assert.Empty(t, trees[2].Branch)
	assert.Equal(t, rev("main"), trees[2].Head)

	n, err := Ahead(ctx, repo, "main", head)
	require.NoError(t, err)
	assert.Equal(t, 2, n)
}
