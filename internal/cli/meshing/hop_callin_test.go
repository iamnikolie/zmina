package meshing_test

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/cmd"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/meshing"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/move"
	"github.com/iamnikolie/zmina/internal/shift"
)

// noAddress makes beta a node alpha has no address of, as a laptop that reaches a server by ssh on its own sync rounds: alpha's book
// keeps it, met, with no address to dial; callBack is whether its zmina said call_back in its last session.
func (w *moveWorld) noAddress(callBack bool) {
	w.t.Helper()

	require.NoError(w.t, w.nodes["alpha"].UpdatePeers(func(ps []mesh.Peer) []mesh.Peer {
		for i := range ps {
			if ps[i].Name == "beta" {
				ps[i].Addrs, ps[i].CallBack = nil, callBack
			}
		}

		return ps
	}))
}

func nopDeliver(string, string, string, string, time.Time) error { return nil }

// callIn is beta's sync round with alpha, as its ticker runs it: beta calls, alpha serves the session, and the live calls alpha keeps
// for beta run over beta's own stream, each answered by beta's services under beta's home. It returns once both sides are done.
func (w *moveWorld) callIn() {
	w.t.Helper()

	require.NoError(w.t, w.callInCut(false))
}

// callInCut is callIn; cut, when set, breaks beta's stream off as the first chunk of a conversation reaches it (a laptop closed
// mid-way), and the error is beta's session's.
func (w *moveWorld) callInCut(cut bool) error {
	w.t.Helper()

	left, right := net.Pipe()
	alpha := meshing.OverFault(cmd.Wire(&cli.App{Out: io.Discard, Err: io.Discard}), w.hook)
	served := make(chan struct{})

	go func() {
		defer close(served)
		defer func() { _ = right.Close() }()

		_ = w.nodes["alpha"].ServeTerminals(context.Background(), right, nopDeliver, time.Now, &mesh.TerminalServices{
			CallsFor: func(peer string) func(context.Context, mesh.Transport) {
				var work func(context.Context, mesh.Transport)

				w.as("alpha", func() { work = alpha.CallsFor(peer) })

				if work == nil {
					return nil
				}

				return func(ctx context.Context, t mesh.Transport) { w.as("alpha", func() { work(ctx, t) }) }
			},
		}, nil)
	}()

	pa := w.peerApp()
	beta := w.nodes["beta"]
	beta.Answer = &mesh.TerminalServices{
		Transcript: func(c mesh.TranscriptCall) (res mesh.TranscriptResult, err error) {
			if cut {
				cut = false
				_ = left.Close()

				return res, errors.New("the laptop was closed")
			}

			w.as("beta", func() { res, err = pa.Local(pa.App).Transcript(c) })

			return
		},
		RoleHop: func(c mesh.HopCall) (data []byte, err error) {
			w.as("beta", func() { data, err = pa.LocalRoleHop(c) })

			return
		},
		Twin: func(c mesh.TwinCall) (res mesh.TwinResult, err error) {
			w.as("beta", func() { res, err = pa.LocalTwin(c) })

			return
		},
	}

	_, _, _, err := beta.Hold(left, "alpha", nopDeliver, time.Now, time.Time{})
	_ = left.Close()

	<-served

	return err
}

// untilWaits takes the hop id on, as alpha's beats would, until it says it waits for beta to call in.
func (w *moveWorld) untilWaits(id string) string {
	w.t.Helper()

	var last string

	for range 20 {
		out, err := w.hop("roam", "beta", "--resume", id)
		require.NoError(w.t, err, out)

		if last = out; strings.Contains(out, "waits for beta to call in") {
			return out
		}
	}

	w.t.Fatalf("hop %s does not wait for beta: %s", id, last)

	return last
}

// byCallIn takes the hop id on to its end the way it goes to a node with no address: alpha's beat, then beta's call-in, again, until
// no hop is open on alpha. A beat's error is only one the test expects.
func (w *moveWorld) byCallIn(id string) {
	w.t.Helper()

	open := func() (open bool) {
		w.as("alpha", func() {
			_, asked, _ := move.OpenHopAsk(mustCrew(w.t, w.file("alpha")).Layout(), "roam")
			open = asked || w.journal("alpha", "roam")
		})

		return open
	}

	for range 20 {
		if !open() {
			return
		}

		// A beat fails only for the crash itself, or while it waits for beta's word on a take.
		if out, err := w.hop("roam", "beta", "--resume", id); err != nil {
			assert.True(w.t, errors.Is(err, errCrash) || strings.Contains(err.Error(), "the process died here") ||
				strings.Contains(err.Error(), "is asked whether it took the role when it calls in next") ||
				strings.Contains(err.Error(), "is taking it"), "%s: %v", out, err)
		}

		if !open() {
			return
		}

		w.callIn()
	}

	w.t.Fatalf("hop %s did not end", id)
}

