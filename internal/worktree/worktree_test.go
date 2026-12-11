package worktree

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWorktreeLifecycle(t *testing.T) {
	repo := t.TempDir()
	testgit.Run(t, repo, "init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a"), 0o600))
	testgit.Run(t, repo, "add", ".")
	testgit.Run(t, repo, "commit", "-q", "-m", "a")

	path := filepath.Join(t.TempDir(), "wt", "repo-T-1")

	tree, err := Add(filepath.Join(repo), path, "zmina/t-1", "")
	require.NoError(t, err)
	assert.Equal(t, "main", tree.Base)

	merged, err := tree.Merged()
	require.NoError(t, err)
	assert.True(t, merged, "a fresh branch has nothing of its own")

	require.NoError(t, os.WriteFile(filepath.Join(path, "b.txt"), []byte("b"), 0o600))

	dirty, err := tree.Dirty()
	require.NoError(t, err)
	assert.Contains(t, dirty, "b.txt")

	testgit.Run(t, path, "add", ".")
	testgit.Run(t, path, "commit", "-q", "-m", "b")

	merged, err = tree.Merged()
	require.NoError(t, err)
	assert.False(t, merged)
	assert.Error(t, tree.Remove(false), "an unmerged branch is not deleted without force (the clean worktree goes)")

	testgit.Run(t, repo, "merge", "-q", "--ff-only", "zmina/t-1")

	merged, err = tree.Merged()
	require.NoError(t, err)
	assert.True(t, merged)

	require.NoError(t, tree.Remove(false))
	_, err = os.Stat(path)
	assert.True(t, os.IsNotExist(err))

	_, err = Add(repo, path, "zmina/t-1", "")
	assert.NoError(t, err, "the branch name is free again")
}

func TestNotARepo(t *testing.T) {
	_, err := TopLevel(t.TempDir())
	assert.Error(t, err)
}

// A tree's reading calls end with its context: a cancelled one runs no git and says it was stopped, not that a
// branch is unmerged or a worktree clean; Remove does not take it.
func TestTreeCtxEndsTheReadingCalls(t *testing.T) {
	repo := t.TempDir()
	testgit.Run(t, repo, "init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a"), 0o600))
	testgit.Run(t, repo, "add", ".")
	testgit.Run(t, repo, "commit", "-q", "-m", "a")

	path := filepath.Join(t.TempDir(), "wt", "repo-T-1")

	tree, err := Add(repo, path, "zmina/t-1", "")
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	tree.Ctx = ctx

	merged, err := tree.Merged()
	require.NoError(t, err)
	assert.True(t, merged)

	cancel()

	_, err = tree.Merged()
	require.ErrorIs(t, err, context.Canceled)

	_, err = tree.Dirty()
	require.ErrorIs(t, err, context.Canceled)
	assert.ErrorContains(t, err, "stopped")

	require.NoError(t, tree.Remove(false), "a removal is never cut by the sweep's deadline")
	_, err = os.Stat(path)
	assert.True(t, os.IsNotExist(err))
}

func TestHeadAndAhead(t *testing.T) {
	repo := t.TempDir()
	testgit.Run(t, repo, "init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a"), 0o600))
	testgit.Run(t, repo, "add", ".")
	testgit.Run(t, repo, "commit", "-q", "-m", "a")

	tree, err := Add(repo, filepath.Join(t.TempDir(), "wt", "repo-T-1"), "zmina/t-1", "")
	require.NoError(t, err)

	start, err := tree.Head()
	require.NoError(t, err)
	assert.Len(t, start, 40)

	n, err := tree.Ahead()
	require.NoError(t, err)
	assert.Zero(t, n, "a fresh branch has nothing beyond its base")

	require.NoError(t, os.WriteFile(filepath.Join(tree.Path, "b.txt"), []byte("b"), 0o600))
	testgit.Run(t, tree.Path, "add", ".")
	testgit.Run(t, tree.Path, "commit", "-q", "-m", "b")

	head, err := tree.Head()
	require.NoError(t, err)
	assert.NotEqual(t, start, head)

	n, err = tree.Ahead()
	require.NoError(t, err)
	assert.Equal(t, 1, n)

	// The work reached its base: nothing is beyond it any more.
	testgit.Run(t, repo, "merge", "-q", "--ff-only", "zmina/t-1")

	n, err = tree.Ahead()
	require.NoError(t, err)
	assert.Zero(t, n)

	tree.Base = "no-such-branch"
	_, err = tree.Ahead()
	assert.Error(t, err)

	tree.Path = filepath.Join(t.TempDir(), "gone")
	_, err = tree.Head()
	assert.Error(t, err)
}

