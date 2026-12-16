package mesh

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// hubPipes reaches the hub over a pipe, as a laptop's ssh reaches a server: the hub serves the session with its services and
// delivers what it is handed to its inbox. Nothing reaches the laptop: the hub has no address for it.
type hubPipes struct {
	hub      *Node
	services *TerminalServices
	inbox    *inbox
}

func (p *hubPipes) Dial(ctx context.Context, a Addr) (io.ReadWriteCloser, error) {
	if a.Cmd != p.hub.Name {
		return nil, errors.New("unreachable")
	}

	left, right := net.Pipe()
	stop := context.AfterFunc(ctx, func() { _ = left.Close() })

	go func() {
		defer stop()
		defer func() { _ = right.Close() }()

		_ = p.hub.ServeTerminals(ctx, right, p.inbox.deliver, time.Now, p.services, nil)
	}()

	return left, nil
}

// callWorld is a hub, a laptop that calls it and that it has no address of, and the laptop's answers: it takes a conversation (its
// chunks counted) and the steps of a hop.
func callWorld(t *testing.T) (hub, laptop *Node, p *hubPipes, target *hopTarget, chunks *[]int64) {
	t.Helper()

	owner := newOwner(t, "owner")
	hub = enroll(t, owner, "hub")
	laptop = enroll(t, owner, "laptop")
	addPeer(t, laptop, "hub")

	target = &hopTarget{data: []byte(`{"state":"taken"}`)}

	var (
		mu  sync.Mutex
		got []int64
	)

	laptop.Answer = &TerminalServices{RoleHop: target.hop, Transcript: func(c TranscriptCall) (TranscriptResult, error) {
		mu.Lock()
		defer mu.Unlock()

		got = append(got, c.Offset)
		have := c.Offset + int64(len(c.Data))

		return TranscriptResult{Have: have, Placed: have == c.Size, Path: "/placed"}, nil
	}}

	p = &hubPipes{hub: hub, services: &TerminalServices{}, inbox: &inbox{}}

	return hub, laptop, p, target, &got
}

func syncIn(t *testing.T, n *Node, p *hubPipes) Session {
	t.Helper()

	// Give the session the same budget as putCtx. A large transcript can
	// take more than five seconds to cross the pipe under the race detector.
	ss := n.Sync(putCtx(t), p, []Discovery{Book{n}}, (&inbox{}).deliver, "", time.Minute, 0, time.Now)
	require.Len(t, ss, 1)

	return ss[0]
}

// A node with no address is reached by live calls only while it calls in: the hub keeps them, and when the laptop's sync round asks,
// they run over the laptop's own stream, each a whole session the laptop authenticates, many chunks and several sessions in a row.
// The sync goes on after them as it always does.
func TestALiveCallReachesANodeWithNoAddressWhileItCallsIn(t *testing.T) {
	hub, laptop, p, target, chunks := callWorld(t)

	// The first session meets the laptop: from then on the hub knows it, with no address.
	assert.True(t, hub.Reaches(Exec{}, "laptop"), "a node not known yet is tried")
	require.NoError(t, syncIn(t, laptop, p).Err)
	assert.False(t, hub.Reaches(Exec{}, "laptop"), "no address, no relay: only while it calls in")

	_, err := hub.RoleHop(putCtx(t), Exec{}, "laptop", HopSend{Crew: "acme", Role: "dev", Action: "poll", Move: hopMove})
	require.ErrorIs(t, err, ErrNoRoute)
	require.ErrorIs(t, err, ErrNotSent)

	conversation := bytes.Repeat([]byte("{\"line\":\"x\"}\n"), (9<<20)/13)

	var (
		ran      bool
		sent     TranscriptResult
		taken    []byte
		reached  bool
		sendErr  error
		takenErr error
	)

	p.services.CallsFor = func(peer string) func(context.Context, Transport) {
		if peer != "laptop" || ran {
			return nil
		}

		return func(ctx context.Context, tr Transport) {
			ran = true
			reached = hub.Reaches(tr, "laptop")
			sent, sendErr = hub.SendTranscript(ctx, tr, "laptop", TranscriptSend{Crew: "acme", Role: "dev", Session: trSession,
				Transfer: "tr-0123456789ab", Data: conversation})
			taken, takenErr = hub.RoleHop(ctx, tr, "laptop", takeSend([]byte("the bundle")))
		}
	}

	// A line the hub holds for the laptop goes in the same session, after the calls.
	tell(t, hub, "ops", "laptop/ops", "after the hop")

	s := syncIn(t, laptop, p)
	require.NoError(t, s.Err)
	assert.Equal(t, 1, s.In, "the sync went on after the call-back")

	require.True(t, ran)
	assert.True(t, reached)
	require.NoError(t, sendErr)
	assert.True(t, sent.Placed)
	assert.Len(t, *chunks, 3, "a conversation of 9 MiB in chunks of 4")
	require.NoError(t, takenErr)
	assert.JSONEq(t, `{"state":"taken"}`, string(taken))

	calls := target.taken()
	require.Len(t, calls, 1)
	assert.Equal(t, "hub", calls[0].Node, "the laptop proved who the take came from")
	assert.Equal(t, []byte("the bundle"), calls[0].Payload)

	// Nothing waits any more: the next round is an ordinary one.
	require.NoError(t, syncIn(t, laptop, p).Err)
	assert.Len(t, target.taken(), 1)
}

