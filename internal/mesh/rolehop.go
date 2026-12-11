package mesh

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// A roaming role hops from one node of its crew to another as role/hop: the node the role leaves drives the step, not the owner's, so
// each request is that node's own, signed with its key for this session (the target's key, the challenge it chose, a sequence that
// only goes up), as a chunk of a conversation is; every answer is the target's own, signed for the session and the request it
// answers. A take carries a bundle of at most RoleTakeMax bytes, refused before its signature is looked at; only nodes that said
// crew_sync take or send it. The answer is JSON the mesh does not read. Never through the org space.

const (
	opRoleHop       = "role/hop"
	opRoleHopResult = "role/hop-result"
)

// HopActions are the steps of role/hop. take carries a bundle the target takes; poll asks how a take of the hop stands there; cancel
// calls a take off at the target.
var HopActions = map[string]bool{"take": true, "poll": true, "cancel": true}

// HopRequest is a step of a hop one node sends another: of crew Crew's role Role, move Move, the step Action; Payload is the bundle
// of a take, and nothing for a poll or a cancel.
type HopRequest struct {
	Seq     int64  `json:"seq"`
	Crew    string `json:"crew"`
	Role    string `json:"role"`
	Action  string `json:"action"`
	Move    string `json:"move"`
	Payload []byte `json:"payload,omitempty"`
	Sig     []byte `json:"sig,omitempty"`
}

// hopMessage is what the sending node signs of a request: the op, the key of the node it is for, the challenge that node chose for
// the session, and the request.
func hopMessage(op string, server ed25519.PublicKey, challenge []byte, req HopRequest) []byte {
	req.Sig = nil
	raw, _ := json.Marshal(req)

	return []byte(fmt.Sprintf("zmina-hop-v1\x00%s\x00%x\x00%x\x00%s", op, []byte(server), challenge, raw))
}

// HopCall is a step of a hop as the target's service gets it, once the mesh has checked that the node of the session signed it for
// this node, and that its names, id and sizes are what they claim to be. Node is the node that sent it, as the session proved it
// (empty on the sending side, which has no session to prove it by).
type HopCall struct {
	Node                     string
	Crew, Role, Action, Move string
	Payload                  []byte
}

// CheckHopCall refuses a step whose names, action, id or size are not what they claim to be: no path, no option, no command is a
// crew, a role or a move. A take carries its bundle; a poll and a cancel carry nothing.
func CheckHopCall(c HopCall) error {
	switch {
	case !plainCrew.MatchString(c.Crew):
		return fmt.Errorf("crew %q: a crew's name, no path", Plain(c.Crew))
	case !plainRole.MatchString(c.Role):
		return fmt.Errorf("role %q: a role's name (a copy, dev#2, does not hop)", Plain(c.Role))
	case !HopActions[c.Action]:
		return fmt.Errorf("action %q: take, poll or cancel", Plain(c.Action))
	case !plainMove.MatchString(c.Move):
		return fmt.Errorf("move %q: the id of a move, mv- and twelve hex digits", Plain(c.Move))
	case len(c.Payload) > RoleTakeMax:
		return fmt.Errorf("a hop carries at most %d bytes: this one has %d", RoleTakeMax, len(c.Payload))
	case c.Action == "take" && len(c.Payload) == 0:
		return errors.New("a take carries the work: this one is empty")
	case c.Action != "take" && len(c.Payload) > 0:
		return fmt.Errorf("a %s carries nothing: this one has %d bytes", c.Action, len(c.Payload))
	}

	return nil
}

// serveHop answers one step on c. A step it refuses gets an err line and the session goes on; the error it returns is the session's
// end.
func (n *Node) serveHop(c *conn, w wire, s *TerminalServices) error {
	req, data, err := n.hopAnswer(c, w, s)
	if err != nil {
		return c.send(wire{Op: "err", Err: err.Error()})
	}

	return c.send(wire{Op: opRoleHopResult, Data: data,
		ResultSig: n.resultSig(c, opRoleHopResult, "ok", spaceDigest(w.Op, req.Seq, data))})
}