// A branch that was merged into its base is told from one nothing was committed on by the commit it was made at.
func TestCreatedAndSince(t *testing.T) {
	repo := t.TempDir()
	testgit.Run(t, repo, "init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a"), 0o600))
	testgit.Run(t, repo, "add", ".")
	testgit.Run(t, repo, "commit", "-q", "-m", "a")

	tree, err := Add(repo, filepath.Join(t.TempDir(), "wt", "repo-T-1"), "zmina/t-1", "")
	require.NoError(t, err)

	made, err := tree.Head()
	require.NoError(t, err)

	created, err := tree.Created()
	require.NoError(t, err)
	assert.Equal(t, made, created, "the commit the worktree was made at")

	n, err := tree.Since(created)
	require.NoError(t, err)
	assert.Zero(t, n)

	require.NoError(t, os.WriteFile(filepath.Join(tree.Path, "b.txt"), []byte("b"), 0o600))
	testgit.Run(t, tree.Path, "add", ".")
	testgit.Run(t, tree.Path, "commit", "-q", "-m", "b")
	testgit.Run(t, repo, "merge", "-q", "--ff-only", "zmina/t-1")

	ahead, err := tree.Ahead()
	require.NoError(t, err)
	assert.Zero(t, ahead, "its base has the work")

	created, err = tree.Created()
	require.NoError(t, err)
	assert.Equal(t, made, created, "later commits do not move where it was made")

	n, err = tree.Since(created)
	require.NoError(t, err)
	assert.Equal(t, 1, n, "but the branch has a commit of its own since")

	_, err = tree.Since("0123456789012345678901234567890123456789")
	assert.Error(t, err, "a commit the repository does not have")

	// A branch with no reflog entry that made it says it does not know.
	testgit.Run(t, repo, "reflog", "expire", "--expire=now", "--all")

	created, err = tree.Created()
	require.NoError(t, err)
	assert.Empty(t, created)
}

// stackedRepo is a repository with main, a base branch (zmina/t-1) with a commit of its own, and a task branch (zmina/t-2) in
// a worktree on top of it with a commit of its own: a task started on another task's branch. It returns the repository and
// the task's tree.
func stackedRepo(t *testing.T) (repo string, tree *Tree) {
	t.Helper()

	repo = t.TempDir()
	git := testgit.In(t, repo)

	git("init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a"), 0o600))
	git("add", ".")
	git("commit", "-q", "-m", "a")

	git("checkout", "-q", "-b", "zmina/t-1")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "one.txt"), []byte("1"), 0o600))
	git("add", ".")
	git("commit", "-q", "-m", "one")
	git("checkout", "-q", "main")

	path := filepath.Join(t.TempDir(), "wt", "repo-T-2")

	tree, err := Add(repo, path, "zmina/t-2", "zmina/t-1")
	require.NoError(t, err)
	require.Equal(t, "zmina/t-1", tree.Base)

	require.NoError(t, os.WriteFile(filepath.Join(path, "two.txt"), []byte("2"), 0o600))
	testgit.Run(t, path, "add", ".")
	testgit.Run(t, path, "commit", "-q", "-m", "two")

	return repo, tree
}

// A task started on another task's branch loses its base when that one is merged and its branch removed: git then fails
// (exit 128) on every look, which the daily sweep kept as a failure each day. The branch is judged by the main line instead:
// merged when it is in main, and when it is not, the work is kept and the error says why.
func TestMergedOfABranchWhoseBaseIsGone(t *testing.T) {
	repo, tree := stackedRepo(t)
	git := testgit.In(t, repo)

	merged, err := tree.Merged()
	require.NoError(t, err)
	assert.False(t, merged, "two commits its base has not all of: the base is there")

	// The base is merged and its branch removed; the stacked branch is not in main.
	git("merge", "-q", "--ff-only", "zmina/t-1")
	git("branch", "-D", "zmina/t-1")

	merged, err = tree.Merged()

	var gone *BaseGoneError

	require.ErrorAs(t, err, &gone, "git said 128 here before")
	assert.False(t, merged)
	assert.Equal(t, &BaseGoneError{Branch: "zmina/t-2", Base: "zmina/t-1", Lines: []string{"main"}}, gone)
	assert.Equal(t, "branch zmina/t-2 is not merged: its base zmina/t-1 is gone, and the branch is not in main", gone.Error())

	// Nothing was removed, and the work is where it was.
	assert.DirExists(t, tree.Path)
	assert.Contains(t, git("branch", "--list", "zmina/t-2"), "zmina/t-2")

	// The stacked branch reaches main: it is merged by the line it is in.
	git("merge", "-q", "--ff-only", "zmina/t-2")

	merged, err = tree.Merged()
	require.NoError(t, err)
	assert.True(t, merged)

	require.NoError(t, tree.Remove(false), "git branch -d agrees: it is in the checkout's HEAD")
	assert.NoDirExists(t, tree.Path)
	assert.Empty(t, git("branch", "--list", "zmina/t-2"))
}

