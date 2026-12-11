package mesh

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const hopMove = "mv-0123456789ab"

// hopTarget is the taking side of a hop in a test: it records every step it was given and answers as it is told.
type hopTarget struct {
	mu    sync.Mutex
	calls []HopCall
	data  []byte
	err   error
}

func (g *hopTarget) hop(c HopCall) ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.calls = append(g.calls, c)

	return g.data, g.err
}

func (g *hopTarget) taken() []HopCall {
	g.mu.Lock()
	defer g.mu.Unlock()

	return append([]HopCall(nil), g.calls...)
}

// hopWorld is two nodes of a crew over pipes: worker is the node a role leaves and sends the steps, hub takes them into its hopTarget.
func hopWorld(t *testing.T) (owner, worker *Node, target *hopTarget, transport *boundPipes) {
	t.Helper()

	owner = newOwner(t, "owner")
	worker = enroll(t, owner, "worker")
	hub := enroll(t, owner, "hub")
	addPeer(t, worker, "hub")

	target = &hopTarget{data: []byte(`{"state":"taken"}`)}
	transport = &boundPipes{nodes: map[string]*Node{"hub": hub}, services: map[string]*TerminalServices{"hub": {RoleHop: target.hop}}}

	return owner, worker, target, transport
}

func takeSend(payload []byte) HopSend {
	return HopSend{Crew: "acme", Role: "dev", Action: "take", Move: hopMove, Payload: payload}
}

// A take signed by the node of the session reaches the service with that node's name and the bundle as it was; the node that sent it
// gets the target's answer, verified. A poll and a cancel reach it the same way, carrying nothing.
func TestRoleHopReachesTheServiceWithTheSendersName(t *testing.T) {
	_, worker, target, transport := hopWorld(t)

	bundle := bytes.Repeat([]byte("work\x00\xff"), 1000)

	got, err := worker.RoleHop(putCtx(t), transport, "hub", takeSend(bundle))
	require.NoError(t, err)
	assert.JSONEq(t, `{"state":"taken"}`, string(got))

	_, err = worker.RoleHop(putCtx(t), transport, "hub", HopSend{Crew: "acme", Role: "dev", Action: "poll", Move: hopMove})
	require.NoError(t, err)
	_, err = worker.RoleHop(putCtx(t), transport, "hub", HopSend{Crew: "acme", Role: "dev", Action: "cancel", Move: hopMove})
	require.NoError(t, err)

	calls := target.taken()
	require.Len(t, calls, 3)
	assert.Equal(t, HopCall{Node: "worker", Crew: "acme", Role: "dev", Action: "take", Move: hopMove, Payload: bundle}, calls[0])
	assert.Equal(t, HopCall{Node: "worker", Crew: "acme", Role: "dev", Action: "poll", Move: hopMove}, calls[1])
	assert.Equal(t, "cancel", calls[2].Action)
}

// A step the target's service refuses is an error that names the node and says what the service said; one it answers over
// RoleTakeMax is refused by the mesh, and neither ends the session with a signed answer.
func TestRoleHopServiceRefusalAndOversizedAnswer(t *testing.T) {
	_, worker, target, transport := hopWorld(t)

	target.err = errors.New("worker is not a place of dev")
	_, err := worker.RoleHop(putCtx(t), transport, "hub", takeSend([]byte("a bundle")))
	require.ErrorContains(t, err, "hub: peer: worker is not a place of dev")

	target.err = nil
	target.data = make([]byte, RoleTakeMax+1)
	_, err = worker.RoleHop(putCtx(t), transport, "hub", takeSend([]byte("a bundle")))
	require.ErrorContains(t, err, "the answer is")
	require.ErrorContains(t, err, "at most")
}

// signedHop is a take at seq, signed by key for the session's node.
func signedHop(key ed25519.PrivateKey, seq int64, payload []byte) func(c *conn) wire {
	return func(c *conn) wire {
		req := HopRequest{Seq: seq, Crew: "acme", Role: "dev", Action: "take", Move: hopMove, Payload: payload}
		req.Sig = ed25519.Sign(key, hopMessage(opRoleHop, c.serverKey, c.challenge, req))

		return wire{Op: opRoleHop, Hop: &req}
	}
}

