package meshing_test

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/remotereq"
)

// Nothing is relayed: a role writes to the role it means, and zmina carries the line or the task to the node its seat is
// placed on. Each way of writing to a seat on another node of the crew reaches it there, never a dispatcher.

// A line to a role of this crew named with its crew, or with its node and crew, goes to the seat on beta as a line by name does.
func TestSendOwnCrewAddressReachesTheFarSeat(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)

	for i, to := range []string{"beta/acme/analyst", "acme/analyst"} {
		out, err := w.on("alpha", "dev", "send", to, "q"+to)
		require.NoError(t, err, to)
		assert.Contains(t, out, ": a line for analyst on beta\nhanded over to beta: queued for its role ", to)

		in := w.inbox("beta", "analyst")
		require.Len(t, in, i+1, to)
		assert.True(t, strings.HasPrefix(in[i], "from dev@alpha: q"+to), in[i])
	}

	assert.Empty(t, w.inbox("alpha", "dispatcher"), "no dispatcher passes it on")
	assert.Empty(t, w.inbox("beta", "dispatcher"), "no dispatcher passes it on")
}

// tell, send's old name, writes to a role as send does: by name, or as <node>/<crew>/<role>.
func TestTellToARoleReachesTheFarSeat(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)

	for i, to := range []string{"analyst", "beta/acme/analyst"} {
		out, err := w.on("alpha", "dev", "tell", to, "q"+to)
		require.NoError(t, err, to)
		assert.Contains(t, out, ": a line for analyst on beta\nhanded over to beta: queued for its role ", to)

		in := w.inbox("beta", "analyst")
		require.Len(t, in, i+1, to)
		assert.True(t, strings.HasPrefix(in[i], "from dev@alpha: q"+to), in[i])
	}

	assert.Empty(t, w.inbox("beta", "dispatcher"))
}

// A queued line (--when-idle) for a seat on beta waits there for its role, not here.
func TestQueuedLineReachesTheFarSeat(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)

	out, err := w.on("alpha", "dev", "send", "--when-idle", "analyst", "when you can")
	require.NoError(t, err)
	assert.Contains(t, out, ": a line for analyst on beta\nhanded over to beta: queued for its role ")

	in := w.inbox("beta", "analyst")
	require.Len(t, in, 1)
	assert.True(t, strings.HasPrefix(in[0], "from dev@alpha: when you can"), in[0])
	assert.Empty(t, w.inbox("alpha", "analyst"))
}

// task new --route whose routes pick a seat on beta asks beta's ledger for the task, as task new <role> does.
func TestTaskNewRouteToAFarSeatIsAskedThere(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles) + "routes:\n  - kind: {analysis: analyst}\n"
	w := newLinesWorld(t, body, body)

	out, err := w.on("alpha", "dev", "task", "new", "--route", "--kind", "analysis", "pull", "the", "numbers", "--title", "Numbers")
	require.NoError(t, err)

	id := taskRequestOf(t, out)
	assert.Contains(t, out, "queued "+id+": a task for analyst on beta\n")
	assert.Empty(t, w.tasks("alpha"), "nothing is made on alpha's own ledger")

	recs := w.records("beta")
	require.Len(t, recs, 1)
	assert.Equal(t, remotereq.Received, recs[0].Step)

	w.beat("beta")

	got := w.tasks("beta")
	require.Len(t, got, 1)
	assert.Equal(t, "analyst", got[0].Role)
	assert.Equal(t, "Numbers", got[0].Title)
}

// The owner's hand cannot sign a line as a role: refused loudly with the command that reaches the seat, nothing queued, no
// dispatcher named.
func TestFarSeatFromTheHandSaysHowToReachIt(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)

	for _, args := range [][]string{{"send", "analyst", "q"}, {"task", "new", "analyst", "q"}} {
		_, err := w.on("alpha", "", args...)
		require.Error(t, err, args)
		assert.Regexp(t, `the owner reaches it with zmina attach beta/\S+ analyst`, err.Error(), args)
		assert.NotContains(t, err.Error(), "dispatcher", args)
	}

	assert.Empty(t, w.inbox("beta", "analyst"))
}

// The owner's answer to a question whose asker the crew file now places on another node is not carried from here: the answer
// says so, with the command that reaches the seat, and never drops it silently.
func TestOwnersAnswerToAnAskerPlacedAwaySaysSo(t *testing.T) {
	file := testCrew(t, "  dev: {place: alpha}\n  ops: {}\n"+spreadDecl)
	asNode(t, "alpha")

	_, _, err := zm(t, file, "task", "new", "dev", "pick a region")
	require.NoError(t, err)

	as(t, "dev")
	out, _, err := zm(t, file, "todo", "add", "--task", "T-1", "--option", "eu", "--option", "us", "Which region?")
	require.NoError(t, err)
	id := strings.TrimSpace(out)
	as(t, "")

	// dev moves to beta by an edit of the file.
	body, err := os.ReadFile(file)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file, []byte(strings.Replace(string(body), "dev: {place: alpha}", "dev: {place: beta}", 1)), 0o600))

	out, _, err = zm(t, file, "todo", "answer", id, "us-east")
	require.NoError(t, err)
	assert.Regexp(t, `^`+id+` · answer · queued for the dispatcher; dev is placed on beta/\S+: not told from this node `+
		`\(zmina attach beta/\S+ dev\)\n$`, out)
	assert.Contains(t, askerSignals(t, file), "dev, who asked, is placed on beta/")
}

// A node named in the address is never dropped: alpha/<crew>/analyst names alpha's copy, and analyst is placed only on beta, so
// send and task new refuse it rather than carry it to beta.
func TestOwnCrewAddressOfThisNodeKeepsTheNode(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)

	for _, args := range [][]string{{"send", "alpha/acme/analyst", "q"}, {"task", "new", "alpha/acme/analyst", "q"}} {
		_, err := w.on("alpha", "dev", args...)
		require.ErrorContains(t, err, "analyst@alpha: analyst is placed on beta, not on alpha", args)
	}

	assert.Empty(t, w.inbox("beta", "analyst"))
	assert.Empty(t, w.records("beta"))
	assert.Empty(t, w.tasks("alpha"))

	// The role placed here, named with this node, is the role.
	out, err := w.on("alpha", "", "task", "new", "alpha/acme/dev", "fix", "it")
	require.NoError(t, err)
	assert.Equal(t, "T-1 · dev\n", out)
}