func (w *moveWorld) waits(id string) time.Time {
	w.t.Helper()

	var at time.Time

	w.as("alpha", func() {
		j, open, err := move.Open(mustCrew(w.t, w.file("alpha")).Layout(), "roam")
		require.NoError(w.t, err)
		require.True(w.t, open)
		require.Equal(w.t, id, j.ID)

		at = j.Hop.Waits
	})

	return at
}

// A hop to a node alpha has no address of does not fail: it waits, said where the owner looks, until beta calls in for its sync; then
// it goes over beta's own stream, and beta holds the role on its conversation.
func TestHopToANodeWithNoAddressGoesWhenItCallsIn(t *testing.T) {
	w := hopWorld(t)
	w.noAddress(true)

	out, err := w.hop("roam", "beta")
	require.NoError(t, err, out)

	id := w.idOf(out)

	last := w.untilWaits(id)
	assert.Contains(t, last, "beta has no address, so the hop goes on at its next sync with alpha")
	assert.False(t, w.waits(id).IsZero())
	assert.False(t, w.up("alpha", "roam"))

	ls, err := w.on("alpha", "ls")
	require.NoError(t, err)
	assert.Contains(t, ls, "hopping to beta: waits for beta to call in")

	doctor, _ := w.on("alpha", "doctor")
	assert.Contains(t, doctor, "roam is hopping to beta ("+id)
	assert.Contains(t, doctor, "waits for beta to call in")

	// Another beat while it waits changes nothing and says nothing new.
	again, err := w.hop("roam", "beta", "--resume", id)
	require.NoError(t, err, again)
	assert.NotContains(t, again, "called off")
	assert.True(t, w.journal("alpha", "roam"))

	w.callIn()

	w.hopEnd(true)
	assert.Equal(t, id, w.holder("alpha", "roam").Hop)
	assert.Contains(t, w.screen("beta", "roam"), "--resume "+transcriptSID)
	assert.False(t, w.up("alpha", "roam"))

	// The next call-in finds nothing waiting.
	w.callIn()
	w.hopEnd(true)
}

// A hop that waits for beta to call in is called off by its id, as any hop whose take was not sent: the role stays, and a later call-in
// takes nothing.
func TestHopWaitingForACallInIsCalledOff(t *testing.T) {
	w := hopWorld(t)
	w.noAddress(true)

	out, err := w.hop("roam", "beta")
	require.NoError(t, err, out)

	id := w.idOf(out)
	w.untilWaits(id)

	out, err = w.hop("roam", "beta", "--abort", id)
	require.NoError(t, err, out)
	assert.Contains(t, out, "called off")

	w.hopEnd(false)

	w.callIn()
	w.hopEnd(false)
}

// A node that does not call in for meshing.HopCallInWait is off or asleep: the hop is called off with that said, and the role goes on here.
func TestHopWaitingTooLongForACallInIsCalledOff(t *testing.T) {
	w := hopWorld(t)
	w.noAddress(true)

	out, err := w.on("alpha", "task", "new", "roam", "Compare the two offers")
	require.NoError(t, err, out)
	w.as("alpha", func() { withRole(t, w.file("alpha"), "roam", func(rs *shift.RoleState) { rs.Inbox = nil }) })

	out, err = w.hop("roam", "beta")
	require.NoError(t, err, out)

	id := w.idOf(out)
	w.untilWaits(id)

	w.as("alpha", func() {
		layout := mustCrew(t, w.file("alpha")).Layout()
		j, _, err := move.Open(layout, "roam")
		require.NoError(t, err)

		j.Hop.Waits = time.Now().Add(-meshing.HopCallInWait - time.Minute)
		require.NoError(t, move.Save(layout, j))
	})

	out, err = w.hop("roam", "beta", "--resume", id)
	require.NoError(t, err, out)
	assert.Contains(t, out, "called off: beta did not call in for 31m")
	assert.Contains(t, out, "it stays on alpha")

	w.hopEnd(false)

	a, b := w.activeRoamTasks()
	assert.Equal(t, 1, a, "the task is open again here")
	assert.Equal(t, 0, b)
	assert.True(t, w.up("alpha", "roam"), "up again on its task")
}

// A node with no address whose zmina does not call in is never reached: the hop is refused when it is asked, before anything is parked.
func TestHopToANodeThatNeverCallsInIsRefused(t *testing.T) {
	w := hopWorld(t)
	w.noAddress(false)

	out, err := w.hop("roam", "beta")
	require.Error(t, err, out)
	assert.Contains(t, err.Error(), "beta has no address and no relay, and its zmina does not call in")
	assert.False(t, w.journal("alpha", "roam"))
}

