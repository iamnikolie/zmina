package meshing_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli/meshing"
	"github.com/iamnikolie/zmina/internal/cli/ops/crewline"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/message"
	"github.com/iamnikolie/zmina/internal/remotereq"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// askedOfBeta is a world where dev on alpha asked analyst on beta for a task, beta made it as T-1, and alpha took the receipt:
// the request's id.
func askedOfBeta(t *testing.T, w *linesWorld) string {
	t.Helper()

	out, err := w.on("alpha", "dev", "task", "new", "analyst", "pull", "the", "numbers", "--title", "Numbers")
	require.NoError(t, err)

	id := taskRequestOf(t, out)

	w.beat("beta")

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	out, err = w.on("alpha", "", "message", "show", id)
	require.NoError(t, err)
	require.Contains(t, out, "created by destination: beta T-1 at ")

	return id
}

// outcomeLines are the lines that wait for dev on alpha that tell what became of a task on beta.
func (w *linesWorld) outcomeLines() []string {
	w.t.Helper()

	var out []string

	for _, l := range w.inbox("alpha", "dev") {
		if strings.HasPrefix(l, "beta T-") {
			out = append(out, l)
		}
	}

	return out
}

// tickBeta is beta's beat, then alpha's sync: what beta queued reaches alpha.
func (w *linesWorld) tickBeta() {
	w.t.Helper()

	w.beat("beta")

	_, err := w.on("alpha", "", "node", "sync")
	require.NoError(w.t, err)
}

// TestTaskOutcomeComesBackToTheRoleThatAsked: what became of T-1 on beta goes back to dev on alpha, once each: its result,
// its closure, and after a reopen the closure again as the next revision. Nothing changes on alpha's own ledger.
func TestTaskOutcomeComesBackToTheRoleThatAsked(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)
	id := askedOfBeta(t, w)

	// Nothing to tell while the task is open with no result.
	w.tickBeta()
	assert.Empty(t, w.outcomeLines())

	result := filepath.Join(t.TempDir(), "result.json")
	require.NoError(t, os.WriteFile(result, []byte(`{"summary":"A table of the numbers.","done":"the table","remaining":"none",`+
		`"open_questions":"none","artifacts":"the sheet","next_step":"none"}`), 0o600))
	_, err := w.on("beta", "", "task", "result", "T-1", "--file", result)
	require.NoError(t, err)

	w.tickBeta()

	got := w.outcomeLines()
	require.Len(t, got, 1)
	assert.True(t, strings.HasPrefix(got[0], "beta T-1 result ready: A table of the numbers."), got[0])

	_, err = w.on("beta", "", "task", "done", "T-1", "--note", "the table is in the sheet")
	require.NoError(t, err)

	// However often beta beats and alpha syncs, each revision is told once.
	for range 2 {
		w.tickBeta()
	}

	got = w.outcomeLines()
	require.Len(t, got, 2)
	assert.True(t, strings.HasPrefix(got[1], "beta T-1 done: the table is in the sheet"), got[1])

	out, err := w.on("alpha", "", "message", "ls")
	require.NoError(t, err)
	assert.Regexp(t, `(?m)^`+regexp.QuoteMeta(id)+` · task · done beta T-1 \d\d:\d\d:\d\d · dev@alpha/acme → analyst@beta/acme · sent .* · Numbers$`, out)

	out, err = w.on("alpha", "", "message", "show", id)
	require.NoError(t, err)
	assert.Contains(t, out, "created by destination: beta T-1 at ")
	assert.Regexp(t, `result ready reported by destination: beta T-1, revision 1, at \S+ \(here \S+\): A table of the numbers\.`, out)
	assert.Regexp(t, `done reported by destination: beta T-1, revision 1, at \S+ \(here \S+\): the table is in the sheet`, out)
	assert.NotContains(t, out, "undelivered")

	// Reopened and closed again: the closure's next revision, told once more.
	_, err = w.on("beta", "", "task", "set", "T-1", "open")
	require.NoError(t, err)
	w.tickBeta()
	assert.Len(t, w.outcomeLines(), 2, "a reopen alone is no closure")

	_, err = w.on("beta", "", "task", "drop", "T-1", "--note", "not needed after all")
	require.NoError(t, err)
	w.tickBeta()

	got = w.outcomeLines()
	require.Len(t, got, 3)
	assert.True(t, strings.HasPrefix(got[2], "beta T-1 dropped: not needed after all"), got[2])

	out, err = w.on("alpha", "", "message", "show", id)
	require.NoError(t, err)
	assert.Regexp(t, `dropped reported by destination: beta T-1, revision 2, `, out)

	// A gist closes nothing on alpha: its ledger has no task.
	assert.Empty(t, w.tasks("alpha"))

	recs := w.records("beta")
	require.Len(t, recs, 1)
	require.NotNil(t, recs[0].Closure)
	assert.Equal(t, remotereq.Outcome{Event: "dropped", Revision: 2, Of: recs[0].Closure.Of, Gist: "not needed after all",
		At: recs[0].Closure.At, Queued: true}, *recs[0].Closure)
	require.NotNil(t, recs[0].Result)
	assert.Equal(t, 1, recs[0].Result.Revision)

}

