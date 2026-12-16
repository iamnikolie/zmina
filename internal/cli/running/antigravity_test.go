package running

import (
	"io"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/antigravity"
	"github.com/iamnikolie/zmina/internal/cli"
)

func TestAgyCommandIsHiddenWithItsFlags(t *testing.T) {
	root := newRoot(over(&cli.App{Out: io.Discard, Err: io.Discard}))
	c, _, err := root.Find([]string{"_agy"})
	require.NoError(t, err)
	require.Equal(t, "_agy", c.Name())
	assert.True(t, c.Hidden)

	for _, f := range []string{"bin", "session", "role", "state-dir", "resume", "boot-file", "kit-config", "model", "mode", "sandbox", "approval"} {
		assert.NotNil(t, c.Flags().Lookup(f), f)
	}

	assert.Equal(t, "agy", c.Flags().Lookup("bin").DefValue)
}

// An Antigravity bridge takes its boot from a file, once; a kit config that does not read, or an access setting agy
// has no flag for, stops it before agy starts.
func TestAgyBridgeTakesItsBootAndRefusesBadSettings(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "antigravity")
	path := antigravity.BootFile(state, "zm-rev")
	require.NoError(t, antigravity.WriteBoot(path, "boot naming [zmina:abcdefghijkl]"))

	run := func(more ...string) error {
		_, _, err := zm(t, testCrew(t, ""), append([]string{"_agy", "--bin", filepath.Join(dir, "no-agy"), "--session", "zm-rev",
			"--state-dir", state}, more...)...)
		return err
	}

	require.ErrorContains(t, run("--boot-file", path), "agy acp", "no agy to run")
	assert.NoFileExists(t, path, "read once: removed")
	require.ErrorContains(t, run("--boot-file", path), "boot file")

	require.ErrorContains(t, run("--kit-config", filepath.Join(dir, "missing.json")), "antigravity kit config")
	require.ErrorContains(t, run("--sandbox", "read-only"), "no read-only mode")
	require.ErrorContains(t, run("--approval", "on-request", "--", "--dangerously-skip-permissions"), "approval_policy: never")
}
