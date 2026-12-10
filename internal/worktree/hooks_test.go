package worktree

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const hookPrefix = "zmina-kit:"

// An Antigravity kit role's hooks file is copied into the dir it starts in, a task's worktree here, as a regular file
// (agy does not read it through a link); its path goes into zmina's block of the repo's info/exclude first, so git
// status stays clean. The same content again writes nothing, a new one replaces it, none removes it.
func TestPlaceHooksInAWorktree(t *testing.T) {
	repo := t.TempDir()
	testgit.Run(t, repo, "init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "README"), []byte("x"), 0o600))
	testgit.Run(t, repo, "add", ".")
	testgit.Run(t, repo, "commit", "-q", "-m", "a")

	wt := filepath.Join(t.TempDir(), "repo-T-1")
	_, err := Add(repo, wt, "zmina/t-1", "")
	require.NoError(t, err)

	path := filepath.Join(wt, AgentHooks)
	first := []byte(`{"zmina-kit:pat": {"Stop": []}}`)

	h, err := PlaceHooks(wt, "zmina-kit:pat", hookPrefix, first)
	require.NoError(t, err)
	assert.True(t, h.Written)
	assert.False(t, h.Removed)
	require.NotEmpty(t, h.Exclude)

	st, err := os.Lstat(path)
	require.NoError(t, err)
	assert.True(t, st.Mode().IsRegular(), "a copy, not a link")

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, first, raw)

	exclude, err := os.ReadFile(h.Exclude)
	require.NoError(t, err)
	assert.Contains(t, string(exclude), "\n/"+AgentHooks+"\n")
	assert.Empty(t, status(t, wt), "the hooks file is excluded")
	assert.Empty(t, status(t, repo))

	h, err = PlaceHooks(wt, "zmina-kit:pat", hookPrefix, first)
	require.NoError(t, err)
	assert.Equal(t, Hooked{}, h, "the same file again: nothing written")

	second := []byte(`{"zmina-kit:pat": {"PreToolUse": []}}`)
	h, err = PlaceHooks(wt, "zmina-kit:pat", hookPrefix, second)
	require.NoError(t, err)
	assert.True(t, h.Written)

	raw, err = os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, second, raw)

	again, err := os.ReadFile(h.Exclude)
	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(string(again), "/"+AgentHooks+"\n"), "the line is added once")

	entries, err := os.ReadDir(filepath.Dir(path))
	require.NoError(t, err)
	assert.Len(t, entries, 1, "no temp file left")

	h, err = PlaceHooks(wt, "zmina-kit:pat", hookPrefix, nil)
	require.NoError(t, err)
	assert.Equal(t, Hooked{Removed: true}, h)
	assert.NoFileExists(t, path)

	h, err = PlaceHooks(wt, "zmina-kit:pat", hookPrefix, nil)
	require.NoError(t, err)
	assert.Equal(t, Hooked{}, h, "nothing there, nothing to do")
}

// A hooks file that is not the role's own, the dir's or another role's, is never touched: a role with hooks is refused
// by its name, as agy reads one hooks file per dir, and a role with none leaves it as it is.
func TestPlaceHooksLeavesAFileNotItsOwn(t *testing.T) {
	for name, c := range map[string]struct{ text, want string }{
		"the dir's":    {`{"house": {"Stop": []}}`, "is the dir's own hooks file"},
		"two hooks":    {`{"zmina-kit:pat": {}, "house": {}}`, "is the dir's own hooks file"},
		"not json":     {`{`, "is the dir's own hooks file"},
		"another role": {`{"zmina-kit:sam": {"Stop": []}}`, "holds the kit hooks of sam, another role in this dir"},
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, AgentHooks)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(c.text), 0o600))

		_, err := PlaceHooks(dir, "zmina-kit:pat", hookPrefix, []byte(`{"zmina-kit:pat": {}}`))
		require.ErrorContains(t, err, path+" ", name)
		assert.ErrorContains(t, err, c.want, name)

		h, err := PlaceHooks(dir, "zmina-kit:pat", hookPrefix, nil)
		require.NoError(t, err, name)
		assert.Equal(t, Hooked{}, h, name)

		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, c.text, string(raw), name)
	}
}

// Outside git the file is placed with no exclude line; a .agents that is a link or no folder is refused with hooks and
// left alone without.
func TestPlaceHooksOutsideGitAndBesideALink(t *testing.T) {
	plain := t.TempDir()
	h, err := PlaceHooks(plain, "zmina-kit:pat", hookPrefix, []byte(`{"zmina-kit:pat": {}}`))
	require.NoError(t, err)
	assert.Equal(t, Hooked{Written: true}, h)
	assert.FileExists(t, filepath.Join(plain, AgentHooks))

	linked := t.TempDir()
	external := t.TempDir()
	require.NoError(t, os.Symlink(external, filepath.Join(linked, ".agents")))

	_, err = PlaceHooks(linked, "zmina-kit:pat", hookPrefix, []byte(`{"zmina-kit:pat": {}}`))
	require.ErrorContains(t, err, filepath.Join(linked, ".agents")+" is a link to "+external)

	h, err = PlaceHooks(linked, "zmina-kit:pat", hookPrefix, nil)
	require.NoError(t, err)
	assert.Equal(t, Hooked{}, h)

	entries, err := os.ReadDir(external)
	require.NoError(t, err)
	assert.Empty(t, entries, "nothing written through the link")

	file := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(file, ".agents"), []byte("x"), 0o600))
	_, err = PlaceHooks(file, "zmina-kit:pat", hookPrefix, []byte(`{"zmina-kit:pat": {}}`))
	require.ErrorContains(t, err, "is not a folder")
}
