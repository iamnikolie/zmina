package mesh

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// orgCall is one call of the target's org service.
type orgCall struct {
	org     string
	payload []byte
	by      string
}

// orgService is a target that records every push of a declaration and answers it with res.
type orgService struct {
	mu   sync.Mutex
	puts []orgCall
	res  OrgPutResult
	err  error
}

func (o *orgService) services() *TerminalServices {
	return &TerminalServices{
		OrgPut: func(org string, payload []byte, by string) (OrgPutResult, error) {
			o.mu.Lock()
			o.puts = append(o.puts, orgCall{org, payload, by})
			o.mu.Unlock()

			return o.res, o.err
		},
	}
}

func (o *orgService) calls() []orgCall {
	o.mu.Lock()
	defer o.mu.Unlock()

	return append([]orgCall(nil), o.puts...)
}

func orgWorld(t *testing.T) (owner, worker *Node, svc *orgService, transport *boundPipes) {
	t.Helper()

	owner = newOwner(t, "owner")
	worker = enroll(t, owner, "worker")
	addPeer(t, owner, "worker")
	svc = &orgService{res: OrgPutResult{Status: OrgPutDone, Rev: 2, Was: 1, Line: "declaration kept"}}
	transport = &boundPipes{nodes: map[string]*Node{"worker": worker}, services: map[string]*TerminalServices{"worker": svc.services()}}

	return owner, worker, svc, transport
}

var someDecl = []byte(`{"v": 1, "name": "acme"}`)

// A push reaches the target's service with the organization, the declaration and who sent it, bound to the target, and what the
// target says comes back.
func TestOrgPutReachesTheTargetBoundToIt(t *testing.T) {
	owner, _, svc, transport := orgWorld(t)

	res, err := owner.OrgPut(putCtx(t), transport, "worker", TerminalRequest{Org: "acme", Payload: someDecl})
	require.NoError(t, err)
	assert.Equal(t, OrgPutResult{Status: OrgPutDone, Rev: 2, Was: 1, Line: "declaration kept"}, res)
	assert.Equal(t, []orgCall{{org: "acme", payload: someDecl, by: "mesh owner"}}, svc.calls())

	frame := transport.tap("worker").terminalFrame("org/put")
	require.NotNil(t, frame)
	assert.Equal(t, "worker", frame.To, "the push names the node it is for")
	assert.Equal(t, owner.Cert.Key, ed25519.PublicKey(frame.From), "and the node that sends it")
	assert.NotZero(t, frame.NotAfter, "and the time it is good until")
}

func TestOrgPutErrorOfTheTargetIsTheError(t *testing.T) {
	owner, _, svc, transport := orgWorld(t)
	svc.err = errors.New("organization acme rev 2 is not signed by this node's owner")

	_, err := owner.OrgPut(putCtx(t), transport, "worker", TerminalRequest{Org: "acme", Payload: someDecl})
	require.ErrorContains(t, err, "is not signed by this node's owner")
}

// rawOrgPut signs a push of a declaration the way sign says and sends it on a fresh session with the worker, returning the
// worker's first reply.
func rawOrgPut(t *testing.T, owner *Node, transport Transport, sign func(key ed25519.PrivateKey, c *conn, req *TerminalRequest)) wire {
	t.Helper()

	rw, c, err := owner.terminalConnect(putCtx(t), transport, "worker")
	require.NoError(t, err)

	defer func() { _ = rw.Close() }()

	key, err := readKey(filepath.Join(owner.Dir, "owner.key"))
	require.NoError(t, err)

	req := TerminalRequest{Org: "acme", Payload: someDecl, To: "worker", From: owner.Cert.Key, NotAfter: time.Now().Add(requestLife).Unix()}
	sign(key, c, &req)
	require.NoError(t, c.send(wire{Op: "org/put", Terminal: &req}))

	var w wire
	require.NoError(t, c.dec.Decode(&w))

	return w
}

func signOrgBound(key ed25519.PrivateKey, c *conn, req *TerminalRequest) {
	req.Sig = ed25519.Sign(key, terminalMessageV2("org/put", c.serverKey, c.challenge, *req))
}

