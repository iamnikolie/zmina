package mesh

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
)

// OrgDeclMax is the most bytes of an organization's declaration a push carries: a declaration names crews and nodes, and a
// node takes nothing bigger as the word that opens one crew's roles to another's.
const OrgDeclMax = 64 << 10

// Statuses of a push of a declaration (OrgPutResult.Status).
const (
	// OrgPutDone: the declaration was written, above the rev the node held (or the first it holds).
	OrgPutDone = "put"
	// OrgPutSame: the node holds this declaration already; nothing was written.
	OrgPutSame = "same"
	// OrgPutHeld: the node holds a rev of the organization that is not below this one (a higher rev, or the same rev with
	// another content); nothing was written. A rev only goes up.
	OrgPutHeld = "held"
)

// OrgPutResult is what a node says of a push of a declaration to it.
type OrgPutResult struct {
	Status string `json:"status"`
	// Rev is the rev the node holds after the push (OrgPutDone, OrgPutSame) or now (OrgPutHeld); Was the rev a OrgPutDone
	// replaced, 0 when it held none.
	Rev int64 `json:"rev,omitempty"`
	Was int64 `json:"was,omitempty"`
	// Line is what the node says was done, in a line.
	Line string `json:"line,omitempty"`
}

// digest is a hash of every field of the answer that is more than its status, which the node signs with the status.
func (r OrgPutResult) digest() []byte {
	h := sha256.New()

	field := func(b []byte) {
		var n [8]byte

		binary.BigEndian.PutUint64(n[:], uint64(len(b)))
		h.Write(n[:])
		h.Write(b)
	}

	field([]byte(strconv.FormatInt(r.Rev, 10)))
	field([]byte(strconv.FormatInt(r.Was, 10)))
	field([]byte(r.Line))

	return h.Sum(nil)
}

// check refuses an answer that is no answer of this protocol, and makes its line Plain, since it is printed.
func (r *OrgPutResult) check() error {
	switch r.Status {
	case OrgPutDone, OrgPutSame, OrgPutHeld:
	default:
		return fmt.Errorf("status %q", Plain(r.Status))
	}

	if r.Rev < 1 || r.Was < 0 {
		return errors.New("a rev that is none")
	}

	r.Line = Plain(clip(r.Line, putTextMax))

	return nil
}

// serveOrgPut is the target's side of a push of a declaration, once the request is known to be the owner's, bound to this node
// and sent by the node that signed it: it checks what the mesh can check without the store (this connection said org_v1, the
// size, the name) and hands the rest to the node's service, which reads the declaration, checks the owner's signature on it and
// its rev, and keeps it.
func (n *Node) serveOrgPut(c *conn, req *TerminalRequest, s *TerminalServices) error {
	fail := func(err error) error { _ = c.send(wire{Op: "err", Err: err.Error()}); return err }

	switch {
	case !c.peer.OrgV1:
		return fail(errors.New("org/put needs both nodes to say org_v1: update zmina on the owner's node"))
	case s.OrgPut == nil:
		return fail(errors.New("org push unavailable; update zmina on this node"))
	case !plainCrew.MatchString(req.Org):
		return fail(fmt.Errorf("organization %q: an organization's name, no path", req.Org))
	case len(req.Payload) == 0:
		return fail(errors.New("a push carries a declaration: this one is empty"))
	case len(req.Payload) > OrgDeclMax:
		return fail(fmt.Errorf("the declaration is %d bytes: a node takes at most %d", len(req.Payload), OrgDeclMax))
	}

	res, err := s.OrgPut(req.Org, req.Payload, "mesh "+c.peer.Name)
	if err != nil {
		return fail(err)
	}

	data, err := json.Marshal(res)
	if err != nil {
		return fail(err)
	}

	var sent OrgPutResult
	if err := json.Unmarshal(data, &sent); err != nil {
		return fail(err)
	}

	return c.send(wire{Op: "org/put-result", Data: data, ResultSig: n.resultSig(c, "org/put-result", sent.Status, sent.digest())})
}

