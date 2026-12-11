package mesh

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// The copies of a twin role share a stream of their turns: the node of each copy sends the entries its copy made to the role's other
// nodes as twin/entries. As a chunk of a conversation, each request is the sending node's own, signed with its key for this session
// (the target's key, the challenge it chose, a sequence that only goes up), and every answer is the target's own, signed for the
// session and the request it answers. The entries are JSON the mesh does not read, at most TwinMax bytes, refused before their
// signature is looked at; only nodes that said crew_sync take or send them. Never through the org space.

const (
	opTwinEntries = "twin/entries"
	opTwinResult  = "twin/result"
)

// TwinMax is the most a request of entries carries: the sender sends what waits in requests under it.
const TwinMax = 1 << 20

// TwinRequest is entries of crew Crew's twin role Role one node sends another, as a JSON array the mesh does not read.
type TwinRequest struct {
	Seq     int64  `json:"seq"`
	Crew    string `json:"crew"`
	Role    string `json:"role"`
	Entries []byte `json:"entries"`
	Sig     []byte `json:"sig,omitempty"`
}

// twinMessage is what the sending node signs of a request: the op, the key of the node it is for, the challenge that node chose for
// the session, and the request.
func twinMessage(op string, server ed25519.PublicKey, challenge []byte, req TwinRequest) []byte {
	req.Sig = nil
	raw, _ := json.Marshal(req)

	return []byte(fmt.Sprintf("zmina-twin-v1\x00%s\x00%x\x00%x\x00%s", op, []byte(server), challenge, raw))
}

// TwinCall is a request of entries as the target's service gets it, once the mesh has checked that the node of the session signed it
// for this node, and that its names and size are what they claim to be. Node is the node that sent it, as the session proved it
// (empty on the sending side).
type TwinCall struct {
	Node, Crew, Role string
	Entries          []byte
}

// TwinResult is the target's answer: how many of the entries it did not hold yet, and the highest sequence of the sender's stream it
// holds now, which the sender records as taken.
type TwinResult struct {
	Seq  int64 `json:"seq"`
	Took int   `json:"took"`
	Top  int64 `json:"top"`
}

// CheckTwinCall refuses a request whose names or size are not what they claim to be: no path, no option, no command is a crew or a
// role, and a request carries one entry at least.
func CheckTwinCall(c TwinCall) error {
	switch {
	case !plainCrew.MatchString(c.Crew):
		return fmt.Errorf("crew %q: a crew's name, no path", Plain(c.Crew))
	case !plainRole.MatchString(c.Role):
		return fmt.Errorf("role %q: a role's name (a copy of a pool, dev#2, has no twin)", Plain(c.Role))
	case len(c.Entries) == 0:
		return errors.New("a request of a twin's stream carries entries: this one is empty")
	case len(c.Entries) > TwinMax:
		return fmt.Errorf("a request of a twin's stream carries at most %d bytes: this one has %d", TwinMax, len(c.Entries))
	}

	return nil
}

// serveTwin answers one request on c. A request it refuses gets an err line and the session goes on; the error it returns is the
// session's end.
func (n *Node) serveTwin(c *conn, w wire, s *TerminalServices) error {
	res, err := n.twinAnswer(c, w, s)
	if err != nil {
		return c.send(wire{Op: "err", Err: err.Error()})
	}

	data, err := json.Marshal(res)
	if err != nil {
		return c.send(wire{Op: "err", Err: err.Error()})
	}

	return c.send(wire{Op: opTwinResult, Data: data, ResultSig: n.resultSig(c, opTwinResult, "ok", spaceDigest(w.Op, res.Seq, data))})
}

func (n *Node) twinAnswer(c *conn, w wire, s *TerminalServices) (TwinResult, error) {
	req := w.Twin

	switch {
	case !c.peer.CrewSync:
		return TwinResult{}, errors.New("a twin's stream goes only between nodes that say crew_sync: update zmina on the sending node")
	case s == nil || s.Twin == nil:
		return TwinResult{}, errors.New("this node takes no twin's stream; update zmina on it")
	case req == nil:
		return TwinResult{}, errors.New("a request of a twin's stream carries one")
	case len(req.Entries) > TwinMax:
		return TwinResult{}, fmt.Errorf("a request of a twin's stream carries at most %d bytes: this one has %d", TwinMax, len(req.Entries))
	case len(c.callerKey) != ed25519.PublicKeySize ||
		!ed25519.Verify(c.callerKey, twinMessage(w.Op, n.Cert.Key, c.challenge, *req), req.Sig):
		return TwinResult{}, errors.New("these entries are not signed by the node of this session, for it: they are refused")
	case req.Seq <= c.twinSeq:
		return TwinResult{}, fmt.Errorf("request %d after %d on this session: one played again is refused", req.Seq, c.twinSeq)
	}

	call := TwinCall{Node: c.peer.Name, Crew: req.Crew, Role: req.Role, Entries: req.Entries}
	if err := CheckTwinCall(call); err != nil {
		return TwinResult{}, err
	}

	c.twinSeq = req.Seq

	res, err := s.Twin(call)
	res.Seq = req.Seq

	return res, err
}

// TwinSend is entries of crew Crew's twin role Role this node sends, as a JSON array.
type TwinSend struct {
	Crew, Role string
	Entries    []byte
}

// SendTwin sends entries of a twin role's stream to node and returns its answer. It is refused before anything is sent when the
// request is not plain or over TwinMax, or the target did not say crew_sync in this session, so an older zmina is never sent an op
// it does not know.
func (n *Node) SendTwin(ctx context.Context, t Transport, node string, s TwinSend) (TwinResult, error) {
	if err := CheckTwinCall(TwinCall{Crew: s.Crew, Role: s.Role, Entries: s.Entries}); err != nil {
		return TwinResult{}, err
	}

	rw, c, err := n.terminalConnect(ctx, t, node)
	if err != nil {
		return TwinResult{}, err
	}

	defer func() { _ = c.send(wire{Op: "bye"}); _ = rw.Close() }()

	if !c.peer.CrewSync || len(c.serverKey) != ed25519.PublicKeySize {
		return TwinResult{}, fmt.Errorf("%s did not say crew_sync in this session: a zmina from before crew push; update it, then zmina node sync", node)
	}

	const seq = 1

	req := TwinRequest{Seq: seq, Crew: s.Crew, Role: s.Role, Entries: s.Entries}
	req.Sig = ed25519.Sign(n.Key, twinMessage(opTwinEntries, c.serverKey, c.challenge, req))

	if err := c.send(wire{Op: opTwinEntries, Twin: &req}); err != nil {
		return TwinResult{}, err
	}

	w, err := c.expect(opTwinResult)
	if err != nil {
		if strings.Contains(err.Error(), `unknown op "twin/entries"`) {
			return TwinResult{}, fmt.Errorf("%s: its zmina takes no twin's stream (twin/entries): update it", node)
		}

		return TwinResult{}, fmt.Errorf("%s: %w", node, err)
	}

	// The answer is the target's own, signed for this session and the request it answers: a relay cannot say a stream was taken.
	if err := c.verifyResult(w, "ok", spaceDigest(opTwinEntries, seq, w.Data)); err != nil {
		return TwinResult{}, fmt.Errorf("%s: %w", node, err)
	}

	var res TwinResult
	if err := json.Unmarshal(w.Data, &res); err != nil {
		return TwinResult{}, fmt.Errorf("%s: its answer does not read: %w", node, err)
	}

	if res.Seq != seq {
		return TwinResult{}, fmt.Errorf("%s answered request %d, not %d", node, res.Seq, seq)
	}

	return res, nil
}
