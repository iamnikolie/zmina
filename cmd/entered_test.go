package cmd

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
)

func opsAsk(t *testing.T, ops, id string) asks.Ask {
	t.Helper()

	c, err := crew.Load(ops)
	require.NoError(t, err)

	a, err := askStore(c).Get(id)
	require.NoError(t, err)

	return a
}

// What a session of another crew enters in this crew's ledger by hand says so, in todo ls, show and log; the owner's own
// terminal, and a session of the crew itself, enter as they always did.
func TestEnteredFromAnotherCrew(t *testing.T) {
	def, ops := peerCrews(t)

	// The default crew's dispatcher adds a question to ops's list.
	t.Setenv("ZMINA_CREW", def)
	t.Setenv("ZMINA_ROLE", "dispatcher")

	_, _, err := zm(t, ops, "todo", "add", "Restart the box?", "--rec", "yes")
	require.NoError(t, err)
	assert.Equal(t, "dispatcher of crew default", opsAsk(t, ops, "A-1").Entered)

	out, _, err := zm(t, ops, "todo", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "entered by dispatcher of crew default")

	// It answers with the owner's hand (no role), still in its own crew's session.
	t.Setenv("ZMINA_ROLE", "")

	_, _, err = zm(t, ops, "todo", "answer", "A-1", "the owner said in chat: yes, tonight")
	require.NoError(t, err)
	assert.Equal(t, "owner, entered by a session of crew default", opsAsk(t, ops, "A-1").ClosedBy)

	out, _, err = zm(t, ops, "show", "A-1")
	require.NoError(t, err)
	assert.Contains(t, out, "entered by: dispatcher of crew default")
	assert.Contains(t, out, "closed by: owner, entered by a session of crew default")

	out, _, err = zm(t, ops, "log")
	require.NoError(t, err)
	assert.Contains(t, out, "(entered by a session of crew default)")

	// The owner's own terminal, and a session of ops itself, are no other crew's.
	t.Setenv("ZMINA_CREW", "")

	_, _, err = zm(t, ops, "todo", "add", "Rotate the logs?")
	require.NoError(t, err)
	assert.Empty(t, opsAsk(t, ops, "A-2").Entered)

	t.Setenv("ZMINA_CREW", ops)
	t.Setenv("ZMINA_ROLE", "dispatcher")

	_, _, err = zm(t, ops, "todo", "answer", "A-2", "yes")
	require.NoError(t, err)
	assert.Equal(t, "role dispatcher", opsAsk(t, ops, "A-2").ClosedBy)

	out, _, err = zm(t, ops, "show", "A-2")
	require.NoError(t, err)
	assert.NotContains(t, out, "entered by")
}

// A tool of a seat on the shared Codex daemon carries neither $ZMINA_CREW nor $ZMINA_ROLE, only its thread: what it enters in another
// crew's ledger says whose it is all the same, on the question, its answer and the events. A thread no crew's seat runs (the owner's own
// Codex) enters as the owner's hand did before.
func TestEnteredFromASharedCodexSeatOfAnotherCrew(t *testing.T) {
	def, ops := peerCrews(t)

	text, err := os.ReadFile(def)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(def, []byte(strings.Replace(string(text), "  dev:\n    boot: hello\n", codexSeats("dev"), 1)), 0o600))

	seats := newCodexSeatCrew(t, def, map[string]string{"dev": "thread-1"})
	target := &codexSeatCrew{file: ops, pids: seats.pids}

	_, errOut, err := target.zm(t, "", "thread-1", "todo", "add", "Restart the box?")
	require.NoError(t, err, errOut)
	assert.Equal(t, "dev of crew default", opsAsk(t, ops, "A-1").Entered)

	_, errOut, err = target.zm(t, "", "thread-1", "todo", "answer", "A-1", "yes, tonight")
	require.NoError(t, err, errOut)
	assert.Equal(t, "owner, entered by dev of crew default", opsAsk(t, ops, "A-1").ClosedBy)

	out, _, err := target.zm(t, "", "", "log")
	require.NoError(t, err)
	assert.Contains(t, out, "(entered by dev of crew default)")

	// The owner's own Codex: its thread is no seat's anywhere.
	_, errOut, err = target.zm(t, "", "thread-owner", "todo", "add", "Rotate the logs?")
	require.NoError(t, err, errOut)
	assert.Empty(t, opsAsk(t, ops, "A-2").Entered)

	_, errOut, err = target.zm(t, "", "thread-owner", "todo", "answer", "A-2", "yes")
	require.NoError(t, err, errOut)
	assert.Equal(t, "owner", opsAsk(t, ops, "A-2").ClosedBy)

	// The seat working its own crew enters nothing.
	_, errOut, err = seats.zm(t, "", "thread-1", "todo", "add", "Ship it?")
	require.NoError(t, err, errOut)

	c, err := crew.Load(def)
	require.NoError(t, err)

	own, err := askStore(c).Get("A-1")
	require.NoError(t, err)
	assert.Equal(t, "dev", own.By)
	assert.Empty(t, own.Entered)
}