// The refusals: each is an err frame, and the service sees nothing. Only the owner's request, bound to this node, sent by the node
// that it names, in time, with the declaration and the name it signed, is served.
func TestOrgPutRefusals(t *testing.T) {
	owner, _, svc, transport := orgWorld(t)
	_, other, _ := ed25519.GenerateKey(nil)

	for name, c := range map[string]struct {
		sign func(key ed25519.PrivateKey, c *conn, req *TerminalRequest)
		says string
	}{
		"unsigned": {func(key ed25519.PrivateKey, c *conn, req *TerminalRequest) {}, "requires the owner's signature"},
		"signed by a role's key, not the owner's": {func(key ed25519.PrivateKey, c *conn, req *TerminalRequest) {
			signOrgBound(other, c, req)
		}, "requires the owner's signature"},
		"the old form": {func(key ed25519.PrivateKey, c *conn, req *TerminalRequest) {
			req.Sig = ed25519.Sign(key, terminalMessage("org/put", c.challenge, *req))
		}, "takes only an owner request bound to this node"},
		"another node's name": {func(key ed25519.PrivateKey, c *conn, req *TerminalRequest) {
			req.To = "other"
			signOrgBound(key, c, req)
		}, `this request is for node "other"`},
		"a crew push's signature": {func(key ed25519.PrivateKey, c *conn, req *TerminalRequest) {
			req.Sig = ed25519.Sign(key, terminalMessageV2("crew/put", c.serverKey, c.challenge, *req))
		}, "requires the owner's signature"},
		"the declaration altered after signing": {func(key ed25519.PrivateKey, c *conn, req *TerminalRequest) {
			signOrgBound(key, c, req)
			req.Payload = []byte(`{"v": 1, "name": "acme", "rev": 9}`)
		}, "requires the owner's signature"},
		"the organization altered after signing": {func(key ed25519.PrivateKey, c *conn, req *TerminalRequest) {
			signOrgBound(key, c, req)
			req.Org = "other"
		}, "requires the owner's signature"},
		"signed for another sender": {func(key ed25519.PrivateKey, c *conn, req *TerminalRequest) {
			req.From = other.Public().(ed25519.PublicKey)
			signOrgBound(key, c, req)
		}, "signed for a session of another node"},
		"no time": {func(key ed25519.PrivateKey, c *conn, req *TerminalRequest) {
			req.NotAfter = 0
			signOrgBound(key, c, req)
		}, "names no time"},
		"out of date": {func(key ed25519.PrivateKey, c *conn, req *TerminalRequest) {
			req.NotAfter = time.Now().Add(-time.Hour).Unix()
			signOrgBound(key, c, req)
		}, "out of date"},
		"a path for a name": {func(key ed25519.PrivateKey, c *conn, req *TerminalRequest) {
			req.Org = "../acme"
			signOrgBound(key, c, req)
		}, "an organization's name, no path"},
		"empty": {func(key ed25519.PrivateKey, c *conn, req *TerminalRequest) {
			req.Payload = nil
			signOrgBound(key, c, req)
		}, "this one is empty"},
		"over the cap": {func(key ed25519.PrivateKey, c *conn, req *TerminalRequest) {
			req.Payload = make([]byte, OrgDeclMax+1)
			signOrgBound(key, c, req)
		}, "a node takes at most"},
	} {
		t.Run(name, func(t *testing.T) {
			w := rawOrgPut(t, owner, transport, c.sign)
			assert.Equal(t, "err", w.Op)
			assert.Contains(t, w.Err, c.says)
		})
	}

	assert.Empty(t, svc.calls())
}

// What the owner signed once is of no use in another session.
func TestOrgPutReplayInAnotherSessionIsRefused(t *testing.T) {
	owner, _, svc, transport := orgWorld(t)

	_, err := owner.OrgPut(putCtx(t), transport, "worker", TerminalRequest{Org: "acme", Payload: someDecl})
	require.NoError(t, err)

	captured := transport.tap("worker").terminalFrame("org/put")
	require.NotNil(t, captured)

	rw, c, err := owner.terminalConnect(putCtx(t), transport, "worker")
	require.NoError(t, err)

	defer func() { _ = rw.Close() }()

	require.NoError(t, c.send(wire{Op: "org/put", Terminal: captured}))

	var w wire
	require.NoError(t, c.dec.Decode(&w))
	assert.Equal(t, "err", w.Op)
	assert.Contains(t, w.Err, "requires the owner's signature")
	assert.Len(t, svc.calls(), 1, "the target did not do it twice")
}