// OrgPut sends the owner's declaration of an organization to a peer, and returns what the peer says. The request is the owner's
// signature over the whole request (the declaration included) bound to that node, this node's key and a time, so a relay that
// carries it cannot alter it, keep it for later or send it on its own session. It is refused before anything is sent when the
// peer did not say org_v1 in this session, so an older zmina is never sent an op it does not know.
func (n *Node) OrgPut(ctx context.Context, t Transport, node string, req TerminalRequest) (OrgPutResult, error) {
	if len(req.Payload) == 0 || len(req.Payload) > OrgDeclMax {
		return OrgPutResult{}, fmt.Errorf("a declaration to push is 1 to %d bytes, not %d", OrgDeclMax, len(req.Payload))
	}

	rw, c, err := n.terminalConnect(ctx, t, node)
	if err != nil {
		return OrgPutResult{}, err
	}

	defer func() { _ = rw.Close() }()

	if !c.peer.OrgV1 || !c.peer.TerminalV2 {
		return OrgPutResult{}, fmt.Errorf("%s did not say org_v1 in this session: a zmina from before org push; update it, then zmina node sync", node)
	}

	req.To = node

	if err = n.terminalRequest(c, "org/put", req); err != nil {
		return OrgPutResult{}, err
	}

	w, err := c.expect("org/put-result")
	if err != nil {
		return OrgPutResult{}, err
	}

	var res OrgPutResult
	if err := json.Unmarshal(w.Data, &res); err != nil {
		return OrgPutResult{}, fmt.Errorf("%s: its answer to the push does not read: %w", node, err)
	}

	// The answer is the node's own, signed for this session: a relay cannot make up that a node holds a rev, or took one.
	if err := c.verifyResult(w, res.Status, res.digest()); err != nil {
		return OrgPutResult{}, fmt.Errorf("%s: %w", node, err)
	}

	if err := res.check(); err != nil {
		return OrgPutResult{}, fmt.Errorf("%s: its answer to the push does not read: %w", node, err)
	}

	return res, nil
}

// OrgRev is one organization a node holds the owner's declaration of, and its rev, as the node tells it in a hello.
type OrgRev struct {
	Name string `json:"name"`
	Rev  int64  `json:"rev"`
}

// orgsMax is the most organizations a hello tells.
const orgsMax = 64

// orgData is the organizations this node holds, as they go in a hello: nil when it holds none, or cannot tell.
func (n *Node) orgData() []byte {
	if n.Orgs == nil {
		return nil
	}

	orgs := n.Orgs()
	if len(orgs) == 0 {
		return nil
	}

	if len(orgs) > orgsMax {
		orgs = orgs[:orgsMax]
	}

	data, err := json.Marshal(orgs)
	if err != nil {
		return nil
	}

	return data
}

// orgV1CapabilityMessage is what a node signs to say it takes the owner's push of a declaration (org_v1) and which revs it holds:
// the side, the other side's nonce and the bytes of the list it told, so the word cannot be replayed on another connection, nor a
// rev told for the node by anyone else.
func orgV1CapabilityMessage(side string, nonce, orgs []byte) []byte {
	return []byte(fmt.Sprintf("zmina-org-v1\x00%s\x00%x\x00%s", side, nonce, orgs))
}

// orgV1Sig is this node's signature of org_v1 and the revs it tells, for a hello or an auth.
func (n *Node) orgV1Sig(side string, nonce, orgs []byte) []byte {
	return ed25519.Sign(n.Key, orgV1CapabilityMessage(side, nonce, orgs))
}

// readOrgRevs reads what a peer signed: nil when it does not read; an organization with a name that is none, a rev below 1 or
// told twice is left out.
func readOrgRevs(data []byte) []OrgRev {
	if len(data) == 0 {
		return nil
	}

	var in []OrgRev
	if err := json.Unmarshal(data, &in); err != nil {
		return nil
	}

	var out []OrgRev

	seen := map[string]bool{}

	for _, o := range in {
		if len(out) == orgsMax {
			break
		}

		if !plainCrew.MatchString(o.Name) || o.Rev < 1 || seen[o.Name] {
			continue
		}

		seen[o.Name] = true

		out = append(out, o)
	}

	return out
}

// RevOf is the rev of the organization name the peer told it holds in its last session, 0 when it told none.
func (p Peer) RevOf(name string) int64 {
	for _, o := range p.Orgs {
		if o.Name == name {
			return o.Rev
		}
	}

	return 0
}