// A node that sets no answers asks for nothing, and the hub's calls wait: its sync is the one it always was.
func TestANodeWithoutAnswersIsNotCalledBack(t *testing.T) {
	hub, laptop, p, target, _ := callWorld(t)
	laptop.Answer = nil

	asked := false
	p.services.CallsFor = func(string) func(context.Context, Transport) {
		asked = true

		return func(ctx context.Context, tr Transport) {
			_, _ = hub.RoleHop(ctx, tr, "laptop", takeSend([]byte("x")))
		}
	}

	tell(t, hub, "ops", "laptop/ops", "a line")

	s := syncIn(t, laptop, p)
	require.NoError(t, s.Err)
	assert.Equal(t, 1, s.In)
	assert.False(t, asked)
	assert.Empty(t, target.taken())
}

// The stream of a call-back that breaks ends the work's context before its calls fail, so the work can tell a node that went from a
// node that refused; a later call-in goes on.
func TestACallBackCutShortEndsTheWorksContext(t *testing.T) {
	hub, laptop, p, _, _ := callWorld(t)

	require.NoError(t, syncIn(t, laptop, p).Err)

	var once bool

	ended := make(chan error, 1)

	p.services.CallsFor = func(string) func(context.Context, Transport) {
		if once {
			return nil
		}

		once = true

		return func(ctx context.Context, tr Transport) {
			rw, err := hub.route(ctx, tr, "laptop", nil)
			require.NoError(t, err)

			// The laptop's side goes: its sync's context ends.
			cb := tr.(*callBack)
			_ = cb.mux.c.enc.Encode(wire{Op: "not/a/call"})

			<-ctx.Done()

			_, err = rw.Write([]byte("hello\n"))
			if err == nil {
				err = errors.New("a session of a stream that is gone took a write")
			}

			ended <- errors.Join(ctx.Err(), err)
		}
	}

	s := syncIn(t, laptop, p)
	require.Error(t, s.Err)

	select {
	case err := <-ended:
		assert.ErrorIs(t, err, context.Canceled)
		assert.NotContains(t, err.Error(), "took a write")
	case <-time.After(5 * time.Second):
		t.Fatal("the work's context did not end with the call-back")
	}

	require.NoError(t, syncIn(t, laptop, p).Err, "the next call-in is an ordinary one")
}

// A session on a call-back is answered only for the node that was called: another certified node that got onto the stream opens none.
func TestASessionOnACallBackComesOnlyFromTheNodeCalled(t *testing.T) {
	owner := newOwner(t, "owner")
	laptop := enroll(t, owner, "laptop")
	other := enroll(t, owner, "other")

	left, right := net.Pipe()

	go func() {
		defer func() { _ = right.Close() }()

		_ = laptop.serve(context.Background(), right, (&inbox{}).deliver, time.Now, &TerminalServices{}, nil, "hub")
	}()

	defer func() { _ = left.Close() }()

	_, err := other.open(newConn(left), "laptop", time.Now)
	require.ErrorContains(t, err, "comes from it, not from other")
}