// sendOutcome queues on beta, as beta, an outcome of request id from analyst to dev with a fresh envelope id (a copy that the
// mesh's seen list does not drop), and alpha syncs it.
func (w *linesWorld) sendOutcome(id, fromRole, toRole string, p mesh.TaskOutcome) {
	w.t.Helper()

	me, err := mesh.Open(filepath.Join(w.homeB, ".zmina", "mesh"))
	require.NoError(w.t, err)

	now := time.Now()
	rid, err := mesh.NewRequestID(me.Name, now)
	require.NoError(w.t, err)

	b, err := mesh.NewCrewBody(mesh.KindTaskOutcome, rid, fromRole, toRole, id, p)
	require.NoError(w.t, err)

	e, err := me.NewCrewEnvelope("acme", mesh.Address{Node: "alpha", Crew: "acme"}, b, now)
	require.NoError(w.t, err)
	require.NoError(w.t, me.Queue(e))

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(w.t, err)
}

// sent is alpha's record of request id.
func (w *linesWorld) sent(id string) message.CrewLineOut {
	w.t.Helper()

	c, err := crew.Load(w.fileA)
	require.NoError(w.t, err)

	t, err := crewline.CrewLineStore(c).LoadOut(id)
	require.NoError(w.t, err)

	return t
}

// TestTaskOutcomeKeepsTheNewestRevisionWhateverTheOrder: revisions are ordered by their number, never by when they came. The
// done of revision 2 comes first and is told; the parked of revision 1 that was overtaken on the way changes nothing, and
// revision 2 again (a replay in another envelope) is not told twice. The result's track has revisions of its own.
func TestTaskOutcomeKeepsTheNewestRevisionWhateverTheOrder(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)
	id := askedOfBeta(t, w)

	w.sendOutcome(id, "analyst", "dev", mesh.TaskOutcome{TaskID: "T-1", Event: "done", Revision: 2, Gist: "second"})
	w.sendOutcome(id, "analyst", "dev", mesh.TaskOutcome{TaskID: "T-1", Event: "parked", Revision: 1, Gist: "first"})
	w.sendOutcome(id, "analyst", "dev", mesh.TaskOutcome{TaskID: "T-1", Event: "done", Revision: 2, Gist: "second"})

	got := w.outcomeLines()
	require.Len(t, got, 1, got)
	assert.True(t, strings.HasPrefix(got[0], "beta T-1 done: second"), got[0])

	rec := w.sent(id)
	require.NotNil(t, rec.Closure)
	assert.Equal(t, 2, rec.Closure.Revision)
	assert.Equal(t, "done", rec.Closure.Event)
	assert.Nil(t, rec.Result)

	// A result of revision 1 is not overtaken by the closure's revision 2: another track.
	w.sendOutcome(id, "analyst", "dev", mesh.TaskOutcome{TaskID: "T-1", Event: "result-ready", Revision: 1, Gist: "the table"})

	got = w.outcomeLines()
	require.Len(t, got, 2, got)
	assert.True(t, strings.HasPrefix(got[1], "beta T-1 result ready: the table"), got[1])

	// The ticker's reconcile tells nothing again.
	w.reconcile("alpha")
	assert.Len(t, w.outcomeLines(), 2)
}

