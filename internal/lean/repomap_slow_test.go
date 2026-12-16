//go:build slow

// The map's git path runs a real git (init, add, ls-files under a deadline): a loaded machine moves it, so it runs in
// make test and make test-slow, not in the fast gate (see AGENTS.md).

package lean

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/testgit"
)

// In a git work tree the map reads git's files: an ignored file is left out, an untracked one is in.
func TestMapReadsGitFiles(t *testing.T) {
	dir := t.TempDir()
	git := testgit.In(t, dir)
	git("init", "-q")
	writeTree(t, dir, map[string]string{
		".gitignore": "gen/\n",
		"pkg/a.go":   "package pkg\n\nfunc Tracked() {}\n",
		"pkg/b.go":   "package pkg\n\nfunc Untracked() {}\n",
		"gen/out.go": "package gen\n\nfunc Ignored() {}\n",
	})
	git("add", ".gitignore", "pkg/a.go")

	out, err := Map(dir, 2000)
	require.NoError(t, err)
	assert.Contains(t, out, "pkg/: Tracked, Untracked\n")
	assert.NotContains(t, out, "Ignored")
}