// A process that dies at any step of a hop that goes by beta's call-in, on either node, leaves it to be taken on by the next beat and
// call-in: the hop ends, there or back here, never with the role or its task on both nodes or on neither.
func TestHopByCallInCrashAtEachStepThenResume(t *testing.T) {
	for _, phase := range []string{"hop-begun", "hop-placed", "hop-taking", "hop-taken-git", "hop-taken-import", "hop-started", "hop-taken-flip",
		"hop-flip"} {
		t.Run(phase, func(t *testing.T) {
			w := hopWorld(t)
			w.noAddress(true)

			out, err := w.on("alpha", "task", "new", "roam", "Compare the two offers")
			require.NoError(t, err, out)
			w.as("alpha", func() { withRole(t, w.file("alpha"), "roam", func(rs *shift.RoleState) { rs.Inbox = nil }) })

			w.crash(phase)

			out, err = w.hop("roam", "beta")
			require.NoError(t, err, out)

			w.byCallIn(w.idOf(out))
			require.True(t, w.fired, "the crash at "+phase+" fired")

			went := w.holder("alpha", "roam").Node == "beta"
			w.hopEnd(went)

			a, b := w.activeRoamTasks()
			assert.Equal(t, 1, a+b, "the task is active on one node: alpha %d, beta %d", a, b)

			if went {
				assert.Equal(t, 1, b)
			}
		})
	}
}

// A hop to a node alpha has an address of goes as it always went, by alpha's beats: a call-in from that node carries none of it, and
// it never waits for one.
func TestHopToANodeWithAnAddressIsNotKeptForACallIn(t *testing.T) {
	w := hopWorld(t)
	w.crash("hop-placed")

	out, err := w.hop("roam", "beta")
	require.NoError(t, err, out)

	id := w.idOf(out)

	for i := 0; i < 20 && !w.fired; i++ {
		out, _ = w.hop("roam", "beta", "--resume", id)
		assert.NotContains(t, out, "waits for beta")
	}

	require.True(t, w.fired)
	require.True(t, w.journal("alpha", "roam"), "open, ready, its conversation placed on beta")

	w.as("alpha", func() { assert.Nil(t, (over(&cli.App{Out: io.Discard, Err: io.Discard})).CallsFor("beta")) })

	last := w.resumeToEnd(id)
	assert.Contains(t, last, "went to beta")
	assert.NotContains(t, last, "waits")
	w.hopEnd(true)
}

// A take sent to beta whose answer was lost waits for beta's word with no time limit: half an hour without a call-in does not call it
// off (beta may have taken the role), --abort without --force is refused, and the wait is said. beta's next call-in settles it.
func TestHopWaitingForTheWordOnASentTakeIsNeverGivenUp(t *testing.T) {
	w := hopWorld(t)
	w.noAddress(true)

	out, err := w.hop("roam", "beta")
	require.NoError(t, err, out)

	id := w.idOf(out)
	w.untilWaits(id)

	w.as("alpha", func() {
		layout := mustCrew(t, w.file("alpha")).Layout()
		j, _, err := move.Open(layout, "roam")
		require.NoError(t, err)

		j.Hop.TakeSent, j.Hop.Waits = true, time.Now().Add(-meshing.HopCallInWait-time.Hour)
		require.NoError(t, move.Save(layout, j))
	})

	out, err = w.hop("roam", "beta", "--resume", id)
	require.Error(t, err, out)
	assert.Contains(t, err.Error(), "beta has no address, and is asked whether it took the role when it calls in next")
	assert.True(t, w.journal("alpha", "roam"), "not given up")
	assert.Equal(t, "alpha", w.holder("alpha", "roam").Node)

	_, err = w.hop("roam", "beta", "--abort", id)
	require.Error(t, err, "no abort without beta's word")
	assert.True(t, w.journal("alpha", "roam"))

	ls, err := w.on("alpha", "ls")
	require.NoError(t, err)
	assert.Contains(t, ls, "waits for beta to call in and say whether it took the role")

	// beta took nothing of it: its word calls the hop off.
	w.callIn()
	w.hopEnd(false)
}

// A call-in cut short while the conversation goes keeps the hop: the next beat waits on without saying it begins to wait again, the
// wait counted from that call-in, and the next call-in takes the hop to its end.
func TestHopCutShortInACallInGoesOnAtTheNext(t *testing.T) {
	w := hopWorld(t)
	w.noAddress(true)

	out, err := w.hop("roam", "beta")
	require.NoError(t, err, out)

	id := w.idOf(out)
	w.untilWaits(id)

	first := w.waits(id)

	time.Sleep(10 * time.Millisecond)
	require.Error(t, w.callInCut(true), "beta's stream broke off")
	assert.True(t, w.journal("alpha", "roam"), "kept for the next call-in")
	assert.True(t, w.waits(id).After(first), "the wait counts from the call-in")

	again, err := w.hop("roam", "beta", "--resume", id)
	require.NoError(t, err, again)
	assert.NotContains(t, again, "waits for beta to call in:", "the wait is not begun again")
	assert.NotContains(t, again, "called off")

	w.callIn()
	w.hopEnd(true)
	assert.Contains(t, w.screen("beta", "roam"), "--resume "+transcriptSID)
}