// TestTaskOutcomeThatDoesNotMatchItsRequestIsRefused: an outcome is checked against the request it names: the task made for
// it, the role asked and the role that asked. One that does not match changes nothing and tells no one.
func TestTaskOutcomeThatDoesNotMatchItsRequestIsRefused(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)
	id := askedOfBeta(t, w)

	w.sendOutcome(id, "analyst", "dev", mesh.TaskOutcome{TaskID: "T-9", Event: "done", Revision: 1, Gist: "another task"})
	w.sendOutcome(id, "dev", "analyst", mesh.TaskOutcome{TaskID: "T-1", Event: "done", Revision: 1, Gist: "roles turned"})

	assert.Empty(t, w.outcomeLines())

	rec := w.sent(id)
	assert.Nil(t, rec.Closure)
	assert.Equal(t, "T-1", rec.Created.TaskID)

	// An outcome for a line, which makes no task, is refused as well.
	out, err := w.on("alpha", "dev", "send", "analyst", "q")
	require.NoError(t, err)

	line := requestOf(t, out)
	w.sendOutcome(line, "analyst", "dev", mesh.TaskOutcome{TaskID: "T-1", Event: "done", Revision: 1, Gist: "a line"})

	assert.Empty(t, w.outcomeLines())
	assert.Nil(t, w.sent(line).Closure)
}

// TestTaskOutcomeForARoleMovedAwayIsUndelivered: dev asked from alpha and is placed on beta by the time the outcome comes: it
// is kept and shown as undelivered, and no line waits for dev on alpha.
func TestTaskOutcomeForARoleMovedAwayIsUndelivered(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)
	id := askedOfBeta(t, w)

	moved := linesCrew("%s", linesNodes, "  dev: {place: beta}\n  analyst: {place: beta}\n")
	name := strings.TrimPrefix(strings.SplitN(readFile(t, w.fileA), "\n", 2)[0], "name: ")
	require.NoError(t, os.WriteFile(w.fileA, []byte(strings.Replace(moved, "%s", name, 1)), 0o600))

	w.sendOutcome(id, "analyst", "dev", mesh.TaskOutcome{TaskID: "T-1", Event: "done", Revision: 1, Gist: "the table"})

	assert.Empty(t, w.outcomeLines())

	out, err := w.on("alpha", "", "message", "show", id)
	require.NoError(t, err)
	assert.Contains(t, out, "done reported by destination: beta T-1, revision 1, ")
	assert.Contains(t, out, "undelivered here: dev was not told: dev is placed on beta now")

	out, err = w.on("alpha", "", "message", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, " · task · done beta T-1 ")
	assert.Contains(t, out, "(undelivered here)")
}

// TestTaskOutcomeWrittenAndNotQueuedGoesOnTheNextBeat: a beat cut short after it wrote the revision and before it queued it
// leaves the record with it unqueued; the next beat queues that revision as it was written, not a new one.
func TestTaskOutcomeWrittenAndNotQueuedGoesOnTheNextBeat(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)
	askedOfBeta(t, w)

	_, err := w.on("beta", "", "task", "done", "T-1", "--note", "the table is in the sheet")
	require.NoError(t, err)

	w.under("beta", func(_ *meshing.Mesh, s *shift.Shift, store *remotereq.Store) {
		recs, _, err := store.Scan()
		require.NoError(t, err)
		require.Len(t, recs, 1)

		tk, ok := meshing.RequestTask(s.Tasks, recs[0])
		require.True(t, ok)

		event, of := meshing.OutcomeNow(tk, mesh.OutcomeClosure)
		require.Equal(t, "done", event)

		_, err = store.Report(recs[0], mesh.OutcomeClosure, remotereq.Outcome{Event: event, Revision: 1, Of: of, Gist: "as written",
			At: s.Now()}, s.Now())
		require.NoError(t, err)
	})

	w.tickBeta()
	w.tickBeta()

	got := w.outcomeLines()
	require.Len(t, got, 1, got)
	assert.True(t, strings.HasPrefix(got[0], "beta T-1 done: as written"), got[0])

	recs := w.records("beta")
	require.Len(t, recs, 1)
	assert.True(t, recs[0].Closure.Queued)
	assert.Equal(t, 1, recs[0].Closure.Revision)
}

