package meshing_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/plugin"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/todoflow"
)

// acrossLeadRoles: the lead on alpha, its worker on beta; dev on alpha and analyst on beta work under no lead.
const acrossLeadRoles = "  dev: {place: alpha}\n  research-lead: {place: alpha}\n  analyst: {place: beta}\n" +
	"  researcher: {place: beta, lead: research-lead}\n"

// farRequestOf is the request id a close or a reply (noun) from here is queued under, as its out says.
func farRequestOf(t *testing.T, out, noun string) string {
	t.Helper()

	for _, l := range strings.Split(out, "\n") {
		if f := strings.Fields(l); len(f) > 3 && f[0] == "queued" && f[2] == "a" && f[3] == noun {
			return strings.TrimSuffix(f[1], ":")
		}
	}

	require.Fail(t, "no "+noun+" queued", out)

	return ""
}

// taskOn is task id on node's ledger.
func (w *linesWorld) taskOn(node, id string) task.Task {
	w.t.Helper()

	for _, t := range w.tasks(node) {
		if t.ID == id {
			return t
		}
	}

	require.Fail(w.t, "no "+id+" on "+node)

	return task.Task{}
}

// askOn is ask id on node.
func (w *linesWorld) askOn(node, id string) asks.Ask {
	w.t.Helper()

	var a asks.Ask

	w.as(node, func(file string) {
		c, err := crew.Load(file)
		require.NoError(w.t, err)

		a, err = cli.AskStore(c).Get(id)
		require.NoError(w.t, err)
	})

	return a
}

// filedOnBeta is role on alpha filing a task for worker on beta, made there and its receipt taken back: its id on beta.
func (w *linesWorld) filedOnBeta(role, worker string, asked ...string) string {
	w.t.Helper()

	before := len(w.tasks("beta"))

	_, err := w.on("alpha", role, append([]string{"task", "new", worker}, asked...)...)
	require.NoError(w.t, err)

	w.beat("beta")

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(w.t, err)

	got := w.tasks("beta")
	require.Len(w.t, got, before+1)

	return got[len(got)-1].ID
}

// TestLeadClosesItsWorkersTaskOnAnotherNode: the lead on alpha closes, reopens and drops the task it filed for its worker on beta;
// another role's close of it, and the lead's close of a task of a role with no lead, are refused there with why, nothing changed,
// and the writer is told. Each closure comes back to the lead as before.
func TestLeadClosesItsWorkersTaskOnAnotherNode(t *testing.T) {
	body := linesCrew("%s", linesNodes, acrossLeadRoles)
	w := newLinesWorld(t, body, body)

	id := w.filedOnBeta("research-lead", "researcher", "pull", "the", "numbers")
	require.Equal(t, "T-1", id)
	assert.Equal(t, "research-lead@alpha", w.taskOn("beta", id).By)

	// <node>/T-n names it on every node: on its own it is read here.
	out, err := w.on("beta", "", "task", "show", "beta/T-1")
	require.NoError(t, err)
	assert.Contains(t, out, "T-1 · researcher · ")

	// dev did not file it: refused on beta, the task stays open, dev is told.
	out, err = w.on("alpha", "dev", "task", "done", "beta/T-1")
	require.NoError(t, err)

	rid := farRequestOf(t, out, "close")
	assert.Contains(t, out, "queued "+rid+": a close for T-1 on beta\nhanded over to beta: refused: ", out)

	out, err = w.on("alpha", "", "message", "show", rid)
	require.NoError(t, err)
	assert.Contains(t, out, rid+" · close · refused: ")
	assert.Contains(t, out, "dev@alpha/acme → T-1@beta/acme")
	assert.Contains(t, out, "T-1 on beta was filed by research-lead@alpha: only who filed a worker's task closes or reopens it "+
		"from another node, and dev@alpha did not")
	assert.Equal(t, task.Open, w.taskOn("beta", id).State)

	w.reconcile("alpha")

	in := w.inbox("alpha", "dev")
	require.NotEmpty(t, in)
	assert.Contains(t, in[len(in)-1], "your close "+rid+" of T-1 on beta was refused there, nothing changed: ")

	// The lead closes it: done on beta, by the lead there; its closure comes back to the lead.
	out, err = w.on("alpha", "research-lead", "task", "done", "beta/T-1", "--note", "the table is good")
	require.NoError(t, err)

	rid = farRequestOf(t, out, "close")
	assert.Contains(t, out, "handed over to beta: ")
	assert.Contains(t, out, "receipts: zmina lines receipts show "+rid+" (taken on beta, or refused, with why)")

	got := w.taskOn("beta", id)
	assert.Equal(t, task.Done, got.State)
	require.NotNil(t, got.Closed)
	assert.Equal(t, "research-lead@alpha", got.Closed.By)

	w.tickBeta()

	out, err = w.on("alpha", "", "message", "show", rid)
	require.NoError(t, err)
	assert.Contains(t, out, rid+" · close · taken there ")

	assert.Contains(t, strings.Join(w.inbox("alpha", "research-lead"), "\n"), "beta T-1 done: the table is good")

	// Sent back: open again on beta, with the lead's note.
	_, err = w.on("alpha", "research-lead", "task", "set", "beta/T-1", "open", "--note", "a column is missing")
	require.NoError(t, err)
	assert.Equal(t, task.Open, w.taskOn("beta", id).State)

	// From here a close carries only its note; a state other than done, dropped or open is not sent.
	_, err = w.on("alpha", "research-lead", "task", "set", "beta/T-1", "waiting")
	require.ErrorContains(t, err, "beta/T-1 is kept on beta: from here it is closed (done, dropped) or opened again (open)")
	_, err = w.on("alpha", "research-lead", "task", "set", "beta/T-1", "--title", "x")
	require.ErrorContains(t, err, "beta/T-1 is kept on beta: from here it is closed (done, dropped) or opened again (open)")
	_, err = w.on("alpha", "research-lead", "task", "set", "beta/T-1", "done", "--title", "x")
	require.ErrorContains(t, err, "a close of it from here carries only --note")

	_, err = w.on("alpha", "research-lead", "task", "drop", "beta/T-1", "--note", "not needed")
	require.NoError(t, err)
	assert.Equal(t, task.Dropped, w.taskOn("beta", id).State)

	// dev's own task for analyst, who works under no lead: closed on beta, not from here.
	id = w.filedOnBeta("dev", "analyst", "check", "them")

	out, err = w.on("alpha", "dev", "task", "done", "beta/"+id)
	require.NoError(t, err)
	assert.Contains(t, out, "handed over to beta: refused: ")

	out, err = w.on("alpha", "", "message", "show", farRequestOf(t, out, "close"))
	require.NoError(t, err)
	assert.Contains(t, out, id+" on beta is analyst's, which works under no lead: it is closed on beta")
	assert.Equal(t, task.Open, w.taskOn("beta", id).State)

	// Names that do not hold are refused here, nothing queued.
	for _, c := range []struct{ id, want string }{
		{"gamma/T-1", "gamma/T-1: gamma is not one of nodes: (alpha, beta)"},
		{"beta/A-1", "beta/A-1: an id on another node is <node>/T-<n>"},
	} {
		_, err = w.on("alpha", "research-lead", "task", "done", c.id)
		require.ErrorContains(t, err, c.want)
	}
}