// A step signed by another key than the session's node, or played again on the session, is refused and reaches no service; the
// session goes on.
func TestRoleHopRefusals(t *testing.T) {
	_, worker, target, transport := hopWorld(t)

	_, other, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)

	bundle := []byte("a bundle")

	got := rawSpace(t, worker, transport, signedHop(other, 1, bundle), signedHop(worker.Key, 1, bundle), signedHop(worker.Key, 1, bundle),
		signedHop(worker.Key, 2, bundle))
	require.Len(t, got, 4)

	assert.Equal(t, "err", got[0].Op)
	assert.Contains(t, got[0].Err, "not signed by the node of this session")
	assert.Equal(t, opRoleHopResult, got[1].Op)
	assert.Equal(t, "err", got[2].Op)
	assert.Contains(t, got[2].Err, "played again")
	assert.Equal(t, opRoleHopResult, got[3].Op)
	assert.Len(t, target.taken(), 2, "only the steps taken reach the service")
}

// A bundle over RoleTakeMax is refused for its size, whoever signed it: the size is judged before the signature is looked at, so a
// step too big to be taken costs the node no verification.
func TestRoleHopOversizedPayloadIsRefusedBeforeItsSignature(t *testing.T) {
	_, worker, target, transport := hopWorld(t)

	_, other, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)

	big := make([]byte, RoleTakeMax+1)

	got := rawSpace(t, worker, transport, signedHop(other, 1, big), signedHop(worker.Key, 1, big), signedHop(worker.Key, 2, big[:RoleTakeMax]))
	require.Len(t, got, 3)

	for _, w := range got[:2] {
		assert.Equal(t, "err", w.Op)
		assert.Contains(t, w.Err, "at most")
		assert.NotContains(t, w.Err, "not signed", "a bad signature on a bundle too big is told as its size")
	}

	assert.Equal(t, opRoleHopResult, got[2].Op, "a bundle of exactly RoleTakeMax is taken")
	require.Len(t, target.taken(), 1)
	assert.Len(t, target.taken()[0].Payload, RoleTakeMax)
}

// The signature covers the node it is for, the session's challenge and every field: a step altered or sent elsewhere is no step.
func TestRoleHopMessageBindsTheNodeAndTheStep(t *testing.T) {
	_, key, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)

	pub := key.Public().(ed25519.PublicKey)
	server, _, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	other, _, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)

	ch := []byte("challenge")
	req := HopRequest{Seq: 1, Crew: "acme", Role: "dev", Action: "take", Move: hopMove, Payload: []byte("x")}
	req.Sig = ed25519.Sign(key, hopMessage(opRoleHop, server, ch, req))

	assert.True(t, ed25519.Verify(pub, hopMessage(opRoleHop, server, ch, req), req.Sig))
	assert.False(t, ed25519.Verify(pub, hopMessage(opRoleHop, other, ch, req), req.Sig), "another node")
	assert.False(t, ed25519.Verify(pub, hopMessage(opRoleHop, server, []byte("other"), req), req.Sig), "another session")
	assert.False(t, ed25519.Verify(pub, hopMessage("role/take", server, ch, req), req.Sig), "another op")

	for name, alter := range map[string]func(*HopRequest){
		"seq":     func(r *HopRequest) { r.Seq = 2 },
		"crew":    func(r *HopRequest) { r.Crew = "beta" },
		"role":    func(r *HopRequest) { r.Role = "ops" },
		"action":  func(r *HopRequest) { r.Action = "cancel" },
		"move":    func(r *HopRequest) { r.Move = "mv-ba9876543210" },
		"payload": func(r *HopRequest) { r.Payload = []byte("y") },
	} {
		altered := req
		alter(&altered)
		assert.False(t, ed25519.Verify(pub, hopMessage(opRoleHop, server, ch, altered), req.Sig), name)
	}
}

