package antigravity

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/bridge"
	"github.com/iamnikolie/zmina/internal/registry"
)

func TestDrainInboxWaitsForAnIdleSession(t *testing.T) {
	r, wire, out := idleSession(t)
	r.rec.Inbox = InboxDir(t.TempDir(), "zm-dev")
	require.NoError(t, bridge.OpenInbox(r.rec.Inbox))

	id, err := Inbox{}.Post("", &registry.Session{Inbox: r.rec.Inbox}, "[zmina] T-5 result ready")
	require.NoError(t, err)

	// Not while a turn runs, nor while a permission request is open.
	r.rec.Status = "busy"
	r.drainInbox()
	r.rec.Status = "idle"
	r.request = &message{}
	r.drainInbox()
	assert.Empty(t, wire.String())
	r.request = nil

	r.drainInbox()
	assert.Contains(t, wire.String(), `"text":"[zmina] T-5 result ready"`)
	assert.Contains(t, out.String(), "› [zmina] T-5 result ready")
	assert.Equal(t, "busy", r.rec.Status)

	ok, err := Inbox{}.Delivered(r.rec.Inbox, "", id)
	require.NoError(t, err)
	assert.True(t, ok)
}

func TestDrainInboxSurvivesAFailedTake(t *testing.T) {
	r, _, out := idleSession(t)
	r.rec.Inbox = InboxDir(t.TempDir(), "zm-dev")
	require.NoError(t, bridge.OpenInbox(r.rec.Inbox))

	_, err := Inbox{}.Post("", &registry.Session{Inbox: r.rec.Inbox}, "a line")
	require.NoError(t, err)
	require.NoError(t, os.Chmod(filepath.Join(r.rec.Inbox, "taken"), 0o500))
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(r.rec.Inbox, "taken"), 0o700) })

	r.drainInbox()
	assert.Contains(t, out.String(), "zmina inbox:")

	files, _ := filepath.Glob(filepath.Join(r.rec.Inbox, "*.take-failed"))
	assert.Len(t, files, 1, "a line whose mark failed is set aside, never started again")
}
