package cmd

import (
	"os"
	"strings"
	"testing"

	"github.com/iamnikolie/zmina/internal/cli/meshing"

	"github.com/iamnikolie/zmina/internal/cli"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// send dispatcher --when-idle --signal from a role queues the signal note queues, says an identical repeat is already queued,
// and with --if-up exits 3 while the dispatcher is down, queueing nothing.
func TestSendDispatcherSignalQueuesWhatNoteQueues(t *testing.T) {
	sent := testCrew(t, "  dev:\n")
	noted := testCrew(t, "  dev:\n")
	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err := zm(t, sent, "send", "dispatcher", "--when-idle", "--if-up", "L-3 is ready")

	var ee *cli.ExitError
	require.ErrorAs(t, err, &ee)
	assert.Equal(t, meshing.ExitDown, ee.Code)
	assert.Empty(t, stateOf(t, sent).Signals, "nothing queued while the dispatcher is down")

	got, _, err := zm(t, sent, "send", "dispatcher", "--when-idle", "--signal", "L-3 is ready")
	require.NoError(t, err)

	want, errOut, err := zm(t, noted, "note", "L-3 is ready")
	require.NoError(t, err)
	assert.Contains(t, errOut, "zmina note is now zmina send dispatcher --when-idle --signal", "the notice names a form that queues a signal")
	assert.Equal(t, want, got)
	assert.Equal(t, "queued for the dispatcher: it goes once it can take it\n", got)
	assert.Equal(t, stateOf(t, noted).Signals, stateOf(t, sent).Signals)
	assert.Equal(t, []string{"S-1 dev: L-3 is ready"}, stateOf(t, sent).Signals)

	again, _, err := zm(t, sent, "send", "dispatcher", "--when-idle", "--signal", "L-3", "is", "ready")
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

	_, _, err = zm(t, file, "send", "dispatcher", "--when-idle", "--signal", "hello")
	require.NoError(t, err)
	assert.Equal(t, []string{"S-1 dev: hello"}, stateOf(t, file).Signals)

	out, _, err := zm(t, file, "send", "dispatcher", "--when-idle", "hi")
	require.NoError(t, err)
	assert.Regexp(t, `^queued for boss as S-\d+: delivered once it is up and between turns; said again until it acks\n$`, out)
	assert.Len(t, stateOf(t, file).Roles["boss"].Inbox, 1, "a plain line goes to the dispatcher's key")

	got, _, err := zm(t, file, "send", "dispatcher", "--key", "T-1/review", "Ready")
	require.NoError(t, err)
	assert.Equal(t, "report T-1/review · queued: true\n", got)

	old, errOut, err := zm(t, file, "report", "Ready", "--key", "T-1/review")
	require.NoError(t, err)
	assert.Equal(t, "report T-1/review · queued: false\n", old, "the same report again is a count")
	assert.Contains(t, errOut, "zmina report is now zmina send dispatcher --key")
	assert.Equal(t, 2, stateOf(t, file).Reports["dev/T-1/review"].Count)
}

// In a crew whose role called dispatcher is not its dispatcher, a plain line to the word goes to that role, while a signal
// (note, its old name, among them) and a keyed report go to the crew's dispatcher, as note and report always sent them.
func TestSendDispatcherSignalOfACrewWithARoleCalledDispatcher(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	body, err := os.ReadFile(file)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file, []byte(strings.Replace(string(body), "roles:\n  dispatcher:", "dispatcher: boss\nroles:\n  boss:\n  dispatcher:", 1)), 0o600))
	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err = zm(t, file, "note", "hello")
	require.NoError(t, err)

	_, _, err = zm(t, file, "note", "--from", "mr-watch", "!35")
	require.NoError(t, err)

	_, _, err = zm(t, file, "send", "dispatcher", "--when-idle", "--signal", "again")
	require.NoError(t, err)
	assert.Equal(t, []string{"S-1 dev: hello", "S-2 mr-watch: !35", "S-3 dev: again"}, stateOf(t, file).Signals)

	out, _, err := zm(t, file, "send", "dispatcher", "--key", "T-1/review", "Ready")
	require.NoError(t, err)
	assert.Equal(t, "report T-1/review · queued: true\n", out)

	out, _, err = zm(t, file, "send", "dispatcher", "--when-idle", "hi")
	require.NoError(t, err)
	assert.Regexp(t, `^queued for dispatcher as S-\d+:`, out)

	st := stateOf(t, file)
	assert.Len(t, st.Roles["dispatcher"].Inbox, 1, "a plain line goes to the role of that name")
	assert.Empty(t, st.Roles["boss"].Inbox)
	assert.Equal(t, 1, st.Reports["dev/T-1/review"].Count)
}

// The signal and report flags go only where they mean something.
func TestSendDispatcherFlagsAreRefusedElsewhere(t *testing.T) {
	file := testCrew(t, "  dev:\n")

	for _, args := range [][]string{
		{"send", "dev", "--when-idle", "--if-up", "hi"},
		{"send", "dev", "--key", "k", "hi"},
		{"send", "dispatcher", "--if-up", "hi"},
		{"send", "dispatcher", "--signal", "hi"},
		{"send", "dev", "--when-idle", "--signal", "hi"},
		{"send", "dispatcher", "--when-idle", "--signal", "--task", "T-1", "hi"},
		{"send", "dispatcher", "--key", "k", "--signal", "hi"},
		{"send", "dispatcher", "--when-idle", "--task", "T-1", "--from", "x", "hi"},
		{"send", "dispatcher", "--key", "k", "--if-up", "hi"},
	} {
		_, _, err := zm(t, file, args...)
		require.Error(t, err, "%v", args)
	}

	assert.Empty(t, stateOf(t, file).Signals)
	assert.Empty(t, stateOf(t, file).Reports)
}

// A plain send dispatcher --when-idle (no --signal, --if-up or --from) is a line as main's send queued it, from a role and
// from the owner's hand alike: an S-id, said again until the dispatcher acks it, an identical repeat a line of its own, a
// text of more than one line refused. Signals stay empty.
func TestSendDispatcherPlainLineIsTracked(t *testing.T) {
	for _, who := range []string{"dev", ""} {
		file := testCrew(t, "  dev:\n")
		t.Setenv("ZMINA_ROLE", who)

		out, _, err := zm(t, file, "send", "dispatcher", "--when-idle", "L-3 is ready")
		require.NoError(t, err, who)
		assert.Equal(t, "queued for dispatcher as S-1: delivered once it is up and between turns; said again until it acks\n", out, who)

		// The telegram plugin's form: flags first, then -- dispatcher <text>.
		out, _, err = zm(t, file, "send", "--when-idle", "--", "dispatcher", "L-3 is ready")
		require.NoError(t, err, who)
		assert.Equal(t, "queued for dispatcher as S-2: delivered once it is up and between turns; said again until it acks\n", out, who)

		_, _, err = zm(t, file, "send", "dispatcher", "--when-idle", "two\nlines")
		require.ErrorContains(t, err, "send takes one line", who)
		assert.Equal(t, `send takes one line: join the points with " · " (a long line is kept whole), or put a long text in a file and send its path`, err.Error(), who)

		st := stateOf(t, file)
		assert.Empty(t, st.Signals, who)
		require.Len(t, st.Roles["dispatcher"].Inbox, 2, who)
		assert.Contains(t, st.Roles["dispatcher"].Inbox[0], "L-3 is ready", who)
		assert.Contains(t, st.Roles["dispatcher"].Inbox[1], "L-3 is ready", who)
	}
}