// TestTaskOutcomeAfterAReopenSurvivesBothEndsKeep: a task closed, then reopened and kept open past the keep of either end,
// still brings its next closure back. beta holds the request's record while its task is in the ledger, whatever its state;
// alpha keeps the record CrewTaskKeep past its last word, closed or not, and then keeps it short in kept/: an outcome that
// comes after even that is checked against it, brings it back and is told.
func TestTaskOutcomeAfterAReopenSurvivesBothEndsKeep(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)
	id := askedOfBeta(t, w)

	_, err := w.on("beta", "", "task", "done", "T-1", "--note", "first close")
	require.NoError(t, err)
	w.tickBeta()
	require.Len(t, w.outcomeLines(), 1)

	_, err = w.on("beta", "", "task", "set", "T-1", "open")
	require.NoError(t, err)

	// 40 days on, no word in between: neither end lets the record go.
	later := time.Now().Add(40 * 24 * time.Hour)
	w.as("beta", func(file string) {
		c, err := crew.Load(file)
		require.NoError(t, err)

		n, err := meshing.RemoteRequests(c).Prune(later.Add(remotereq.Keep), meshing.HeldRequest(c))
		require.NoError(t, err)
		assert.Zero(t, n, "its task is in the ledger")
	})

	c, err := crew.Load(w.fileA)
	require.NoError(t, err)
	require.NoError(t, crewline.CrewLineStore(c).PruneOut(later, message.CrewLineKeep))

	_, err = w.on("beta", "", "task", "done", "T-1", "--note", "second close")
	require.NoError(t, err)
	w.tickBeta()

	got := w.outcomeLines()
	require.Len(t, got, 2, got)
	assert.True(t, strings.HasPrefix(got[1], "beta T-1 done: second close"), got[1])
	assert.Equal(t, 2, w.sent(id).Closure.Revision)

	// Past CrewTaskKeep alpha's record leaves out/ for kept/; the next closure is checked against it, brings it back, and dev
	// is told.
	pruneAlpha(t, w, id)

	_, err = w.on("beta", "", "task", "set", "T-1", "open")
	require.NoError(t, err)
	_, err = w.on("beta", "", "task", "drop", "T-1", "--note", "third close")
	require.NoError(t, err)
	w.tickBeta()

	got = w.outcomeLines()
	require.Len(t, got, 3, got)
	assert.True(t, strings.HasPrefix(got[2], "beta T-1 dropped: third close"), got[2])

	rec := w.sent(id)
	assert.Equal(t, 3, rec.Closure.Revision)
	assert.Equal(t, "dev", rec.FromRole)
	assert.Equal(t, "analyst", rec.ToRole)
	assert.Equal(t, "T-1", rec.Created.TaskID)

	out, err := w.on("alpha", "", "message", "show", id)
	require.NoError(t, err)
	assert.Contains(t, out, "dropped reported by destination: beta T-1, revision 3, ")
}

// pruneAlpha prunes alpha's crew line records past CrewTaskKeep: request id leaves out/ and is kept in kept/.
func pruneAlpha(t *testing.T, w *linesWorld, id string) {
	t.Helper()

	c, err := crew.Load(w.fileA)
	require.NoError(t, err)

	store := crewline.CrewLineStore(c)
	require.NoError(t, store.PruneOut(time.Now().Add(message.CrewTaskKeep+24*time.Hour), message.CrewLineKeep))

	_, err = store.LoadOut(id)
	require.ErrorIs(t, err, os.ErrNotExist)

	_, err = store.LoadKept(id)
	require.NoError(t, err)
}

// TestTaskOutcomeIsNeverItsOwnProof: a signed outcome from analyst on beta to dev, for a request alpha never sent, is dropped
// and logged: no record is made from it and dev is told nothing.
func TestTaskOutcomeIsNeverItsOwnProof(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)
	askedOfBeta(t, w)

	never, err := mesh.NewRequestID("alpha", time.Now())
	require.NoError(t, err)

	w.sendOutcome(never, "analyst", "dev", mesh.TaskOutcome{TaskID: "T-9", Event: "done", Revision: 1, Gist: "never asked"})

	assert.Empty(t, w.outcomeLines())

	c, err := crew.Load(w.fileA)
	require.NoError(t, err)

	_, err = crewline.CrewLineStore(c).LoadOut(never)
	require.ErrorIs(t, err, os.ErrNotExist)

	out, err := w.on("alpha", "", "log")
	require.NoError(t, err)
	assert.Contains(t, out, "task-outcome-unknown")
	assert.Contains(t, out, "for request "+never+": no record of it here")
}