// rawCallIn opens a session to the hub as the laptop, by hand, and asks for its call-back: the test then plays the laptop's side
// frame by frame. served is what the hub's session returned.
func rawCallIn(t *testing.T, hub, laptop *Node, services *TerminalServices) (c *conn, served chan error) {
	t.Helper()

	left, right := net.Pipe()
	served = make(chan error, 1)

	go func() {
		defer func() { _ = right.Close() }()

		served <- hub.ServeTerminals(context.Background(), right, (&inbox{}).deliver, time.Now, services, nil)
	}()

	t.Cleanup(func() { _ = left.Close() })

	c = newConn(left)
	_, err := laptop.open(c, "hub", time.Now)
	require.NoError(t, err)
	require.NoError(t, c.send(wire{Op: opCallBack, Wait: 5}))

	w, err := c.expectOneOf(opCallNone, opCallReady)
	require.NoError(t, err)
	require.Equal(t, opCallReady, w.Op)

	return c, served
}

func waitServed(t *testing.T, served chan error) error {
	t.Helper()

	select {
	case err := <-served:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("the hub's session did not end")

		return nil
	}
}

// Observe the exact instant work can resume, without relying on the scheduler.
func TestCallBackPublishesReadErrorBeforeCancellation(t *testing.T) {
	m := &callMux{c: newConn(new(bytes.Buffer))}
	done := make(chan error, 1)
	var canceled bool
	m.read(func() {
		canceled = true
		select {
		case err := <-done:
			assert.ErrorIs(t, err, io.EOF)
		default:
			t.Error("work woke before the reader published its error")
		}
	}, done)
	assert.True(t, canceled)
	assert.ErrorIs(t, m.failed, io.EOF)
}

// The node that calls in only answers: a call/open (or any frame but data, close and end) from it ends the call-back, the work's
// context first, and the session.
func TestACallBackRefusesASessionOpenedByTheNodeThatCalledIn(t *testing.T) {
	hub, laptop, _, _, _ := callWorld(t)

	ctxEnded := make(chan error, 1)
	services := &TerminalServices{CallsFor: func(string) func(context.Context, Transport) {
		return func(ctx context.Context, _ Transport) {
			<-ctx.Done()
			ctxEnded <- ctx.Err()
		}
	}}

	c, served := rawCallIn(t, hub, laptop, services)
	require.NoError(t, c.send(wire{Op: opCallOpen, Call: 1}))

	assert.ErrorIs(t, <-ctxEnded, context.Canceled)

	err := waitServed(t, served)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `a call-back carries "call/open"`)
}

// The node called opens at most callsMax sessions on one call-back; the node that calls in refuses a session opened again under a
// number it saw, or past callsMax, and ends the call-back.
func TestACallBackOpensAtMostCallsMaxSessionsEachOnce(t *testing.T) {
	hub, laptop, p, _, _ := callWorld(t)
	require.NoError(t, syncIn(t, laptop, p).Err)

	var (
		opened  int
		overErr error
	)

	p.services.CallsFor = func(string) func(context.Context, Transport) {
		if opened > 0 {
			return nil
		}

		return func(ctx context.Context, tr Transport) {
			for range callsMax {
				rw, err := hub.route(ctx, tr, "laptop", nil)
				if err != nil {
					return
				}

				opened++
				_ = rw.Close()
			}

			_, overErr = hub.route(ctx, tr, "laptop", nil)
		}
	}

	require.NoError(t, syncIn(t, laptop, p).Err)
	assert.Equal(t, callsMax, opened)
	require.Error(t, overErr)
	assert.Contains(t, overErr.Error(), "at most")

	for _, c := range []struct {
		name string
		ids  []int
	}{{"a number seen", []int{1, 1}}, {"past callsMax", []int{callsMax + 1}}} {
		t.Run(c.name, func(t *testing.T) {
			p.services.CallsFor = func(string) func(context.Context, Transport) {
				return func(ctx context.Context, tr Transport) {
					m := tr.(*callBack).mux
					for _, id := range c.ids {
						_ = m.send(wire{Op: opCallOpen, Call: id})
					}

					<-ctx.Done()
				}
			}

			s := syncIn(t, laptop, p)
			require.Error(t, s.Err)
			assert.Contains(t, s.Err.Error(), "opened session")
		})
	}
}

