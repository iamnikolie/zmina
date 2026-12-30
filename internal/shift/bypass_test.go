package shift

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
)

func switchTo(t *testing.T, f fix, choice string) {
	t.Helper()

	*f.now = f.now.Add(time.Minute)
	require.NoError(t, f.s.Crew.Layout().WriteBypass(crew.BypassChoice{Choice: choice, By: "hand", At: *f.now}))
}

// bypassFixture is a crew with the designer up in bypass of its own args, on a conversation of its own.
func bypassFixture(t *testing.T, status string) fix {
	t.Helper()

	f, _ := nativeFixture(t, crewYAML)
	f.s.Crew.Roles["designer"].Args = []string{"--permission-mode", "bypassPermissions"}
	upNative(t, f, "designer")
	f.rg.byPID[f.tm.up["designer"]].Cwd = f.s.Crew.Dir
	f.rg.byPID[f.tm.up["designer"]].Status = status
	*f.now = f.now.Add(10 * time.Minute)

	return f
}

// Off starts an idle role again on its conversation with no bypass, whatever its args or the namespace's settings ask for.
func TestBypassOffRestartsAnIdleRole(t *testing.T) {
	f := bypassFixture(t, "idle")
	s := f.s
	assert.False(t, s.BypassStale("designer"), "nothing was switched")
	assert.Empty(t, s.BypassRestart("designer", *f.now, true))

	switchTo(t, f, crew.BypassOff)
	require.True(t, s.BypassStale("designer"))
	assert.True(t, s.deliveryHeld("designer", *f.now), "no new work in the old mode")

	require.NotEmpty(t, s.BypassRestart("designer", *f.now, false))
	require.Len(t, s.Restarts, 1)
	*f.now = f.now.Add(time.Second)
	assert.Contains(t, s.FinishRestart(s.Restarts[0]), "restarted")

	argv := f.tm.argv["designer"]
	assert.NotContains(t, argv, "bypassPermissions")
	assert.Contains(t, argv, "sid-designer", "on its conversation")
	assert.Equal(t, "disable", settingsOf(t, argv)["permissions"].(map[string]any)["disableBypassPermissionsMode"])
	assert.False(t, s.BypassStale("designer"))
	assert.False(t, s.State.Role("designer").Held)
	assert.NotContains(t, s.State.Role("designer").Inbox, bypassCut, "no turn was cut")

	// Cleared, it runs as the crew file writes it again.
	switchTo(t, f, "")
	assert.True(t, s.BypassStale("designer"))
}

// A busy role is left to end its turn; --now cuts it and says so.
func TestBypassBusyRole(t *testing.T) {
	f := bypassFixture(t, "busy")
	switchTo(t, f, crew.BypassOff)

	assert.Empty(t, f.s.BypassRestart("designer", *f.now, false))
	assert.True(t, f.s.State.Role("designer").Up)

	require.NotEmpty(t, f.s.BypassRestart("designer", *f.now, true))
	*f.now = f.now.Add(time.Second)
	f.s.FinishRestart(f.s.Restarts[0])
	assert.Contains(t, f.s.State.Role("designer").Inbox, bypassCut)
	assert.Contains(t, f.tm.argv["designer"], "sid-designer")
}

// A command that died after it put the role down: the beat starts it from what the state holds, on its conversation.
func TestBypassRestartFinishedByTheBeat(t *testing.T) {
	f := bypassFixture(t, "busy")
	switchTo(t, f, crew.BypassOff)
	require.NotEmpty(t, f.s.BypassRestart("designer", *f.now, true))
	f.s.Restarts = nil

	raw, err := json.Marshal(f.s.State)
	require.NoError(t, err)

	st, _, err := decode(raw)
	require.NoError(t, err)
	f.s.State = st

	*f.now = f.now.Add(2 * downingFor)
	assert.Contains(t, f.s.finishStale("designer", f.s.State.Role("designer"), *f.now), "restarted")
	assert.True(t, f.s.State.Role("designer").Up)
	assert.Contains(t, f.tm.argv["designer"], "sid-designer")
	assert.NotContains(t, f.tm.argv["designer"], "bypassPermissions")
	assert.Contains(t, f.s.State.Role("designer").Inbox, bypassCut)
}

// The beat itself begins the restart of a role the command left busy, once it is idle.
func TestBypassRestartByTheBeat(t *testing.T) {
	f := bypassFixture(t, "idle")
	switchTo(t, f, crew.BypassOff)
	f.s.Tick()
	require.Len(t, f.s.Restarts, 1)
	assert.True(t, f.s.Restarts[0].Bypass)
}

// The kit's own rules under permissions stay beside what off adds; on needs no confirmation at the start; own changes nothing.
func TestBypassSettings(t *testing.T) {
	deny := []any{"Bash(rm *)"}
	kit := map[string]any{"permissions": map[string]any{"deny": deny}}

	got := bypassSettings(crew.BypassOff, map[string]any{"permissions": kit["permissions"], "skipDangerousModePermissionPrompt": true})
	assert.Equal(t, map[string]any{"permissions": map[string]any{"deny": deny, "disableBypassPermissionsMode": "disable"}}, got)
	assert.Equal(t, map[string]any{"deny": deny}, kit["permissions"], "the kit's map is not written through")
	assert.Equal(t, map[string]any{"skipDangerousModePermissionPrompt": true}, bypassSettings(crew.BypassOn, nil))
	assert.Nil(t, bypassSettings(crew.BypassOwn, nil))
}

// Without the key and a choice, each runtime starts with the very command line the crew file writes.
func TestNoBypassKeyChangesNoCommand(t *testing.T) {
	for _, runtime := range []string{"", "codex", "antigravity"} {
		f, _ := nativeFixture(t, crewYAML)
		r := f.s.Crew.Roles["designer"]
		r.Runtime = runtime

		started, mode := f.s.StartsIn(r)
		assert.Same(t, r, started, runtime)
		assert.Equal(t, crew.BypassOwn, mode)

		before := f.s.Command(r, "")
		f.s.Crew.BypassKey = crew.BypassOn
		assert.NotEqual(t, before, f.s.Command(r, ""), "%s: the key does change it", runtime)
	}
}
