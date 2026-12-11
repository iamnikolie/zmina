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

	ss := n.Sync(putCtx(t), p, []Discovery{Book{n}}, (&inbox{}).deliver, "", 5*time.Second, 0, time.Now)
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