func (n *Node) hopAnswer(c *conn, w wire, s *TerminalServices) (*HopRequest, []byte, error) {
	req := w.Hop

	switch {
	case !c.peer.CrewSync:
		return nil, nil, errors.New("a hop goes only between nodes that say crew_sync: update zmina on the sending node")
	case s == nil || s.RoleHop == nil:
		return nil, nil, errors.New("this node takes no hop; update zmina on it")
	case req == nil:
		return nil, nil, errors.New("a step of a hop carries one")
	case len(req.Payload) > RoleTakeMax:
		return nil, nil, fmt.Errorf("a hop carries at most %d bytes: this one has %d", RoleTakeMax, len(req.Payload))
	case len(c.callerKey) != ed25519.PublicKeySize ||
		!ed25519.Verify(c.callerKey, hopMessage(w.Op, n.Cert.Key, c.challenge, *req), req.Sig):
		return nil, nil, errors.New("this step is not signed by the node of this session, for it: it is refused")
	case req.Seq <= c.hopSeq:
		return nil, nil, fmt.Errorf("step %d after %d on this session: one played again is refused", req.Seq, c.hopSeq)
	}

	call := HopCall{Node: c.peer.Name, Crew: req.Crew, Role: req.Role, Action: req.Action, Move: req.Move, Payload: req.Payload}
	if err := CheckHopCall(call); err != nil {
		return nil, nil, err
	}

	c.hopSeq = req.Seq

	data, err := s.RoleHop(call)
	if err != nil {
		return nil, nil, err
	}

	if len(data) > RoleTakeMax {
		return nil, nil, fmt.Errorf("the answer is %d bytes: at most %d", len(data), RoleTakeMax)
	}

	return req, data, nil
}

// ErrNotSent marks an error of RoleHop that came before the step left this node: the target cannot have acted on it.
var ErrNotSent = errors.New("the step was not sent")

// HopSend is a step of a hop this node sends: of crew Crew's role Role, move Move, the step Action; Payload is the bundle of a take.
type HopSend struct {
	Crew, Role, Action, Move string
	Payload                  []byte
}

// RoleHop sends one step of a hop to node and returns its answer: this node's signature over the whole request, bound to that node
// and to the session, so that a relay that carries it can neither alter it nor send it again. It is refused before anything is sent
// when the step is not plain or the target did not say crew_sync in this session, so an older zmina is never sent an op it does not
// know.
func (n *Node) RoleHop(ctx context.Context, t Transport, node string, s HopSend) ([]byte, error) {
	if err := CheckHopCall(HopCall{Crew: s.Crew, Role: s.Role, Action: s.Action, Move: s.Move, Payload: s.Payload}); err != nil {
		return nil, fmt.Errorf("%w (%w)", err, ErrNotSent)
	}

	rw, c, err := n.terminalConnect(ctx, t, node)
	if err != nil {
		return nil, fmt.Errorf("%w (%w)", err, ErrNotSent)
	}

	defer func() { _ = c.send(wire{Op: "bye"}); _ = rw.Close() }()

	if !c.peer.CrewSync || len(c.serverKey) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%s did not say crew_sync in this session: a zmina from before the hop of a role; update it, then zmina node sync (%w)",
			node, ErrNotSent)
	}

	const seq = 1

	req := HopRequest{Seq: seq, Crew: s.Crew, Role: s.Role, Action: s.Action, Move: s.Move, Payload: s.Payload}
	req.Sig = ed25519.Sign(n.Key, hopMessage(opRoleHop, c.serverKey, c.challenge, req))

	if err := c.send(wire{Op: opRoleHop, Hop: &req}); err != nil {
		return nil, err
	}

	w, err := c.expect(opRoleHopResult)
	if err != nil {
		if strings.Contains(err.Error(), `unknown op "role/hop"`) {
			return nil, fmt.Errorf("%s: its zmina takes no hop (role/hop): update it", node)
		}

		return nil, fmt.Errorf("%s: %w", node, err)
	}

	if len(w.Data) > RoleTakeMax {
		return nil, fmt.Errorf("%s: its answer is %d bytes: at most %d", node, len(w.Data), RoleTakeMax)
	}

	// The answer is the target's own, signed for this session and the step it answers: a relay cannot answer a step it dropped, nor
	// change what the target said of it.
	if err := c.verifyResult(w, "ok", spaceDigest(opRoleHop, seq, w.Data)); err != nil {
		return nil, fmt.Errorf("%s: %w", node, err)
	}

	return w.Data, nil
}
