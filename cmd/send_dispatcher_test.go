package cmd

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// send dispatcher --when-idle from a role queues the signal note queues, says an identical repeat is already queued, and
// with --if-up exits 3 while the dispatcher is down, queueing nothing.
func TestSendDispatcherQueuesWhatNoteQueues(t *testing.T) {
	sent := testCrew(t, "  dev:\n")
	noted := testCrew(t, "  dev:\n")
	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err := zm(t, sent, "send", "dispatcher", "--when-idle", "--if-up", "L-3 is ready")

	var ee *exitError
	require.ErrorAs(t, err, &ee)
	assert.Equal(t, exitDown, ee.code)
	assert.Empty(t, stateOf(t, sent).Signals, "nothing queued while the dispatcher is down")

	got, _, err := zm(t, sent, "send", "dispatcher", "--when-idle", "L-3 is ready")
	require.NoError(t, err)

	want, _, err := zm(t, noted, "note", "L-3 is ready")
	require.NoError(t, err)
	assert.Equal(t, want, got)
	assert.Equal(t, "queued for the dispatcher: it goes once it can take it\n", got)
	assert.Equal(t, stateOf(t, noted).Signals, stateOf(t, sent).Signals)
	assert.Equal(t, []string{"S-1 dev: L-3 is ready"}, stateOf(t, sent).Signals)

	again, _, err := zm(t, sent, "send", "dispatcher", "--when-idle", "L-3", "is", "ready")
	require.NoError(t, err)
	assert.Equal(t, "already queued for the dispatcher\n", again)

	// --from names a source that is not a role, as note's did.
	_, _, err = zm(t, sent, "send", "dispatcher", "--when-idle", "--from", "mr-watch", "!35")
	require.NoError(t, err)
	assert.Equal(t, []string{"S-1 dev: L-3 is ready", "S-2 mr-watch: !35"}, stateOf(t, sent).Signals)
}

// The word dispatcher is the crew's dispatcher whatever its key; --key is report's keyed report, its output unchanged.
func TestSendDispatcherByWordAndKeyedReport(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	body, err := os.ReadFile(file)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file, []byte(strings.Replace(string(body), "roles:\n  dispatcher:", "dispatcher: boss\nroles:\n  boss:", 1)), 0o600))
	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err = zm(t, file, "send", "dispatcher", "--when-idle", "hello")
	require.NoError(t, err)
	assert.Equal(t, []string{"S-1 dev: hello"}, stateOf(t, file).Signals)

	got, _, err := zm(t, file, "send", "dispatcher", "--key", "T-1/review", "Ready")
	require.NoError(t, err)
	assert.Equal(t, "report T-1/review · queued: true\n", got)

	old, errOut, err := zm(t, file, "report", "Ready", "--key", "T-1/review")
	require.NoError(t, err)
	assert.Equal(t, "report T-1/review · queued: false\n", old, "the same report again is a count")
	assert.Contains(t, errOut, "zmina report is now zmina send dispatcher --key")
	assert.Equal(t, 2, stateOf(t, file).Reports["dev/T-1/review"].Count)
}

// The signal and report flags go only where they mean something.
func TestSendDispatcherFlagsAreRefusedElsewhere(t *testing.T) {
	file := testCrew(t, "  dev:\n")

	for _, args := range [][]string{
		{"send", "dev", "--when-idle", "--if-up", "hi"},
		{"send", "dev", "--key", "k", "hi"},
		{"send", "dispatcher", "--if-up", "hi"},
		{"send", "dispatcher", "--when-idle", "--task", "T-1", "--from", "x", "hi"},
		{"send", "dispatcher", "--key", "k", "--if-up", "hi"},
	} {
		_, _, err := zm(t, file, args...)
		require.Error(t, err, "%v", args)
	}

	assert.Empty(t, stateOf(t, file).Signals)
	assert.Empty(t, stateOf(t, file).Reports)
}