// A node with no service for it says so; a node that is not the owner cannot sign a push at all.
func TestOrgPutWithNoServiceOrNoOwnerKey(t *testing.T) {
	owner, worker, _, transport := orgWorld(t)

	transport.services["worker"] = &TerminalServices{}

	_, err := owner.OrgPut(putCtx(t), transport, "worker", TerminalRequest{Org: "acme", Payload: someDecl})
	require.ErrorContains(t, err, "org push unavailable")

	other := enroll(t, owner, "other")
	addPeer(t, other, "worker")

	transport = &boundPipes{nodes: map[string]*Node{"worker": worker}, services: map[string]*TerminalServices{"worker": (&orgService{}).services()}}

	_, err = other.OrgPut(putCtx(t), transport, "worker", TerminalRequest{Org: "acme", Payload: someDecl})
	require.ErrorContains(t, err, "owner node")
}

// A node of a zmina from before org push says no org_v1 and is never sent the op; one that says it without its proof is refused.
func TestOrgPutToAnOlderNode(t *testing.T) {
	owner := newOwner(t, "owner")
	old := enroll(t, owner, "old")
	addPeer(t, owner, "old")

	transport, sent := oldNode(t, old, func(h *wire) { h.CrewSync, h.CrewSyncSig = true, nil })

	_, err := owner.OrgPut(putCtx(t), transport, "old", TerminalRequest{Org: "acme", Payload: someDecl})
	require.ErrorContains(t, err, "unauthenticated crew_sync")
	assert.Empty(t, sent())

	transport, sent = oldNode(t, old, nil)

	_, err = owner.OrgPut(putCtx(t), transport, "old", TerminalRequest{Org: "acme", Payload: someDecl})
	require.ErrorContains(t, err, "old did not say org_v1")
	assert.Empty(t, sent(), "not a frame of the push left this node")

	transport, sent = oldNode(t, old, func(h *wire) { h.OrgV1 = true })

	_, err = owner.OrgPut(putCtx(t), transport, "old", TerminalRequest{Org: "acme", Payload: someDecl})
	require.ErrorContains(t, err, "unauthenticated org_v1")
	assert.Empty(t, sent())

	_, err = owner.OrgPut(putCtx(t), transport, "old", TerminalRequest{Org: "acme"})
	require.ErrorContains(t, err, "a declaration to push is 1 to")
}

// org_v1 is signed with the revs told, over the other side's nonce, both ways: a rev changed on the way, or the word without its
// proof, ends the session; each side keeps what the other told.
func TestOrgV1CarriesTheRevsBothWays(t *testing.T) {
	owner, worker, _, _ := orgWorld(t)
	owner.Orgs = func() []OrgRev { return []OrgRev{{Name: "acme", Rev: 3}} }
	worker.Orgs = func() []OrgRev { return []OrgRev{{Name: "acme", Rev: 2}, {Name: "beta-org", Rev: 1}} }

	net1 := &pipes{nodes: map[string]*Node{"worker": worker}, inboxes: map[string]*inbox{"worker": {}}, down: map[string]bool{}}

	ss := owner.Sync(context.Background(), net1, []Discovery{Book{Node: owner}}, (&inbox{}).deliver, "worker", time.Second, 0, time.Now)
	require.Len(t, ss, 1)
	require.NoError(t, ss[0].Err)

	book, err := owner.Peers()
	require.NoError(t, err)

	for _, p := range book {
		if p.Name == "worker" {
			assert.True(t, p.OrgV1)
			assert.Equal(t, []OrgRev{{Name: "acme", Rev: 2}, {Name: "beta-org", Rev: 1}}, p.Orgs)
			assert.Equal(t, int64(2), p.RevOf("acme"))
			assert.Zero(t, p.RevOf("other"))
		}
	}

	seen, err := worker.Peers()
	require.NoError(t, err)

	for _, p := range seen {
		if p.Name == "owner" {
			assert.True(t, p.OrgV1)
			assert.Equal(t, []OrgRev{{Name: "acme", Rev: 3}}, p.Orgs)
		}
	}

	// The signature is over the revs told: another list, side or nonce is another message.
	orgs := []byte(`[{"name":"acme","rev":2}]`)
	assert.NotEqual(t, orgV1CapabilityMessage("server", []byte{1}, orgs), orgV1CapabilityMessage("server", []byte{1}, []byte(`[{"name":"acme","rev":9}]`)))
	assert.NotEqual(t, orgV1CapabilityMessage("server", []byte{1}, orgs), orgV1CapabilityMessage("client", []byte{1}, orgs))
	assert.NotEqual(t, orgV1CapabilityMessage("server", []byte{1}, orgs), orgV1CapabilityMessage("server", []byte{2}, orgs))
}