// TestTaskOutcomeAfterPruningIsCheckedAgainstItsRequest: past alpha's keep, an outcome is still checked against the request:
// another task or other roles are refused, a replay or a stale revision changes nothing, and none of them brings the record
// back or tells dev.
func TestTaskOutcomeAfterPruningIsCheckedAgainstItsRequest(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)
	id := askedOfBeta(t, w)

	w.sendOutcome(id, "analyst", "dev", mesh.TaskOutcome{TaskID: "T-1", Event: "done", Revision: 2, Gist: "second"})
	require.Len(t, w.outcomeLines(), 1)

	pruneAlpha(t, w, id)

	w.sendOutcome(id, "analyst", "dev", mesh.TaskOutcome{TaskID: "T-9", Event: "done", Revision: 3, Gist: "another task"})
	w.sendOutcome(id, "dev", "analyst", mesh.TaskOutcome{TaskID: "T-1", Event: "done", Revision: 3, Gist: "roles turned"})
	w.sendOutcome(id, "analyst", "dev", mesh.TaskOutcome{TaskID: "T-1", Event: "done", Revision: 2, Gist: "second"})
	w.sendOutcome(id, "analyst", "dev", mesh.TaskOutcome{TaskID: "T-1", Event: "parked", Revision: 1, Gist: "stale"})

	assert.Len(t, w.outcomeLines(), 1)

	c, err := crew.Load(w.fileA)
	require.NoError(t, err)

	_, err = crewline.CrewLineStore(c).LoadOut(id)
	require.ErrorIs(t, err, os.ErrNotExist, "nothing newer, nothing back")
}

// TestTaskOutcomeAfterPruningForARoleMovedAwayIsUndelivered: past alpha's keep, dev is placed on beta by the time the next
// outcome comes: it is kept and shown as undelivered, and no line waits for dev on alpha.
func TestTaskOutcomeAfterPruningForARoleMovedAwayIsUndelivered(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)
	id := askedOfBeta(t, w)

	pruneAlpha(t, w, id)

	moved := linesCrew("%s", linesNodes, "  dev: {place: beta}\n  analyst: {place: beta}\n")
	name := strings.TrimPrefix(strings.SplitN(readFile(t, w.fileA), "\n", 2)[0], "name: ")
	require.NoError(t, os.WriteFile(w.fileA, []byte(strings.Replace(moved, "%s", name, 1)), 0o600))

	w.sendOutcome(id, "analyst", "dev", mesh.TaskOutcome{TaskID: "T-1", Event: "done", Revision: 1, Gist: "the table"})

	assert.Empty(t, w.outcomeLines())

	out, err := w.on("alpha", "", "message", "show", id)
	require.NoError(t, err)
	assert.Contains(t, out, "done reported by destination: beta T-1, revision 1, ")
	assert.Contains(t, out, "undelivered here: dev was not told: dev is placed on beta now")
}

// TestTaskOutcomeAfterPruningForARoleGoneIsUndelivered: past alpha's keep, dev is gone from the crew by the time the next
// outcome comes: it is kept and shown as undelivered.
func TestTaskOutcomeAfterPruningForARoleGoneIsUndelivered(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)
	id := askedOfBeta(t, w)

	pruneAlpha(t, w, id)

	gone := linesCrew("%s", linesNodes, "  analyst: {place: beta}\n")
	name := strings.TrimPrefix(strings.SplitN(readFile(t, w.fileA), "\n", 2)[0], "name: ")
	require.NoError(t, os.WriteFile(w.fileA, []byte(strings.Replace(gone, "%s", name, 1)), 0o600))

	w.sendOutcome(id, "analyst", "dev", mesh.TaskOutcome{TaskID: "T-1", Event: "done", Revision: 1, Gist: "the table"})

	out, err := w.on("alpha", "", "message", "show", id)
	require.NoError(t, err)
	assert.Contains(t, out, "done reported by destination: beta T-1, revision 1, ")
	assert.Contains(t, out, "undelivered here: dev was not told: dev is no role of this crew now")
}
