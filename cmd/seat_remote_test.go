package cmd

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// zmina seat remote writes the role's key for its next start; a down seat waits for it,
// a copy is refused, a Codex seat is refused, and doctor names who starts with --remote-control.
func TestSeatRemoteWritesTheKeyAndDoctorNamesWhoIsOpen(t *testing.T) {
	crewFile := testCrew(t, "  dev:\n    boot: hi\n    remote_control: false\n  cx:\n    runtime: codex\n")

	out, _, _ := zm(t, crewFile, "doctor")
	assert.Contains(t, out, "--remote-control at start: dispatcher (copies follow their role)")

	out, _, err := zm(t, crewFile, "seat", "remote", "dev", "on")
	require.NoError(t, err)
	assert.Contains(t, out, "dev is down: its next start carries it")
	assert.Contains(t, string(mustRead(t, crewFile)), "  dev:\n    boot: hi\n    remote_control: true\n")

	out, _, _ = zm(t, crewFile, "doctor")
	assert.Contains(t, out, "--remote-control at start: dispatcher, dev")

	_, _, err = zm(t, crewFile, "seat", "remote", "dev#2", "off")
	require.ErrorContains(t, err, "dev#2 is a copy of dev and runs on its key")
	assert.Contains(t, string(mustRead(t, crewFile)), "    remote_control: true\n")

	_, _, err = zm(t, crewFile, "seat", "remote", "cx", "on")
	require.ErrorContains(t, err, "cx runs codex: Remote Control is Claude-only")
	assert.NotContains(t, string(mustRead(t, crewFile)), "  cx:\n    runtime: codex\n    remote_control")

	_, _, err = zm(t, crewFile, "seat", "remote", "dev", "maybe")
	require.ErrorContains(t, err, "on or off")

	_, _, err = zm(t, crewFile, "seat", "remote", "dispatcher", "off")
	require.NoError(t, err)

	out, _, _ = zm(t, crewFile, "doctor")
	assert.Contains(t, out, "--remote-control at start: dev (copies")
	assert.Contains(t, out, "the dispatcher dispatcher has remote_control: false, so it starts without --remote-control")
}
