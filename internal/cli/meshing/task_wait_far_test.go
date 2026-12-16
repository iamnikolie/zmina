package meshing_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/meshing"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/remotereq"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// waitOn runs a command line on node as role over clk, as a command that waits is run: the real clock would sleep. A pause may
// run commands on either node (they put $ZMINA_ROLE back to the owner's hand when they end): the role is set again after.
func (w *linesWorld) waitOn(node, role string, clk *waitClock, args ...string) (string, string, error) {
	w.t.Helper()

	return w.waitOnApp(node, role, over(&cli.App{}), clk, args...)
}

// waitOnApp is waitOn over an app a test has set seams of (its transport).
func (w *linesWorld) waitOnApp(node, role string, a *meshing.Mesh, clk *waitClock, args ...string) (string, string, error) {
	w.t.Helper()

	home, file := w.homeA, w.fileA
	if node == "beta" {
		home, file = w.homeB, w.fileB
	}

	w.t.Setenv("HOME", home)
	w.t.Setenv("ZMINA_ROLE", role)

	pause := clk.OnPause

	clk.OnPause = func(n int) {
		if pause != nil {
			pause(n)
		}

		w.t.Setenv("HOME", home)
		w.t.Setenv("ZMINA_ROLE", role)
	}

	var out, errb bytes.Buffer

	a.Out, a.Err, a.Clock = &out, &errb, clk.Clock()

	root := newRoot(a)
	root.SetArgs(append([]string{"--crew", file}, args...))
	err := root.ExecuteContext(context.Background())

	w.t.Setenv("HOME", w.homeA)
	w.t.Setenv("ZMINA_ROLE", "")

	return out.String(), errb.String(), err
}

// everyLookSyncs makes a wait ask the other node at each look, as a clock that spends no time would never let it.
func everyLookSyncs(t *testing.T) {
	t.Helper()

	keep := cli.TaskWaitSync
	cli.TaskWaitSync = 0

	t.Cleanup(func() { cli.TaskWaitSync = keep })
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
			clk.OnPause = func(n int) {
				if n == 1 {
					w.answered("The table has 12 rows.", "")
				}
			}

			out, errOut, err := w.waitOn("alpha", "dev", clk, "task", "new", who, "How", "many", "rows?", "--wait", "10m")
			require.NoError(t, err, errOut)

			assert.Equal(t, "summary:\nThe table has 12 rows.\n\ndone:\nread the sheet\n\nremaining:\nnone\n\nopen_questions:\nnone\n\n"+
				"artifacts:\nnone\n\nnext_step:\nnone\n", out)
			assert.Len(t, clk.Pauses, 1, "the first look after the pause had it")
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
			assert.Contains(t, shown, "answer of that closure:\nsummary:\nThe table has 12 rows.\n")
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
	clk.OnPause = func(n int) {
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
	clk.OnPause = func(n int) {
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
		"here for a year after the task closes: zmina lines receipts show "+id+" (zmina task show beta/T-1 --full reads it there)")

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
	clk.OnPause = func(n int) { w.beat("beta") }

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
	clk.OnPause = func(n int) {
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
	assert.NotContains(t, shown, "answer of that closure")
}

// TestTaskNewWaitAcrossNodesLeavesTheTickersRoundItsOwn: the rounds a wait runs with the far node do not stamp the node's last
// sync, which paces the ticker's own round (every 50s, for every peer and crew of the node): the ticker's last round was ten
// minutes ago before the wait and is still that long ago after it, so the ticker's next beat syncs.
func TestTaskNewWaitAcrossNodesLeavesTheTickersRoundItsOwn(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)

	everyLookSyncs(t)

	me, err := mesh.Open(localnode.MeshDir())
	require.NoError(t, err)

	me.MarkSync()

	old := time.Now().Add(-10 * time.Minute)
	require.NoError(t, os.Chtimes(filepath.Join(localnode.MeshDir(), "synced"), old, old))

	clk := newWaitClock()
	clk.OnPause = func(n int) {
		if n == 2 {
			w.answered("The table has 12 rows.", "")
		}
	}

	out, errOut, err := w.waitOn("alpha", "dev", clk, "task", "new", "analyst", "How", "many", "rows?", "--wait", "10m")
	require.NoError(t, err, errOut)
	assert.Contains(t, out, "The table has 12 rows.")
	assert.Len(t, clk.Pauses, 2, "it did sync: the answer came with the wait's own round")

	assert.WithinDuration(t, old, me.LastSync(), time.Second, "the node's last sync is the ticker's, as it was")
	assert.Greater(t, time.Since(me.LastSync()), meshing.SyncEvery, "the ticker's round is still due")
}

// spyTransport is a mesh that reaches nobody and says which addresses were dialled.
type spyTransport struct {
	mu      sync.Mutex
	dialled []string
}

func (s *spyTransport) Dial(_ context.Context, a mesh.Addr) (io.ReadWriteCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.dialled = append(s.dialled, a.String())

	return nil, errors.New("no route")
}

func (s *spyTransport) addrs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	seen := map[string]bool{}

	for _, a := range s.dialled {
		seen[a] = true
	}

	return slices.Sorted(maps.Keys(seen))
}