// A caller that never says call/end, once the work is done, is not waited for past callEndWait: the hub's session ends.
func TestACallBackWhoseCallerNeverEndsIsNotWaitedFor(t *testing.T) {
	hub, laptop, _, _, _ := callWorld(t)
	hub.callEndWait = 50 * time.Millisecond

	services := &TerminalServices{CallsFor: func(string) func(context.Context, Transport) {
		return func(context.Context, Transport) {}
	}}

	c, served := rawCallIn(t, hub, laptop, services)

	w, err := c.expectOneOf(opCallEnd)
	require.NoError(t, err)
	require.Equal(t, opCallEnd, w.Op)

	err = waitServed(t, served)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "did not end within")
}

// The work runs for the time the caller asked for, within the caller's session, and never past callBackMax.
func TestACallBackHasTheTimeTheCallerGivesIt(t *testing.T) {
	now := time.Now()

	assert.Equal(t, callBackMin, callBackBudget(now, time.Time{}), "one round: the least")
	assert.Equal(t, 35*time.Second, callBackBudget(now, now.Add(40*time.Second)), "a held session: up to a few seconds before its end")
	assert.Equal(t, callBackMax, callBackBudget(now, now.Add(10*time.Minute)))
	assert.Equal(t, callBackMax, callBackGrant(3600), "a caller asks no more than the most")
	assert.Equal(t, callBackMin, callBackGrant(0))

	hub, laptop, _, _, _ := callWorld(t)

	deadline := make(chan time.Time, 1)
	services := &TerminalServices{CallsFor: func(string) func(context.Context, Transport) {
		return func(ctx context.Context, _ Transport) {
			d, _ := ctx.Deadline()
			deadline <- d
		}
	}}

	start := time.Now()
	c, served := rawCallIn(t, hub, laptop, services)

	_, err := c.expectOneOf(opCallEnd)
	require.NoError(t, err)
	require.NoError(t, c.send(wire{Op: opCallEnd}))
	require.NoError(t, c.send(wire{Op: "bye"}))
	require.NoError(t, waitServed(t, served))

	assert.WithinDuration(t, start.Add(5*time.Second), <-deadline, time.Second, "the five seconds the caller asked for")
}

// A session of a call-back that is sent more than it reads ends, what it held dropped.
func TestACallBackSessionHoldsABoundedBuffer(t *testing.T) {
	p := newCallPipe()
	p.put(bytes.Repeat([]byte("x"), callBufMax))
	p.put([]byte("one byte more"))

	_, err := p.Read(make([]byte, 10))
	require.ErrorIs(t, err, errCallFull)
}

// The round before the call-back moves the lines between the two nodes even when the call-back is cut short.
func TestTheSyncRoundGoesBeforeTheCallBack(t *testing.T) {
	hub, laptop, p, _, _ := callWorld(t)
	require.NoError(t, syncIn(t, laptop, p).Err)

	tell(t, hub, "ops", "laptop/ops", "while a hop is on its way")

	p.services.CallsFor = func(string) func(context.Context, Transport) {
		return func(ctx context.Context, tr Transport) {
			_ = tr.(*callBack).mux.send(wire{Op: "not/a/call"})
			<-ctx.Done()
		}
	}

	box := &inbox{}
	ss := laptop.Sync(putCtx(t), p, []Discovery{Book{laptop}}, box.deliver, "", 5*time.Second, 0, time.Now)
	require.Len(t, ss, 1)
	require.Error(t, ss[0].Err, "the call-back was cut")
	assert.Equal(t, 1, ss[0].In)
	assert.Len(t, box.list(), 1)
}
