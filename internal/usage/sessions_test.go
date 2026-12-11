package usage

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
)

// A temporary role removed past its expires is still the crew's by its tombstone, unless a role of the crew runs under its session now.
func TestCrewSessionsCountRemovedTemporaryRoles(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	path := filepath.Join(t.TempDir(), "crew.yaml")
	require.NoError(t, os.WriteFile(path, []byte("namespace: /ns\nroles:\n  dispatcher: {}\n  dev: {}\n"), 0o600))
	require.NoError(t, crew.AddGone(path, crew.Gone{Role: "watcher", Session: "zm-watcher", Removed: time.Now()}))
	require.NoError(t, crew.AddGone(path, crew.Gone{Role: "old-dev", Session: "zm-dev", Removed: time.Now()}))

	c, err := crew.Load(path)
	require.NoError(t, err)

	names := CrewSessions(c)
	assert.Equal(t, [2]string{"watcher", "watcher"}, names["zm-watcher"])
	assert.Equal(t, [2]string{"dev", "dev"}, names["zm-dev"], "the live role wins")
}