// peers sets what alpha's address book says of the nodes: beta with the addresses given and the relays that reach it, gamma, a relay
// beta is reached through, with its own address.
func (w *linesWorld) peers(betaAddrs []mesh.Addr, through []string) {
	w.t.Helper()

	me, err := mesh.Open(localnode.MeshDir())
	require.NoError(w.t, err)

	require.NoError(w.t, me.UpdatePeers(func(ps []mesh.Peer) []mesh.Peer {
		var out []mesh.Peer

		for _, p := range ps {
			if p.Name != "beta" {
				out = append(out, p)
			}
		}

		return append(out, mesh.Peer{Name: "beta", Addrs: betaAddrs, Through: through},
			mesh.Peer{Name: "gamma", Addrs: []mesh.Addr{{Cmd: "gamma-cmd"}}, Relay: true})
	}))
}

// TestTaskNewWaitAcrossNodesReachesAFarNodeOnlyThroughARelay: beta has no address of its own here, only gamma, a relay that carries
// for it: the wait's rounds are rounds with the peers that have one, never none (a round limited to beta would skip it and move
// nothing), the first at once, since the hand-over reached nobody. When they keep failing the wait says so once, with why, and it
// ends as a wait that ran out.
func TestTaskNewWaitAcrossNodesReachesAFarNodeOnlyThroughARelay(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)

	everyLookSyncs(t)
	w.peers(nil, []string{"gamma"})

	spy := &spyTransport{}
	clk := newWaitClock()

	_, errOut, err := w.waitOnApp("alpha", "dev", over(&cli.App{PushTransport: spy}), clk, "task", "new", "analyst", "How", "many?", "--wait", "1m")
	require.Error(t, err)
	assert.Equal(t, 124, exitCode(err))

	assert.Equal(t, []string{"gamma-cmd"}, spy.addrs(), "the relay was asked, by a round the wait made")
	assert.Equal(t, 1, strings.Count(errOut, "the rounds with beta keep failing (gamma: no route)"), errOut)
}

// TestTaskNewWaitAcrossNodesAsksOnlyTheFarNodeItHasAnAddressFor: with an address for beta the wait's round is a session with beta
// and with no other peer.
func TestTaskNewWaitAcrossNodesAsksOnlyTheFarNodeItHasAnAddressFor(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)

	everyLookSyncs(t)
	w.peers([]mesh.Addr{{Cmd: "beta-cmd"}}, nil)

	spy := &spyTransport{}
	clk := newWaitClock()

	_, errOut, err := w.waitOnApp("alpha", "dev", over(&cli.App{PushTransport: spy}), clk, "task", "new", "analyst", "How", "many?", "--wait", "1m")
	require.Error(t, err)
	assert.Equal(t, 124, exitCode(err))
	assert.Equal(t, []string{"beta-cmd"}, spy.addrs())
	assert.Equal(t, 1, strings.Count(errOut, "the rounds with beta keep failing (beta: no route)"), errOut)
}

// TestTaskNewWaitAcrossNodesSendsTheClosureWhateverItsGistIs: a gist full of what JSON writes longer (a quote is two bytes, a < six)
// and an answer that has to be cut: the body is sized with the gist it carries, so the closure is queued and comes, with the
// answer cut to fit.
func TestTaskNewWaitAcrossNodesSendsTheClosureWhateverItsGistIs(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)

	everyLookSyncs(t)

	heavy := strings.Repeat(`<"`, 6000)

	clk := newWaitClock()
	clk.OnPause = func(n int) {
		if n == 1 {
			w.answered("", heavy)
		}
	}

	out, errOut, err := w.waitOn("alpha", "dev", clk, "task", "new", "analyst", "Tell", "me", "all", "--wait", "10m")
	require.NoError(t, err, errOut)
	assert.True(t, strings.HasPrefix(out, `<"<"<"`), "its head")
	assert.Regexp(t, `\n\[cut: \d+ more bytes; the whole one: zmina task show beta/T-1 --full\]\n$`, out)

	recs := w.records("beta")
	require.Len(t, recs, 1)
	require.NotNil(t, recs[0].Closure)
	assert.True(t, recs[0].Closure.Queued)
	assert.True(t, mesh.AnswerFits(mesh.TaskOutcome{TaskID: "T-1", Event: "done", Revision: 1, Gist: recs[0].Closure.Gist,
		Answer: recs[0].Closure.Answer}), "with the gist it carries")
}

// TestClipAnswerSizesTheBodyWithTheGistItCarries: an answer that fits beside a plain gist is cut when the gist is what JSON writes
// six times as long; when not even the line that says where the rest is fits, the closure goes with no answer.
func TestClipAnswerSizesTheBodyWithTheGistItCarries(t *testing.T) {
	cut := func(left int) string { return "\n[cut: " + strconv.Itoa(left) + "]" }
	full := strings.Repeat("a", mesh.AnswerMax-100)

	plain := mesh.TaskOutcome{TaskID: "T-1", Event: "done", Revision: 1, Gist: strings.Repeat("g", mesh.GistMax)}
	assert.Equal(t, full, meshing.ClipAnswer(full, plain, cut), "whole beside a plain gist")

	heavy := mesh.TaskOutcome{TaskID: "T-1", Event: "done", Revision: 1, Gist: strings.Repeat("<", mesh.GistMax)}
	got := meshing.ClipAnswer(strings.Repeat(`"`, mesh.AnswerMax), heavy, cut)
	assert.Contains(t, got, "\n[cut: ")
	heavy.Answer = got
	assert.True(t, mesh.AnswerFits(heavy))

	huge := mesh.TaskOutcome{TaskID: "T-1", Event: "done", Revision: 1, Gist: strings.Repeat("<", 4000)}
	assert.Empty(t, meshing.ClipAnswer(full, huge, cut), "no answer rather than a closure that does not go")
}