// TestWorkersQuestionReachesItsLeadOnAnotherNode: a worker on beta asks; its lead on alpha is sent the question as a line, the ask
// kept on beta addressed to it. Another role's answer is refused there; the lead's answer closes it on beta, and its lift puts
// another on the owner's list there.
func TestWorkersQuestionReachesItsLeadOnAnotherNode(t *testing.T) {
	body := linesCrew("%s", linesNodes, acrossLeadRoles)
	w := newLinesWorld(t, body, body)

	out, err := w.on("beta", "researcher", "todo", "add", "--rec", "the archive", "Which source?")
	require.NoError(t, err)
	require.Equal(t, "A-1", strings.TrimSpace(out))
	assert.Equal(t, "research-lead", w.askOn("beta", "A-1").To)

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	in := w.inbox("alpha", "research-lead")
	require.Len(t, in, 1)
	assert.True(t, strings.HasPrefix(in[0], "from researcher@beta: asks you beta/A-1 «Which source?» · recommended: «the archive»: "+
		"answer it with zmina todo yes|done|answer beta/A-1, or lift it to the owner with zmina todo lift beta/A-1"), in[0])

	// dev is not who it is addressed to: refused there, still open.
	out, err = w.on("alpha", "dev", "todo", "answer", "beta/A-1", "the", "forum")
	require.NoError(t, err)
	assert.Contains(t, out, "handed over to beta: refused: ")

	out, err = w.on("alpha", "", "message", "show", farRequestOf(t, out, "reply"))
	require.NoError(t, err)
	assert.Contains(t, out, "A-1 on beta is addressed to research-lead: research-lead answers it or lifts it to the owner, "+
		"and dev@alpha did not")
	assert.True(t, w.askOn("beta", "A-1").Open())

	// From here an answer goes as the lead itself, and a park is the owner's list's.
	_, err = w.on("alpha", "research-lead", "todo", "answer", "beta/A-1", "x", "--from", "hand")
	require.ErrorContains(t, err, "its lead answers it from here as itself")
	_, err = w.on("alpha", "research-lead", "todo", "park", "beta/A-1")
	require.ErrorContains(t, err, "beta/A-1 waits on you, not on the owner")

	// The lead answers: closed on beta, by it.
	out, err = w.on("alpha", "research-lead", "todo", "answer", "beta/A-1", "the", "archive,", "2025", "on")
	require.NoError(t, err)

	rid := farRequestOf(t, out, "reply")
	assert.Contains(t, out, "queued "+rid+": a reply for A-1 on beta\n")

	got := w.askOn("beta", "A-1")
	assert.Equal(t, asks.Answered, got.State)
	assert.Equal(t, "the archive, 2025 on", got.Answer)
	assert.Equal(t, "role research-lead@alpha", got.ClosedBy)

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	out, err = w.on("alpha", "", "message", "show", rid)
	require.NoError(t, err)
	assert.Contains(t, out, rid+" · reply · taken there ")

	// A different second answer of the same lead did not happen: refused as the ask stands, the first answer kept.
	out, err = w.on("alpha", "research-lead", "todo", "answer", "beta/A-1", "the", "forum")
	require.NoError(t, err)
	assert.Contains(t, out, "handed over to beta: refused: ")

	out, err = w.on("alpha", "", "message", "show", farRequestOf(t, out, "reply"))
	require.NoError(t, err)
	assert.Contains(t, out, "A-1 on beta is answered already, by your earlier reply «the archive, 2025 on»: this one changed "+
		"nothing")
	assert.Equal(t, "the archive, 2025 on", w.askOn("beta", "A-1").Answer)

	// Another question, lifted: on the owner's list on beta.
	out, err = w.on("beta", "researcher", "todo", "add", "Spend on the paid source?")
	require.NoError(t, err)
	require.Equal(t, "A-2", strings.TrimSpace(out))

	_, err = w.on("alpha", "research-lead", "todo", "lift", "beta/A-2")
	require.NoError(t, err)

	got = w.askOn("beta", "A-2")
	assert.True(t, got.Open())
	assert.Empty(t, got.To)

	// A lift again finds it on the owner's list already, and says so.
	out, err = w.on("alpha", "research-lead", "todo", "lift", "beta/A-2")
	require.NoError(t, err)

	out, err = w.on("alpha", "", "message", "show", farRequestOf(t, out, "reply"))
	require.NoError(t, err)
	assert.Contains(t, out, "A-2 on beta is on the owner's list already (lifted, or asked of him): nothing changed")

	_, err = w.on("alpha", "research-lead", "todo", "answer", "beta/A-2", "no")
	require.NoError(t, err)
	assert.Empty(t, w.askOn("beta", "A-2").Answer, "on the owner's list it is his")
}

