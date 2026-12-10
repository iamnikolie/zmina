package worktree

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A review copy reads as the work does, takes a planted commit in its own objects only, and leaves the work's repository as it
// was: no ref, no object, no remote to push to.
func TestReviewCopyKeepsThePlantOutOfTheWork(t *testing.T) {
	repo := t.TempDir()
	testgit.Run(t, repo, "init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a.go"), []byte("package a\n"), 0o600))
	testgit.Run(t, repo, "add", ".")
	testgit.Run(t, repo, "commit", "-q", "-m", "a")

	wt := filepath.Join(t.TempDir(), "api-T-1")
	testgit.Run(t, repo, "worktree", "add", "-q", "-b", "zmina/t-1", wt)
	require.NoError(t, os.WriteFile(filepath.Join(wt, "a.go"), []byte("package a\n\nfunc f(n int) bool { return n < 3 }\n"), 0o640))
	testgit.Run(t, wt, "add", ".")
	testgit.Run(t, wt, "commit", "-q", "-m", "the work")

	head := testgit.Run(t, wt, "rev-parse", "HEAD")
	refs := testgit.Run(t, repo, "for-each-ref")
	diff := testgit.Run(t, wt, "diff", "main...HEAD")

	dst := filepath.Join(t.TempDir(), "worktrees", "api-T-2")
	require.NoError(t, MakeCopy(wt, dst, head, "main", "zmina/t-1"))
	require.NoError(t, IsCopy(dst))
	assert.Equal(t, "zmina/t-1", testgit.Run(t, dst, "branch", "--show-current"), "on the work's branch, not detached")

	assert.Equal(t, head, testgit.Run(t, dst, "rev-parse", "HEAD"))
	assert.Equal(t, diff, testgit.Run(t, dst, "diff", "main...HEAD"), "the copy reads as the work")
	assert.Empty(t, testgit.Run(t, dst, "remote"), "nowhere to push")

	got, err := Diff(wt, "main", head)
	require.NoError(t, err)
	assert.Contains(t, got, "+func f(n int) bool { return n < 3 }")

	was := testgit.Run(t, dst, "log", "-1", "--format=%s|%an|%ae|%aI|%cn|%ce|%cI")

	// The copy's checkout has the modes git gave it, not the work's on disk: the amend keeps the copy's.
	before, err := os.Stat(filepath.Join(dst, "a.go"))
	require.NoError(t, err)

	planted, err := AmendCopy(dst, "a.go", "package a\n\nfunc f(n int) bool { return n <= 3 }\n")
	require.NoError(t, err)
	assert.NotEqual(t, head, planted)
	assert.Equal(t, planted, testgit.Run(t, dst, "rev-parse", "HEAD"))
	assert.Equal(t, was, testgit.Run(t, dst, "log", "-1", "--format=%s|%an|%ae|%aI|%cn|%ce|%cI"), "the log reads as the work's")
	assert.Equal(t, testgit.Run(t, wt, "rev-parse", "HEAD~1"), testgit.Run(t, dst, "rev-parse", "HEAD~1"), "amended, not one more commit")
	assert.Contains(t, testgit.Run(t, dst, "diff", "main...HEAD"), "+func f(n int) bool { return n <= 3 }")
	assert.Equal(t, planted, testgit.Run(t, dst, "rev-parse", "zmina/t-1"), "the branch moved with the amend")

	info, err := os.Stat(filepath.Join(dst, "a.go"))
	require.NoError(t, err)
	assert.Equal(t, before.Mode().Perm(), info.Mode().Perm(), "the file keeps its mode")

	assert.Equal(t, refs, testgit.Run(t, repo, "for-each-ref"), "no ref of the work's repository moved")
	assert.Equal(t, head, testgit.Run(t, wt, "rev-parse", "HEAD"))
	assert.Error(t, exec.Command("git", "-C", repo, "cat-file", "-e", planted).Run(), "the planted commit is not in the work's objects")

	assert.ErrorContains(t, MakeCopy(wt, dst, head, "main", ""), "already exists")
	assert.ErrorContains(t, RemoveCopy(wt), "no review copy", "a worktree is never removed as a copy")
	assert.ErrorContains(t, RemoveCopy(repo), "no review copy")
	assert.DirExists(t, wt)

	require.NoError(t, RemoveCopy(dst))
	assert.NoDirExists(t, dst)
	require.NoError(t, RemoveCopy(dst), "gone is no error")
}

func TestMakeCopyRefusesWhatIsNoCommit(t *testing.T) {
	repo := t.TempDir()
	testgit.Run(t, repo, "init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a"), []byte("a"), 0o600))
	testgit.Run(t, repo, "add", ".")
	testgit.Run(t, repo, "commit", "-q", "-m", "a")

	dst := filepath.Join(t.TempDir(), "c")
	assert.ErrorContains(t, MakeCopy(repo, dst, "nope", "main", ""), "nope is no commit")
	assert.ErrorContains(t, MakeCopy(repo, dst, "HEAD", "nope", ""), "nope is no commit")
	assert.NoDirExists(t, dst)
}
