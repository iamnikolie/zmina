package cmd

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/remotereq"
	"github.com/iamnikolie/zmina/internal/task"
)

// waitOn runs a command line on node as role over clk, as a command that waits is run: the real clock would sleep. A pause may
// run commands on either node (they put $ZMINA_ROLE back to the owner's hand when they end): the role is set again after.
func (w *linesWorld) waitOn(node, role string, clk *waitClock, args ...string) (string, string, error) {
	w.t.Helper()

	home, file := w.homeA, w.fileA
	if node == "beta" {
		home, file = w.homeB, w.fileB
	}

	w.t.Setenv("HOME", home)
	w.t.Setenv("ZMINA_ROLE", role)

	pause := clk.onPause

	clk.onPause = func(n int) {
		if pause != nil {
			pause(n)
		}

		w.t.Setenv("HOME", home)
		w.t.Setenv("ZMINA_ROLE", role)
	}

	var out, errb bytes.Buffer

	root := newRoot(&app{out: &out, err: &errb, clock: clk.clock()})
	root.SetArgs(append([]string{"--crew", file}, args...))
	err := root.ExecuteContext(context.Background())

	w.t.Setenv("HOME", w.homeA)
	w.t.Setenv("ZMINA_ROLE", "")

	return out.String(), errb.String(), err
}

// everyLookSyncs makes a wait ask the other node at each look, as a clock that spends no time would never let it.
func everyLookSyncs(t *testing.T) {
	t.Helper()

	keep := taskWaitSync
	taskWaitSync = 0

	t.Cleanup(func() { taskWaitSync = keep })
}

// answered is beta doing what it does after dev's request: its ticker makes T-1, analyst closes it as role with a result, its
// ticker reports the outcome. Run in a pause of the wait on alpha.
func (w *linesWorld) answered(summary, note string) {
	w.t.Helper()

	w.beat("beta")

	if summary != "" {
		_, err := w.on("beta", "analyst", "task", "result", "T-1", "--file", waitResultFile(w.t, summary, "read the sheet"))
		require.NoError(w.t, err)
	}

	args := []string{"task", "done", "T-1"}
	if note != "" {
		args = append(args, "--note", note)
	}

	_, err := w.on("beta", "analyst", args...)
	require.NoError(w.t, err)

	w.beat("beta")
}

// TestTaskNewWaitAcrossNodesPrintsTheAnswerOfATaskClosedOnTheOtherNode: dev on alpha asks analyst on beta and waits (by the role's
// name, or its copy there, analyst@beta). While the command sleeps, beta makes the task, analyst saves a result and closes it,
// beta reports it; the next look of the command asks beta and prints the result on alpha, exit 0, the answer alone on stdout.
func TestTaskNewWaitAcrossNodesPrintsTheAnswerOfATaskClosedOnTheOtherNode(t *testing.T) {
	for _, who := range []string{"analyst", "analyst@beta"} {
		t.Run(who, func(t *testing.T) {
			body := linesCrew("%s", linesNodes, linesRoles)
			w := newLinesWorld(t, body, body)

			everyLookSyncs(t)

			clk := newWaitClock()
			clk.onPause = func(n int) {
				if n == 1 {
					w.answered("The table has 12 rows.", "")
				}
			}

			out, errOut, err := w.waitOn("alpha", "dev", clk, "task", "new", who, "How", "many", "rows?", "--wait", "10m")
			require.NoError(t, err, errOut)

			assert.Equal(t, "summary:\nThe table has 12 rows.\n\ndone:\nread the sheet\n\nremaining:\nnone\n\nopen_questions:\nnone\n\n"+
				"artifacts:\nnone\n\nnext_step:\nnone\n", out)
			assert.Len(t, clk.pauses, 1, "the first look after the pause had it")
			assert.Equal(t, 1, strings.Count(errOut, "waiting up to 10m0s for analyst on beta to close the task (request "), errOut)
			assert.Regexp(t, `queued \S+: a task for analyst on beta`, errOut, "what the command says of the request goes to stderr")
			assert.Empty(t, w.tasks("alpha"), "nothing is made on alpha's own ledger")

			// The request was asked with a wait, and the answer is kept with the request, for a later read.
			recs := w.records("beta")
			require.Len(t, recs, 1)
			assert.Contains(t, string(recs[0].Payload), `"wait":true`)
			require.NotNil(t, recs[0].Closure)
			assert.Contains(t, recs[0].Closure.Answer, "The table has 12 rows.")

			shown, err := w.on("alpha", "", "lines", "receipts", "show", recs[0].ID)
			require.NoError(t, err)
			assert.Contains(t, shown, "done reported by destination: beta T-1, revision 1")
			assert.Contains(t, shown, "answer:\nsummary:\nThe table has 12 rows.\n")
		})
	}
}