// The line a branch is judged by is whichever of main and master the repository has (origin/HEAD's too), a commit that is no
// longer there is a base that is gone, and a repository with none of them judges nothing merged.
func TestMergedOfAGoneBaseUsesTheRepositorysLine(t *testing.T) {
	repo, tree := stackedRepo(t)
	git := testgit.In(t, repo)

	git("merge", "-q", "--ff-only", "zmina/t-1")
	git("branch", "-D", "zmina/t-1")
	git("merge", "-q", "--ff-only", "zmina/t-2")

	// Only master here: the line is master.
	git("branch", "-m", "main", "master")

	merged, err := tree.Merged()
	require.NoError(t, err)
	assert.True(t, merged)

	// A line of another name: nothing to judge by, and the error says so.
	git("branch", "-m", "master", "develop")

	merged, err = tree.Merged()

	var gone *BaseGoneError

	require.ErrorAs(t, err, &gone)
	assert.False(t, merged)
	assert.Empty(t, gone.Lines)
	assert.Contains(t, gone.Error(), "no main or master to judge it by")

	// origin/HEAD names it.
	git("update-ref", "refs/remotes/origin/develop", "develop")
	git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/develop")

	merged, err = tree.Merged()
	require.NoError(t, err)
	assert.True(t, merged)

	// A base that was a commit and is not in the repository, and one that is empty, are gone as a branch is.
	tree.Base = "0123456789abcdef0123456789abcdef01234567"
	merged, err = tree.Merged()
	require.NoError(t, err)
	assert.True(t, merged)

	tree.Base = ""
	merged, err = tree.Merged()
	require.NoError(t, err)
	assert.True(t, merged)
}

// A base that is there judges as ever, whatever the main line holds: the branch is merged when it is in its base.
func TestMergedOfALiveBaseIsAsItWas(t *testing.T) {
	repo, tree := stackedRepo(t)
	git := testgit.In(t, repo)

	git("merge", "-q", "--ff-only", "zmina/t-1")
	git("merge", "-q", "--ff-only", "zmina/t-2")

	merged, err := tree.Merged()
	require.NoError(t, err)
	assert.False(t, merged, "in main, but its base, which is there, does not have it")

	git("branch", "-f", "zmina/t-1", "zmina/t-2")

	merged, err = tree.Merged()
	require.NoError(t, err)
	assert.True(t, merged)
}

// MergedHead of a task whose base is gone judges its heads by the main line, as Merged does, instead of failing on the
// missing base (git exit 128 every time, and the shipped commit was never found); none to judge by is a *BaseGoneError.
func TestMergedHeadOfABranchWhoseBaseIsGone(t *testing.T) {
	repo, tree := stackedRepo(t)
	git := testgit.In(t, repo)
	ctx := context.Background()

	head := strings.TrimSpace(git("rev-parse", "zmina/t-2"))

	git("merge", "-q", "--ff-only", "zmina/t-1")
	git("branch", "-D", "zmina/t-1")

	got, merged, err := MergedHead(ctx, repo, "zmina/t-2", "zmina/t-1", "")
	require.NoError(t, err, "the base is gone: judged by main, no git failure")
	assert.False(t, merged)
	assert.Equal(t, head, got)

	git("merge", "-q", "--ff-only", "zmina/t-2")
	git("worktree", "remove", "--force", tree.Path)
	git("branch", "-D", "zmina/t-2")

	got, merged, err = MergedHead(ctx, repo, "zmina/t-2", "zmina/t-1", "", head)
	require.NoError(t, err)
	assert.True(t, merged, "the known head is in main")
	assert.Equal(t, head, got)

	git("branch", "-m", "main", "develop")

	_, merged, err = MergedHead(ctx, repo, "zmina/t-2", "zmina/t-1", "", head)

	var gone *BaseGoneError

	require.ErrorAs(t, err, &gone)
	assert.False(t, merged)
	assert.Empty(t, gone.Lines)
}
