package workops

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsCheckSlot(t *testing.T) {
	assert.True(t, IsCheckSlot("/home/alex/.cache/remote-verify/run-1", ""))
	assert.True(t, IsCheckSlot("/Users/alex/.cache/remote-verify/run-12/", ""))
	assert.True(t, IsCheckSlot("/Users/alex/.cache/Remote-Verify/RUN-3", ""), "without case")
	assert.False(t, IsCheckSlot("/home/alex/.cache/remote-verify/run-1", "feature"), "a branch checked out there is work")
	assert.False(t, IsCheckSlot("/home/alex/.cache/remote-verify", ""), "the folder is no slot")
	assert.False(t, IsCheckSlot("/home/alex/.cache/remote-verify/run-1/sub", ""))
	assert.False(t, IsCheckSlot("/home/alex/.cache/remote-verify/run-x", ""))
	assert.False(t, IsCheckSlot("/home/alex/work/run-1", ""))
}

func TestReadGoneKeepsUncertainOwnership(t *testing.T) {
	parent := t.TempDir()
	git := testgit.In(t, parent)
	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "base")
	nested := filepath.Join(parent, "formerly-a-repo")
	require.NoError(t, os.Mkdir(nested, 0o700))

	// Git still succeeds in nested by discovering parent. Its list proves
	// nothing about the old repository, even for a piled runner slot.
	w := work.Work{ID: "W-1", Adopted: []work.Owned{
		{Repo: nested, Branch: "feature", How: work.OwnedHand},
		{Repo: nested, Worktree: filepath.Join(parent, "remote-verify", "run-1"), How: work.OwnedPile},
	}}
	gone, problems := ReadGone(t.Context(), []work.Work{w})
	assert.Empty(t, gone)
	require.Len(t, problems, 1)
	assert.Contains(t, problems[0], nested)

	w.Adopted = []work.Owned{{Repo: "relative", Branch: "keep"}, {Repo: parent, Worktree: "relative"}}
	gone, problems = ReadGone(t.Context(), []work.Work{w})
	assert.Empty(t, gone)
	assert.Len(t, problems, 2)
}

func TestReadGoneChecksTheLiveCheckout(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	require.NoError(t, os.Mkdir(repo, 0o700))
	git := testgit.In(t, repo)
	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "base")
	slot := filepath.Join(dir, "remote-verify", "run-3")
	git("worktree", "add", "-q", "-b", "feature", slot, "main")
	alias := filepath.Join(dir, "alias")
	require.NoError(t, os.Symlink(slot, alias))

	w := work.Work{ID: "W-1", Adopted: []work.Owned{
		{Repo: repo, Worktree: slot, How: work.OwnedPile},
		{Repo: repo, Worktree: alias, How: work.OwnedHand},
	}}
	gone, problems := ReadGone(t.Context(), []work.Work{w})
	assert.Empty(t, problems)
	assert.Empty(t, gone, "a former slot can now hold a branch")

	testgit.Run(t, slot, "checkout", "-q", "--detach")
	gone, problems = ReadGone(t.Context(), []work.Work{w})
	assert.Empty(t, problems)
	assert.Equal(t, []GoneOwned{{Work: w.ID, Owned: w.Adopted[0], Why: NoWorkSlot}}, gone)
}

func TestReadGoneSkipsABrokenBranchList(t *testing.T) {
	repo := t.TempDir()
	git := testgit.In(t, repo)
	git("-c", "init.defaultRefFormat=files", "init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "base")
	require.NoError(t, os.WriteFile(filepath.Join(repo, ".git", "refs", "heads", "feature"), []byte("broken\n"), 0o600))
	w := work.Work{ID: "W-1", Adopted: []work.Owned{{Repo: repo, Branch: "feature", How: work.OwnedHand}}}
	gone, problems := ReadGone(t.Context(), []work.Work{w})
	assert.Empty(t, gone)
	assert.Len(t, problems, 1)
}