// A node whose caller did not say crew_sync takes no hop, nor does one with no service for it; a step with no body is refused.
func TestRoleHopServerRefusesWithoutCrewSyncOrService(t *testing.T) {
	_, worker, target, _ := hopWorld(t)
	w := signedHop(worker.Key, 1, []byte("a bundle"))(&conn{})
	svc := &TerminalServices{RoleHop: target.hop}

	_, _, err := worker.hopAnswer(&conn{peer: Peer{Name: "old"}}, w, svc)
	require.ErrorContains(t, err, "crew_sync")

	_, _, err = worker.hopAnswer(&conn{peer: Peer{Name: "new", CrewSync: true}}, w, &TerminalServices{})
	require.ErrorContains(t, err, "takes no hop")

	_, _, err = worker.hopAnswer(&conn{peer: Peer{Name: "new", CrewSync: true}}, w, nil)
	require.ErrorContains(t, err, "takes no hop")

	_, _, err = worker.hopAnswer(&conn{peer: Peer{Name: "new", CrewSync: true}}, wire{Op: opRoleHop}, svc)
	require.ErrorContains(t, err, "carries one")
	assert.Empty(t, target.taken())
}

// A step whose names, action or id are not plain is refused by the mesh, signed or not: the service never sees it.
func TestRoleHopRefusesWhatIsNotPlainBeforeTheService(t *testing.T) {
	_, worker, target, transport := hopWorld(t)

	badMove := func(c *conn) wire {
		req := HopRequest{Seq: 1, Crew: "acme", Role: "dev", Action: "take", Move: "../etc", Payload: []byte("x")}
		req.Sig = ed25519.Sign(worker.Key, hopMessage(opRoleHop, c.serverKey, c.challenge, req))

		return wire{Op: opRoleHop, Hop: &req}
	}

	got := rawSpace(t, worker, transport, badMove)
	require.Len(t, got, 1)
	assert.Equal(t, "err", got[0].Op)
	assert.Contains(t, got[0].Err, "move")
	assert.Empty(t, target.taken())

	// The sending side says the same before it connects.
	dialed := false
	refuse := transportFunc(func(context.Context, Addr) (io.ReadWriteCloser, error) {
		dialed = true

		return nil, errors.New("unreachable")
	})

	bad := takeSend([]byte("x"))
	bad.Action = "commit"
	_, err := worker.RoleHop(putCtx(t), refuse, "hub", bad)
	require.ErrorContains(t, err, "action")
	_, err = worker.RoleHop(putCtx(t), refuse, "hub", takeSend(make([]byte, RoleTakeMax+1)))
	require.ErrorContains(t, err, "at most")
	assert.False(t, dialed)
}

// A node of a zmina from before this op says unknown op: the sender says to update it.
func TestRoleHopToAnOlderNodeSaysUpdateIt(t *testing.T) {
	owner, worker, _, _ := hopWorld(t)
	old := enroll(t, owner, "old")

	transport, sent := oldNodeSigning(t, old, func(h *wire, nonce []byte) {
		h.CrewSync = true
		h.CrewSyncSig = ed25519.Sign(old.Key, crewSyncCapabilityMessage("server", nonce))
	})
	addPeer(t, worker, "old")

	_, err := worker.RoleHop(putCtx(t), transport, "old", takeSend([]byte("a bundle")))
	require.ErrorContains(t, err, "takes no hop (role/hop): update it")
	assert.Equal(t, []string{opRoleHop}, sent())
}

// A node that did not say crew_sync is sent nothing.
func TestRoleHopToANodeWithoutCrewSyncIsRefused(t *testing.T) {
	owner, worker, _, _ := hopWorld(t)
	old := enroll(t, owner, "old")
	addPeer(t, worker, "old")

	transport, sent := oldNode(t, old, nil)

	_, err := worker.RoleHop(putCtx(t), transport, "old", takeSend([]byte("a bundle")))
	require.ErrorContains(t, err, "old did not say crew_sync")
	require.ErrorContains(t, err, "update it")
	assert.NotContains(t, sent(), opRoleHop, "no step left this node")
}

