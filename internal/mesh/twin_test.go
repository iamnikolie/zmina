package mesh

import (
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// twinTarget is the taking side of a twin's stream in a test: it records every request it was given and answers as it is told.
type twinTarget struct {
	mu    sync.Mutex
	calls []TwinCall
	err   error
}

func (g *twinTarget) take(c TwinCall) (TwinResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.calls = append(g.calls, c)

	return TwinResult{Took: 1, Top: 7}, g.err
}

func (g *twinTarget) taken() []TwinCall {
	g.mu.Lock()
	defer g.mu.Unlock()

	return append([]TwinCall(nil), g.calls...)
}

// twinWorld is two nodes of a crew over pipes: worker sends its copy's entries, hub takes them into its twinTarget.
func twinWorld(t *testing.T) (owner, worker *Node, target *twinTarget, transport *boundPipes) {
	t.Helper()

	owner = newOwner(t, "owner")
	worker = enroll(t, owner, "worker")
	hub := enroll(t, owner, "hub")
	addPeer(t, worker, "hub")

	target = &twinTarget{}
	transport = &boundPipes{nodes: map[string]*Node{"hub": hub}, services: map[string]*TerminalServices{"hub": {Twin: target.take}}}

	return owner, worker, target, transport
}

func twinSend(entries []byte) TwinSend {
	return TwinSend{Crew: "acme", Role: "analyst", Entries: entries}
}

// Entries signed by the node of the session reach the service with that node's name, as they were; the sender gets the target's
// answer, verified.
func TestSendTwinReachesTheServiceWithTheSendersName(t *testing.T) {
	_, worker, target, transport := twinWorld(t)

	res, err := worker.SendTwin(putCtx(t), transport, "hub", twinSend([]byte(`[{"id":"a"}]`)))
	require.NoError(t, err)
	assert.Equal(t, TwinResult{Seq: 1, Took: 1, Top: 7}, res)

	calls := target.taken()
	require.Len(t, calls, 1)
	assert.Equal(t, TwinCall{Node: "worker", Crew: "acme", Role: "analyst", Entries: []byte(`[{"id":"a"}]`)}, calls[0])

	target.err = errors.New("worker is not a place of analyst")
	_, err = worker.SendTwin(putCtx(t), transport, "hub", twinSend([]byte(`[]`)))
	require.ErrorContains(t, err, "worker is not a place of analyst")
}

func signedTwin(key ed25519.PrivateKey, seq int64, entries []byte) func(c *conn) wire {
	return func(c *conn) wire {
		req := TwinRequest{Seq: seq, Crew: "acme", Role: "analyst", Entries: entries}
		req.Sig = ed25519.Sign(key, twinMessage(opTwinEntries, c.serverKey, c.challenge, req))

		return wire{Op: opTwinEntries, Twin: &req}
	}
}

// A request signed by another key, played again on the session, or over TwinMax is refused and reaches no service.
func TestTwinRefusals(t *testing.T) {
	_, worker, target, transport := twinWorld(t)

	_, other, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)

	body := []byte(`[{"id":"a"}]`)

	got := rawSpace(t, worker, transport, signedTwin(other, 1, body), signedTwin(worker.Key, 1, body), signedTwin(worker.Key, 1, body),
		signedTwin(worker.Key, 2, make([]byte, TwinMax+1)))
	require.Len(t, got, 4)

	assert.Contains(t, got[0].Err, "not signed by the node of this session")
	assert.Equal(t, opTwinResult, got[1].Op)
	assert.Contains(t, got[2].Err, "played again")
	assert.Contains(t, got[3].Err, "at most")
	assert.Len(t, target.taken(), 1)

	// The sending side refuses what is not plain, or too big, before it connects.
	dialed := false
	refuse := transportFunc(func(context.Context, Addr) (io.ReadWriteCloser, error) {
		dialed = true

		return nil, errors.New("unreachable")
	})

	_, err = worker.SendTwin(putCtx(t), refuse, "hub", TwinSend{Crew: "acme", Role: "dev#2", Entries: body})
	require.ErrorContains(t, err, "role")
	_, err = worker.SendTwin(putCtx(t), refuse, "hub", twinSend(nil))
	require.ErrorContains(t, err, "empty")
	assert.False(t, dialed)

	_, err = worker.twinAnswer(&conn{peer: Peer{Name: "old"}}, signedTwin(worker.Key, 1, body)(&conn{}), &TerminalServices{Twin: target.take})
	require.ErrorContains(t, err, "crew_sync")

	_, err = worker.twinAnswer(&conn{peer: Peer{Name: "new", CrewSync: true}}, signedTwin(worker.Key, 1, body)(&conn{}), &TerminalServices{})
	require.ErrorContains(t, err, "takes no twin's stream")
}

// A node that did not say crew_sync is sent nothing.
func TestSendTwinToANodeWithoutCrewSyncIsRefused(t *testing.T) {
	owner, worker, _, _ := twinWorld(t)
	old := enroll(t, owner, "old")
	addPeer(t, worker, "old")

	transport, sent := oldNode(t, old, nil)

	_, err := worker.SendTwin(putCtx(t), transport, "old", twinSend([]byte(`[]`)))
	require.ErrorContains(t, err, "old did not say crew_sync")
	assert.NotContains(t, sent(), opTwinEntries)
}

// A node of a zmina from before this op says unknown op: the sender says to update it.
func TestSendTwinToAnOlderNodeSaysUpdateIt(t *testing.T) {
	owner, worker, _, _ := twinWorld(t)
	old := enroll(t, owner, "old")

	transport, _ := oldNodeSigning(t, old, func(h *wire, nonce []byte) {
		h.CrewSync = true
		h.CrewSyncSig = ed25519.Sign(old.Key, crewSyncCapabilityMessage("server", nonce))
	})
	addPeer(t, worker, "old")

	_, err := worker.SendTwin(putCtx(t), transport, "old", twinSend([]byte(`[]`)))
	require.ErrorContains(t, err, "takes no twin's stream (twin/entries): update it")
}