// A rev changed in the hello by whoever carries it does not verify: the caller's auth signs other bytes than the server reads.
func TestOrgV1RevChangedOnTheWayIsRefused(t *testing.T) {
	owner := newOwner(t, "alpha")
	clientNode := enroll(t, owner, "beta")
	client, server := net.Pipe()
	require.NoError(t, client.SetDeadline(time.Now().Add(5*time.Second)))

	done := make(chan error, 1)

	go func() {
		defer func() { _ = server.Close() }()
		done <- owner.Serve(server, (&inbox{}).deliver, time.Now)
	}()

	told := []byte(`[{"name":"acme","rev":2}]`)

	c := newConn(client)
	challenge, err := nonce()
	require.NoError(t, err)
	require.NoError(t, c.send(wire{Op: "hello", V: protocolVersion, Cert: &clientNode.Cert, Nonce: challenge, OrgV1: true,
		Orgs: []byte(`[{"name":"acme","rev":9}]`)}))

	hi, err := c.expect("hello")
	require.NoError(t, err)
	assert.True(t, hi.OrgV1, "a node that is new says so")
	require.True(t, ed25519.Verify(owner.Cert.Key, orgV1CapabilityMessage("server", challenge, hi.Orgs), hi.OrgV1Sig))

	// The caller signed rev 2; the hello the server read says rev 9.
	require.NoError(t, c.send(wire{Op: "auth", Sig: ed25519.Sign(clientNode.Key, helloMessage("client", hi.Nonce)),
		OrgV1Sig: ed25519.Sign(clientNode.Key, orgV1CapabilityMessage("client", hi.Nonce, told))}))

	_, err = c.expect("ok")
	require.ErrorContains(t, err, "unauthenticated org_v1")
	require.NoError(t, client.Close())
	require.Error(t, <-done)
}

// What a peer tells of its organizations is read as names and revs only: a name that is none, a rev below 1 or one told twice is
// left out.
func TestReadOrgRevs(t *testing.T) {
	got := readOrgRevs([]byte(`[{"name":"acme","rev":2},{"name":"../x","rev":1},{"name":"zero","rev":0},{"name":"acme","rev":5},` +
		`{"name":"` + strings.Repeat("a", 65) + `","rev":1},{"name":"ok","rev":1}]`))
	assert.Equal(t, []OrgRev{{Name: "acme", Rev: 2}, {Name: "ok", Rev: 1}}, got)
	assert.Nil(t, readOrgRevs([]byte(`not json`)))
	assert.Nil(t, readOrgRevs(nil))
}

// An answer whose status is none of the three, or whose rev is none, is not taken; a line is made plain.
func TestOrgPutResultCheck(t *testing.T) {
	r := OrgPutResult{Status: "maybe", Rev: 1}
	require.Error(t, r.check())

	r = OrgPutResult{Status: OrgPutDone}
	require.Error(t, r.check())

	r = OrgPutResult{Status: OrgPutHeld, Rev: 3, Line: "held\x1b[2J"}
	require.NoError(t, r.check())
	assert.NotContains(t, r.Line, "\x1b")
}
