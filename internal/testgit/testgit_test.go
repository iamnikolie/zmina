package testgit

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunGivesTrimmedOutputAsAFixedAuthor(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	dir := t.TempDir()
	Run(t, dir, "init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a"), []byte("a"), 0o600))
	Run(t, dir, "add", ".")
	Run(t, dir, "commit", "-q", "-m", "first")

	assert.Equal(t, "t <t@t>", Run(t, dir, "log", "-1", "--format=%an <%ae>"))
	assert.Equal(t, "main", Run(t, dir, "rev-parse", "--abbrev-ref", "HEAD"))
}

func TestForAndInRunInTheirDir(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	one, two := t.TempDir(), t.TempDir()
	git := For(t)
	git(one, "init", "-q", "-b", "main")
	git(one, "commit", "-q", "--allow-empty", "-m", "one")

	in := In(t, two)
	in("init", "-q", "-b", "main")
	in("commit", "-q", "--allow-empty", "-m", "two")

	assert.Equal(t, "one", git(one, "log", "-1", "--format=%s"))
	assert.Equal(t, "two", in("log", "-1", "--format=%s"))
}

// recorder is a testing.TB that notes a failure instead of ending the test.
type recorder struct {
	testing.TB
	failed bool
}

func (r *recorder) Helper() {}

func (r *recorder) Errorf(string, ...any) { r.failed = true }

func (r *recorder) FailNow() { r.failed = true; panic(r) }

func TestRunFailsTheTestOnAGitError(t *testing.T) {
	r := &recorder{TB: t}

	func() {
		defer func() { _ = recover() }()

		Run(r, t.TempDir(), "rev-parse", "HEAD")
	}()

	assert.True(t, r.failed, "a git error fails the test")
}