// The answer is the target's own, signed for this session and the step it answers: a relay cannot change it, take its signature off,
// sign it with another key, or send one of another session. A relay's answer over RoleTakeMax is refused for its size.
func TestRoleHopAnswerIsSigned(t *testing.T) {
	onResult := func(fn func(w *wire)) func(op string, line []byte) []byte {
		return func(op string, line []byte) []byte {
			if op != opRoleHopResult {
				return line
			}

			return edit(line, fn)
		}
	}

	for name, tamper := range map[string]func(op string, line []byte) []byte{
		"changed the answer":     onResult(func(w *wire) { w.Data = []byte(`{"state":"done"}`) }),
		"took the signature off": onResult(func(w *wire) { w.ResultSig = nil }),
		"signed it with another key": onResult(func(w *wire) {
			_, other, _ := ed25519.GenerateKey(nil)
			w.ResultSig = ed25519.Sign(other, []byte("x"))
		}),
	} {
		t.Run(name, func(t *testing.T) {
			_, worker, target, transport := hopWorld(t)

			_, err := worker.RoleHop(putCtx(t), answerTamper{inner: transport, change: tamper}, "hub", takeSend([]byte("a bundle")))
			require.ErrorContains(t, err, "not signed by it for this session")
			assert.Len(t, target.taken(), 1, "the node took the step; only its answer was lost")
		})
	}

	t.Run("an answer over the cap", func(t *testing.T) {
		_, worker, _, transport := hopWorld(t)

		tamper := onResult(func(w *wire) { w.Data = make([]byte, RoleTakeMax+1) })

		_, err := worker.RoleHop(putCtx(t), answerTamper{inner: transport, change: tamper}, "hub", takeSend([]byte("a bundle")))
		require.ErrorContains(t, err, "its answer is")
		assert.NotContains(t, err.Error(), "not signed by it")
	})

	t.Run("an answer of another session", func(t *testing.T) {
		_, worker, _, transport := hopWorld(t)

		var (
			mu    sync.Mutex
			first []byte
		)

		replay := answerTamper{inner: transport, change: func(op string, line []byte) []byte {
			mu.Lock()
			defer mu.Unlock()

			if op != opRoleHopResult {
				return line
			}

			if first == nil {
				first = append([]byte(nil), line...)

				return line
			}

			return first
		}}

		_, err := worker.RoleHop(putCtx(t), replay, "hub", takeSend([]byte("a bundle")))
		require.NoError(t, err)

		_, err = worker.RoleHop(putCtx(t), replay, "hub", takeSend([]byte("a bundle")))
		require.ErrorContains(t, err, "not signed by it for this session")
	})
}

// CheckHopCall refuses what is no name, no action, no id or no size: the service never sees a path where a name goes, a take with no
// work, or a poll that carries a body.
func TestCheckHopCall(t *testing.T) {
	ok := HopCall{Crew: "acme", Role: "dev", Action: "take", Move: hopMove, Payload: []byte("x")}
	require.NoError(t, CheckHopCall(ok), "Node is empty on the sending side")

	for _, action := range []string{"poll", "cancel"} {
		require.NoError(t, CheckHopCall(HopCall{Node: "worker", Crew: "acme", Role: "dev", Action: action, Move: hopMove}))
	}

	require.NoError(t, CheckHopCall(HopCall{Crew: "acme", Role: "dev", Action: "take", Move: hopMove, Payload: make([]byte, RoleTakeMax)}))

	for name, c := range map[string]struct {
		alter func(*HopCall)
		says  string
	}{
		"crew path":        {func(c *HopCall) { c.Crew = "../x" }, "crew"},
		"role copy":        {func(c *HopCall) { c.Role = "dev#2" }, "role"},
		"action unknown":   {func(c *HopCall) { c.Action = "commit" }, "action"},
		"action empty":     {func(c *HopCall) { c.Action = "" }, "action"},
		"move path":        {func(c *HopCall) { c.Move = "../mv-0123456789ab" }, "move"},
		"move short":       {func(c *HopCall) { c.Move = "mv-123" }, "move"},
		"move empty":       {func(c *HopCall) { c.Move = "" }, "move"},
		"payload big":      {func(c *HopCall) { c.Payload = make([]byte, RoleTakeMax+1) }, "at most"},
		"take empty":       {func(c *HopCall) { c.Payload = nil }, "carries the work"},
		"poll with body":   {func(c *HopCall) { c.Action = "poll" }, "carries nothing"},
		"cancel with body": {func(c *HopCall) { c.Action = "cancel" }, "carries nothing"},
	} {
		call := ok
		c.alter(&call)
		assert.ErrorContains(t, CheckHopCall(call), c.says, name)
	}

	// A name that is no plain text is not echoed as it came.
	err := CheckHopCall(HopCall{Crew: "ac\x1b[31mme", Role: "dev", Action: "take", Move: hopMove, Payload: []byte("x")})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "\x1b")
}