// TestTaskNewWaitAcrossNodesPrintsTheNoteOfAClosureWithNoResult: a task closed on the other node with a note and no result
// answers with the note, and one dropped there says so on stderr.
func TestTaskNewWaitAcrossNodesPrintsTheNoteOfAClosureWithNoResult(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)

	everyLookSyncs(t)

	clk := newWaitClock()
	clk.onPause = func(n int) {
		w.beat("beta")

		_, err := w.on("beta", "", "task", "drop", "T-1", "--note", "that is not ours")
		require.NoError(t, err)

		w.beat("beta")
	}

	out, errOut, err := w.waitOn("alpha", "dev", clk, "task", "new", "analyst", "Who", "owns", "it?", "--wait", "10m")
	require.NoError(t, err, errOut)
	assert.Equal(t, "that is not ours\n", out)
	assert.Contains(t, errOut, "zmina: T-1 on beta was dropped, not done")
}

// TestTaskNewWaitAcrossNodesTimesOutWithTheTaskThere: beta made the task and nobody closes it: the wait runs out with 124, the
// task open on beta as asked, and the message names it there and where its answer will be kept.
func TestTaskNewWaitAcrossNodesTimesOutWithTheTaskThere(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)

	everyLookSyncs(t)

	clk := newWaitClock()
	clk.onPause = func(n int) {
		if n == 1 {
			w.beat("beta")
		}
	}

	out, errOut, err := w.waitOn("alpha", "dev", clk, "task", "new", "analyst", "How", "many", "rows?", "--wait", "20s")
	require.Error(t, err)
	assert.Equal(t, 124, exitCode(err))
	assert.Empty(t, out)

	id := taskRequestOf(t, errOut)
	assert.Contains(t, errOut, "no answer in 20s: analyst on beta: T-1 is still open; request "+id+" stays as it is; the answer is kept "+
		"here when the task closes: zmina lines receipts show "+id+" (zmina task show beta/T-1 --full reads it there)")

	got := w.tasks("beta")
	require.Len(t, got, 1)
	assert.Equal(t, task.Open, got[0].State, "the task is as it was filed")
}

// TestTaskNewWaitAcrossNodesSaysARefusalThere: beta refuses the request (a repository it does not hold); the wait ends with the
// reason, not with a timeout.
func TestTaskNewWaitAcrossNodesSaysARefusalThere(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)

	everyLookSyncs(t)

	clk := newWaitClock()
	clk.onPause = func(n int) { w.beat("beta") }

	out, _, err := w.waitOn("alpha", "dev", clk, "task", "new", "analyst", "--repo", "nope", "x", "--wait", "10m")
	require.Error(t, err)
	assert.Empty(t, out)
	assert.NotEqual(t, 124, exitCode(err))
	assert.ErrorContains(t, err, "analyst on beta refused the task, so none is made: no repository nope of crew acme on beta")
}

// TestTaskNewWaitAcrossNodesCutsAnAnswerThatIsTooLong: an answer past what one body holds comes as its head, cut between
// characters, with how much is left out and where the whole is; the body that carries it fits the mesh's.
func TestTaskNewWaitAcrossNodesCutsAnAnswerThatIsTooLong(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)

	everyLookSyncs(t)

	long := strings.Repeat("ж\n\"", 12000)

	clk := newWaitClock()
	clk.onPause = func(n int) {
		w.beat("beta")

		_, err := w.on("beta", "", "task", "done", "T-1", "--note", long)
		require.NoError(t, err)

		w.beat("beta")
	}

	out, errOut, err := w.waitOn("alpha", "dev", clk, "task", "new", "analyst", "Tell", "me", "all", "--wait", "10m")
	require.NoError(t, err, errOut)

	assert.True(t, strings.HasPrefix(out, "ж\n\"ж\n\""), "its head")
	assert.Regexp(t, `\n\[cut: \d+ more bytes; the whole one: zmina task show beta/T-1 --full\]\n$`, out)
	assert.Less(t, len(out), mesh.AnswerMax+1)

	recs := w.records("beta")
	require.Len(t, recs, 1)
	require.NotNil(t, recs[0].Closure)
	assert.LessOrEqual(t, len(recs[0].Closure.Answer), mesh.AnswerMax)
	assert.True(t, mesh.AnswerFits(mesh.TaskOutcome{TaskID: "T-1", Event: "done", Revision: 1, Answer: recs[0].Closure.Answer}))
}

// TestTaskAcrossWithoutWaitCarriesNoAnswer: a request asked without --wait says nothing of waiting, and its closure carries the
// gist alone, as before.
func TestTaskAcrossWithoutWaitCarriesNoAnswer(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)

	_, err := w.on("alpha", "dev", "task", "new", "analyst", "How", "many", "rows?")
	require.NoError(t, err)

	w.answered("The table has 12 rows.", "")

	recs := w.records("beta")
	require.Len(t, recs, 1)
	assert.NotContains(t, string(recs[0].Payload), "wait")
	require.NotNil(t, recs[0].Closure)
	assert.Empty(t, recs[0].Closure.Answer)
	assert.Equal(t, remotereq.Answered, recs[0].Step)

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	shown, err := w.on("alpha", "", "lines", "receipts", "show", recs[0].ID)
	require.NoError(t, err)
	assert.Contains(t, shown, "done reported by destination: beta T-1, revision 1")
	assert.NotContains(t, shown, "answer:")
}
