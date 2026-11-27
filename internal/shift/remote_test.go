package shift

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/registry"
)

// zmina seat remote on opens a running session with no restart: /remote-control is typed once it is idle. A session
// open already is left alone; one going off stays open until its next start; a down role waits for its start; a Codex
// role is refused.
func TestRemoteLiveOpensARunningSessionWithoutARestart(t *testing.T) {
	f := fixtureWith(t, `namespace: /ns
claude: claude
boot_grace: 30s
roles:
  dispatcher:
  phone:
  desk:
  cx:
    runtime: codex
`)

	said, err := f.s.RemoteLive("desk", true)
	require.NoError(t, err)
	assert.Contains(t, said, "desk is down: its next start carries it")
	assert.Empty(t, f.s.State.Role("desk").Inbox)

	_, err = f.s.RemoteLive("cx", true)
	assert.ErrorContains(t, err, "Claude-only")

	require.NoError(t, f.s.Up("phone"))
	f.status("phone", "idle", *f.now)

	said, err = f.s.RemoteLive("phone", true)
	require.NoError(t, err)
	assert.Contains(t, said, "/remote-control zm-phone queued")

	*f.now = f.now.Add(time.Minute)
	f.s.Tick()
	assert.Equal(t, []string{"/remote-control zm-phone"}, f.tm.typed["phone"])
	assert.Equal(t, 1, phoneStarts(f.tm.starts), "no restart")

	f.rg.byPID[f.tm.up["phone"]] = &registry.Session{Status: "idle", StatusUpdatedAt: f.now.UnixMilli(), SessionID: "sid-phone",
		BridgeSessionID: "session_1"}

	said, err = f.s.RemoteLive("phone", true)
	require.NoError(t, err)
	assert.Contains(t, said, "open to Remote Control already")

	said, err = f.s.RemoteLive("phone", false)
	require.NoError(t, err)
	assert.Contains(t, said, "stays open to Remote Control: a running session's bridge is not closed from outside")
	assert.Empty(t, f.s.State.Role("phone").Inbox, "nothing typed to close it")
	assert.Equal(t, 1, phoneStarts(f.tm.starts), "no restart")
}

func phoneStarts(starts []string) int {
	n := 0

	for _, s := range starts {
		if s == "phone" {
			n++
		}
	}

	return n
}
