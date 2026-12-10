package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// taskBranch and taskRepo are what T-1's file records: the branch zmina made for it and the repository's own path.
func taskBranch(t *testing.T, c *checkCrew) string {
	t.Helper()

	branch, _ := readTaskFile(t, c.file, "T-1")["branch"].(string)
	require.NotEmpty(t, branch)

	return branch
}

func taskRepo(t *testing.T, c *checkCrew) string {
	t.Helper()

	repo, _ := readTaskFile(t, c.file, "T-1")["repo"].(string)
	require.NotEmpty(t, repo)

	return repo
}

// droppedWork is a crew with one dropped task whose worktree holds a commit beyond the base and uncommitted work, tracked and
// untracked and ignored: what a forced collection would throw away.
func droppedWork(t *testing.T) (c *checkCrew, wt, tip string) {
	t.Helper()

	c = newCheckCrew(t, "")
	require.NoError(t, os.WriteFile(filepath.Join(c.repo, ".gitignore"), []byte("*.log\n"), 0o600))
	testgit.Run(t, c.repo, "add", ".")
	testgit.Run(t, c.repo, "commit", "-q", "-m", "ignore logs")

	wt = c.task(t)
	tip = commit(t, wt, "b")

	require.NoError(t, os.WriteFile(filepath.Join(wt, "a"), []byte("a changed"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(wt, "wip.txt"), []byte("wip"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(wt, "noise.log"), []byte("noise"), 0o600))

	_, _, err := zm(t, c.file, "task", "drop", "1", "--force")
	require.NoError(t, err)

	return c, wt, tip
}

// task drop closes the task and leaves its worktree and branch alone: nothing is thrown away there, so nothing is kept.
func TestTaskDropDiscardsNoGitWork(t *testing.T) {
	c, wt, tip := droppedWork(t)

	assert.DirExists(t, wt)
	assert.Equal(t, tip, testgit.Run(t, c.repo, "rev-parse", taskBranch(t, c)))
	assert.Empty(t, testgit.Run(t, c.repo, "branch", "--list", "zmina-preserve/*"))
	assert.Equal(t, "a changed", mustReadString(t, filepath.Join(wt, "a")))
}

// task gc --force keeps what it removes: the commits on a zmina-preserve branch, the uncommitted changes (untracked files
// too, not ignored ones) under refs/zmina-preserve-dirty, says where and how to get them back, and only then removes the
// worktree and the branch. The stash stack stays as it was.
func TestTaskGCForceKeepsTheWorkBeforeRemovingIt(t *testing.T) {
	c, wt, tip := droppedWork(t)
	task := taskBranch(t, c)

	out, _, err := zm(t, c.file, "task", "gc", "--force", "--dry-run")
	require.NoError(t, err)
	assert.Contains(t, out, "T-1: would remove ")
	assert.Contains(t, out, "would be kept in git first (ignored files are not)")
	assert.DirExists(t, wt, "a dry run removes nothing")
	assert.Empty(t, testgit.Run(t, c.repo, "for-each-ref", "refs/zmina-preserve-dirty/"), "and keeps nothing")

	out, _, err = zm(t, c.file, "task", "gc", "--force")
	require.NoError(t, err)

	branch := "zmina-preserve/t-1-" + tip[:8]
	repo := "'" + taskRepo(t, c) + "'"
	assert.Contains(t, out, "T-1: removed ")
	assert.Contains(t, out, "T-1: kept 1 commit(s) beyond the base on branch "+branch+"; restore: git -C "+repo+" worktree add <a new directory> "+branch)
	assert.Contains(t, out, "T-1: kept its uncommitted changes, untracked files included (ignored files are not kept), as refs/zmina-preserve-dirty/t-1-")
	assert.Contains(t, out, "(a commit over "+tip[:8]+"); restore: git -C "+repo+" worktree add --detach <a new directory> refs/zmina-preserve-dirty/t-1-")

	assert.NoDirExists(t, wt)
	assert.Empty(t, testgit.Run(t, c.repo, "branch", "--list", task))
	assert.Equal(t, tip, testgit.Run(t, c.repo, "rev-parse", branch), "its commits did not")

	ref := strings.TrimSpace(testgit.Run(t, c.repo, "for-each-ref", "--format=%(refname)", "refs/zmina-preserve-dirty/"))
	require.True(t, strings.HasPrefix(ref, "refs/zmina-preserve-dirty/t-1-"), ref)
	assert.Equal(t, "a changed", testgit.Run(t, c.repo, "show", ref+":a"))
	assert.Equal(t, "wip", testgit.Run(t, c.repo, "show", ref+":wip.txt"))
	assert.NotContains(t, testgit.Run(t, c.repo, "ls-tree", "-r", "--name-only", ref), "noise.log")
	assert.Empty(t, testgit.Run(t, c.repo, "stash", "list"), "the shared stash stack")

	log, _, err := zm(t, c.file, "log", "--task", "1")
	require.NoError(t, err)
	assert.Contains(t, log, "work kept before removal: 1 commit(s) on branch "+branch)

	// What was kept comes back with the command it printed.
	restored := filepath.Join(t.TempDir(), "restored")
	testgit.Run(t, c.repo, "worktree", "add", "--detach", restored, ref)
	assert.Equal(t, "wip", mustReadString(t, filepath.Join(restored, "wip.txt")))
}

// A task whose work cannot be kept is not removed, and the command says how to remove it anyway: --no-preserve, which only
// goes with --force. A collection that is not forced never removes work, kept or not.
func TestTaskGCForceRefusesWhatItCannotKeepUnlessNoPreserve(t *testing.T) {
	c, wt, tip := droppedWork(t)

	// The name the work would be kept under is taken by something else.
	testgit.Run(t, c.repo, "branch", "zmina-preserve/t-1-"+tip[:8], "main")
	task := taskBranch(t, c)

	out, _, err := zm(t, c.file, "task", "gc", "--force")
	require.NoError(t, err)
	assert.Contains(t, out, "T-1: kept: its work could not be kept first (")
	assert.Contains(t, out, "so nothing was removed; --no-preserve removes it anyway")
	assert.DirExists(t, wt)
	assert.NotEmpty(t, testgit.Run(t, c.repo, "branch", "--list", task))

	_, _, err = zm(t, c.file, "task", "gc", "--no-preserve")
	require.ErrorContains(t, err, "--no-preserve goes with --force")

	out, _, err = zm(t, c.file, "task", "gc", "--force", "--no-preserve")
	require.NoError(t, err)
	assert.Contains(t, out, "T-1: removed ")
	assert.NotContains(t, out, "T-1: kept")
	assert.NoDirExists(t, wt)
	assert.Empty(t, testgit.Run(t, c.repo, "for-each-ref", "refs/zmina-preserve-dirty/"), "nothing was kept")
}

// Work that is merged and committed has nothing to keep: a forced collection is what it was, and says nothing of keeping.
func TestTaskGCForceOfCleanMergedWorkKeepsNothing(t *testing.T) {
	c := newCheckCrew(t, "")
	wt := c.task(t)

	_, _, err := zm(t, c.file, "task", "drop", "1")
	require.NoError(t, err)

	out, _, err := zm(t, c.file, "task", "gc", "--force")
	require.NoError(t, err)
	assert.Contains(t, out, "T-1: removed ")
	assert.NotContains(t, out, "T-1: kept")
	assert.NoDirExists(t, wt)
	assert.Empty(t, testgit.Run(t, c.repo, "for-each-ref", "refs/zmina-preserve-dirty/"))
	assert.Empty(t, testgit.Run(t, c.repo, "branch", "--list", "zmina-preserve/*"))
}

func mustReadString(t *testing.T, path string) string {
	t.Helper()

	return string(mustRead(t, path))
}

// A worktree with a nested git repository in it cannot be kept in a snapshot: it is not removed, and the line names the path and
// points at --no-preserve; and a user whose git config hides untracked files from git status still has them kept.
func TestTaskGCForceRefusesANestedRepositoryAndKeepsWhatStatusConfigHides(t *testing.T) {
	c := newCheckCrew(t, "")
	wt := c.task(t)

	nested := filepath.Join(wt, "vendor", "lib")
	require.NoError(t, os.MkdirAll(nested, 0o700))
	testgit.Run(t, nested, "init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(nested, "f.txt"), []byte("f"), 0o600))
	testgit.Run(t, nested, "add", ".")
	testgit.Run(t, nested, "commit", "-q", "-m", "f")

	_, _, err := zm(t, c.file, "task", "drop", "1", "--force")
	require.NoError(t, err)

	out, _, err := zm(t, c.file, "task", "gc", "--force")
	require.NoError(t, err)
	assert.Contains(t, out, "T-1: kept: its work could not be kept first (vendor/lib (a nested repository, or a submodule at a commit HEAD does not record)")
	assert.Contains(t, out, "so nothing was removed; --no-preserve removes it anyway")
	assert.DirExists(t, nested)

	// Without the nested repository, and with git status told to show no untracked file: they are kept all the same.
	require.NoError(t, os.RemoveAll(nested))
	testgit.Run(t, c.repo, "config", "status.showUntrackedFiles", "no")
	require.NoError(t, os.WriteFile(filepath.Join(wt, "only-untracked.txt"), []byte("work"), 0o600))

	out, _, err = zm(t, c.file, "task", "gc", "--force")
	require.NoError(t, err)
	assert.Contains(t, out, "T-1: kept its uncommitted changes")

	ref := strings.TrimSpace(testgit.Run(t, c.repo, "for-each-ref", "--format=%(refname)", "refs/zmina-preserve-dirty/"))
	require.NotEmpty(t, ref)
	assert.Equal(t, "work", testgit.Run(t, c.repo, "show", ref+":only-untracked.txt"))
	assert.NoDirExists(t, wt)
}

// What lives in the worktree's own index alone is kept and said: a file staged and gone from the disk is a ref of its own, with
// the command that brings it back.
func TestTaskGCForceKeepsAndSaysWhatTheIndexAloneHolds(t *testing.T) {
	c := newCheckCrew(t, "")
	wt := c.task(t)

	require.NoError(t, os.WriteFile(filepath.Join(wt, "gone.txt"), []byte("staged then deleted"), 0o600))
	testgit.Run(t, wt, "add", "gone.txt")
	require.NoError(t, os.Remove(filepath.Join(wt, "gone.txt")))

	_, _, err := zm(t, c.file, "task", "drop", "1", "--force")
	require.NoError(t, err)

	out, _, err := zm(t, c.file, "task", "gc", "--force")
	require.NoError(t, err)

	assert.NotContains(t, out, "T-1: kept its uncommitted changes", "the files hold nothing: only the index does")
	assert.Contains(t, out, "T-1: kept what its own index holds, which is neither the commit nor the files")
	assert.Contains(t, out, "as refs/zmina-preserve-dirty/t-1-index-")
	assert.Contains(t, out, "restore: git -C '"+taskRepo(t, c)+"' worktree add --detach <a new directory> refs/zmina-preserve-dirty/t-1-index-")
	assert.NoDirExists(t, wt)

	ref := strings.TrimSpace(testgit.Run(t, c.repo, "for-each-ref", "--format=%(refname)", "refs/zmina-preserve-dirty/"))
	require.True(t, strings.HasPrefix(ref, "refs/zmina-preserve-dirty/t-1-index-"), ref)
	assert.Equal(t, "staged then deleted", testgit.Run(t, c.repo, "show", ref+":gone.txt"))

	log, _, err := zm(t, c.file, "log", "--task", "1")
	require.NoError(t, err)
	assert.Contains(t, log, "work kept before removal: what its index holds as refs/zmina-preserve-dirty/t-1-index-")
}
