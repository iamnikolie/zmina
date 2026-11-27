package shift

import (
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestRemoteOnWaitsForAnIdleEmptyInput(t *testing.T) {
	for _, state := range []string{"busy", "waiting", "draft", "attached draft", "unreadable", "open", "idle"} {
		t.Run(state, func(t *testing.T) {
			f := typedFixture(t, crewYAML, "designer")
			switch state {
			case "busy", "waiting":
				f.status("designer", state, *f.now)
			case "draft", "attached draft":
				f.tm.drafts["designer"] = "owner's unfinished thought"
				f.tm.attached["designer"] = state == "attached draft"
			case "unreadable":
				f.tm.drafts["designer"] = "-"
			case "open":
				f.rg.byPID[f.tm.up["designer"]].BridgeSessionID = "session_alpha"
			}
			before := f.tm.drafts["designer"]
			_, err := f.s.RemoteLive("designer", true)
			require.NoError(t, err)
			f.s.DeliverTo("designer")
			if state == "idle" {
				assert.Equal(t, []string{"/remote-control zm-designer"}, f.tm.typed["designer"])
			} else {
				assert.Empty(t, f.tm.typed["designer"])
			}
			assert.Empty(t, f.tm.keys["designer"])
			assert.Equal(t, before, f.tm.drafts["designer"])
		})
	}
}

func TestRemoteOnQueuesOneActivation(t *testing.T) {
	f := typedFixture(t, crewYAML, "designer")
	f.status("designer", "busy", *f.now)
	for range 2 {
		_, err := f.s.RemoteLive("designer", true)
		require.NoError(t, err)
	}
	assert.Len(t, f.s.State.Role("designer").Inbox, 1, "two calls serialized by the command lock must queue only one activation")
	f.status("designer", "idle", *f.now)
	f.s.DeliverTo("designer")
	f.rg.byPID[f.tm.up["designer"]].BridgeSessionID = "session_alpha"
	*f.now = f.now.Add(time.Minute)
	f.s.DeliverTo("designer")
	assert.Equal(t, []string{"/remote-control zm-designer"}, f.tm.typed["designer"], "after the first call succeeds, no second activation may be typed")
}

func TestRemoteOffWithdrawsAnUnsentOn(t *testing.T) {
	f := typedFixture(t, crewYAML, "designer")
	f.status("designer", "busy", *f.now)
	_, err := f.s.RemoteLive("designer", true)
	require.NoError(t, err)
	said, err := f.s.RemoteLive("designer", false)
	require.NoError(t, err)
	t.Log(said)
	f.status("designer", "idle", *f.now)
	f.s.DeliverTo("designer")
	assert.Empty(t, f.tm.typed["designer"], "an activation withdrawn before it was typed must not open the bridge later")
}

func TestRemoteOnDroppedWhenTheSessionOpenedMeanwhile(t *testing.T) {
	f := typedFixture(t, crewYAML, "designer")
	f.status("designer", "busy", *f.now)
	_, err := f.s.RemoteLive("designer", true)
	require.NoError(t, err)
	f.status("designer", "idle", *f.now)
	f.rg.byPID[f.tm.up["designer"]].BridgeSessionID = "session_alpha"
	f.s.DeliverTo("designer")
	assert.Empty(t, f.tm.typed["designer"], "a bridge opened while the activation waited needs no new command")
}