// TestAWorkersTitledQuestionReachesItsLeadWhole: the line to a lead on another node is all of the question that crosses, so a
// title does not stand in for it: the question, its options and the recommendation with its reason come too, a long one cut so the
// line still fits what a node takes that has not said it takes more.
func TestAWorkersTitledQuestionReachesItsLeadWhole(t *testing.T) {
	body := linesCrew("%s", linesNodes, acrossLeadRoles)
	w := newLinesWorld(t, body, body)

	long := strings.Repeat("é", todoflow.TurnAnswerMax+50)

	_, err := w.on("beta", "researcher", "todo", "add", "--title", "Source", "--rec", "the archive", "--reason",
		"it has the 2025 rows", "--option", "the archive", "--option", "the forum",
		"Which source holds the regional numbers for the table, the archive or the forum? "+long)
	require.NoError(t, err)

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	in := w.inbox("alpha", "research-lead")
	require.Len(t, in, 1)
	assert.Contains(t, in[0], "asks you beta/A-1 «Source»: «Which source holds the regional numbers for the table, the archive "+
		"or the forum? ")
	assert.Contains(t, in[0], " · options: «the archive» | «the forum» · recommended: «the archive», because «it has the 2025 "+
		"rows»: answer it with zmina todo yes|done|answer beta/A-1")
	assert.NotContains(t, in[0], long, "a long question is cut")
	assert.Contains(t, in[0], "é…»")

	// Every part long, as many options as an ask takes: cut further, still sent.
	opts := []string{"todo", "add", "--title", "Sources", "--rec", long, "--reason", long}
	for range plugin.OptionsMax {
		opts = append(opts, "--option", strings.Repeat("<", plugin.OptionMax))
	}

	_, err = w.on("beta", "researcher", append(opts, long)...)
	require.NoError(t, err)
	assert.Equal(t, "research-lead", w.askOn("beta", "A-2").To, "its lead is told, not the owner")

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	in = w.inbox("alpha", "research-lead")
	require.Len(t, in, 2)
	assert.Contains(t, in[1], "asks you beta/A-2 «")

	// show reads this node's only, and says so for an id kept on another.
	_, err = w.on("alpha", "research-lead", "show", "beta/A-1")
	require.ErrorContains(t, err, "beta/A-1 is kept on beta, and show reads this node's only: a question of a worker there came "+
		"to its lead whole in its line")
}
