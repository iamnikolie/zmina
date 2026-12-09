package mesh

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
)

// The actions of work/act: what the owner does to a work of another node's crew, as the local verbs do.
const (
	WorkDone   = "done"
	WorkDrop   = "drop"
	WorkReopen = "reopen"
)

var workActions = map[string]bool{WorkDone: true, WorkDrop: true, WorkReopen: true}

// plainWork is a work's id in its crew.
var plainWork = regexp.MustCompile(`^W-[0-9]{1,9}$`)

// What a work/act request carries besides its names, in bytes: the note and the owner's words on his yes at most ReasonMax, the
// session that asked at most WorkSessionMax. Each is one plain line.
const WorkSessionMax = 200

// What the receipt of a work/act carries for the owner's terminal: the work's title and the line, each at most workTextMax bytes.
const workTextMax = 2000

// WorkCall is the owner's write to a work of one of the node's crews as the node receives it, after the mesh has checked that the
// owner signed it for this node and this session, from the node that sent it, and that its fields are what they claim to be.
type WorkCall struct {
	// Crew is the crew's key as nodes address it; ID the work (W-3); Action done, drop or reopen.
	Crew, ID, Action string
	// Note is the one-line note of the close (Text on the wire), "" for none.
	Note string
	// Session is who asked on the owner's node: "terminal", "seat ui", "cockpit", "role dispatcher of crew default".
	Session string
	// Yes is the ask of the owner's node whose yes the write goes on (A-12), when a role asked; Answer the owner's words on it.
	Yes, Answer string
	// From is the node the request came from: the owner's node, by the key its session proved.
	From string
}

// CheckWorkCall refuses a write to a work whose names, action or texts are not what they claim to be: no path is a crew, no
// command is a work, and every text is one plain line within its limit. The mesh runs it before a node's service sees a request,
// and the owner's node before it sends one.
func CheckWorkCall(c WorkCall) error {
	field := ""

	switch {
	case !plainCrew.MatchString(c.Crew):
		field = "crew"
	case !plainWork.MatchString(c.ID):
		field = "id"
	case !workActions[c.Action]:
		field = "action"
	case !plainLine(c.Note, ReasonMax):
		field = "text"
	case c.Session == "" || !plainLine(c.Session, WorkSessionMax):
		field = "session"
	case c.Yes != "" && !askIDRe.MatchString(c.Yes):
		field = "yes"
	case !plainLine(c.Answer, ReasonMax) || (c.Answer != "" && c.Yes == ""):
		field = "answer"
	}

	if field != "" {
		return fmt.Errorf("work/act: %s is not what it claims to be", field)
	}

	return nil
}

// plainLine reports text that is already one plain line within limit bytes: what clipPlain would leave as it is.
func plainLine(s string, limit int) bool { return s == clipPlain(s, limit) }

// WorkAnswer is the owner's words on an ask as a work/act carries them: one plain line of at most ReasonMax bytes.
func WorkAnswer(s string) string { return clipPlain(s, ReasonMax) }

// WorkActResult is the receipt of a write to a work: what the node that holds it did. The node signs it for the session.
type WorkActResult struct {
	// ID and Action are the work and the action the receipt is of: the ones the request named.
	ID     string `json:"id"`
	Action string `json:"action"`
	// State is the work's state after the write: done, dropped, going or waiting.
	State string `json:"state"`
	// Already is that the work was in that state before: the write was a no-op, and a retry is safe.
	Already bool `json:"already,omitempty"`
	// Title is the work's title; Line what the node says was done ("W-3 done", "W-3 done already").
	Title string `json:"title,omitempty"`
	Line  string `json:"line"`
}

// digest is a hash of every field of the receipt but its state, which the node signs with the state: a length before each field,
// so that no field can be read as part of another.
func (r WorkActResult) digest() []byte {
	h := sha256.New()

	field := func(s string) {
		var n [8]byte

		binary.BigEndian.PutUint64(n[:], uint64(len(s)))
		h.Write(n[:])
		h.Write([]byte(s))
	}

	field(r.ID)
	field(r.Action)
	field(fmt.Sprint(r.Already))
	field(r.Title)
	field(r.Line)

	return h.Sum(nil)
}

// workStates are the states a work may be in after each action: a close leaves it in its closed state, a reopen open again.
var workStates = map[string]map[string]bool{
	WorkDone:   {"done": true},
	WorkDrop:   {"dropped": true},
	WorkReopen: {"going": true, "waiting": true},
}

// check refuses a receipt that is not one of the write it answers (another work, another action, a state the action does not
// leave), and makes what is told Plain, since it is printed.
func (r *WorkActResult) check(id, action string) error {
	switch {
	case r.ID != id || r.Action != action:
		return fmt.Errorf("a receipt of %s %s, not of %s %s", Plain(clip(r.Action, 20)), Plain(clip(r.ID, 20)), action, id)
	case !workStates[action][r.State]:
		return fmt.Errorf("a work left %q by %s", Plain(clip(r.State, 20)), action)
	}

	r.Title = Plain(clip(r.Title, workTextMax))
	r.Line = Plain(clip(r.Line, workTextMax))

	return nil
}

// workActCapabilityMessage is what a node signs to say it takes the owner's writes to a work of its crews (work_act): the side and
// the other side's nonce, so the word cannot be replayed on another connection.
func workActCapabilityMessage(side string, nonce []byte) []byte {
	return []byte(fmt.Sprintf("zmina-work-act-cap\x00%s\x00%x", side, nonce))
}

func (n *Node) workActSig(side string, nonce []byte) []byte {
	return ed25519.Sign(n.Key, workActCapabilityMessage(side, nonce))
}

// serveWorkAct is the node's side of a write to a work, once the request is known to be the owner's, bound to this node, sent by the
// node it names and in time: it checks what the mesh can check without the crew (this connection said work_act, the names, the
// texts) and hands the rest to the node's service. Every refusal comes before the service, which writes nothing when it refuses.
func (n *Node) serveWorkAct(c *conn, req *TerminalRequest, s *TerminalServices) error {
	fail := func(err error) error { _ = c.send(wire{Op: "err", Err: err.Error()}); return err }

	switch {
	case !c.peer.WorkAct:
		return fail(errors.New("work/act needs both nodes to say work_act: update zmina on the owner's node"))
	case s.WorkAct == nil:
		return fail(errors.New("closing a work from another node is unavailable; update zmina on this node"))
	}

	call := WorkCall{Crew: req.Crew, ID: req.ID, Action: req.Action, Note: req.Text, Session: req.Session, Yes: req.Yes,
		Answer: req.Answer, From: c.peer.Name}
	if err := CheckWorkCall(call); err != nil {
		return fail(err)
	}

	res, err := s.WorkAct(call)
	if err != nil {
		return fail(err)
	}

	// From here the service may have written: no err line, which the caller takes for a refusal with nothing written. The session
	// ends without a receipt instead, and the caller says that none came.
	res.ID, res.Action = call.ID, call.Action

	if err := res.check(call.ID, call.Action); err != nil {
		return fmt.Errorf("work/act: this node's answer is no receipt: %w", err)
	}

	data, err := json.Marshal(res)
	if err != nil {
		return err
	}

	// What is signed is the receipt as the caller will read it from the JSON.
	var sent WorkActResult
	if err := json.Unmarshal(data, &sent); err != nil {
		return err
	}

	return c.send(wire{Op: "work/act-result", Data: data, ResultSig: n.resultSig(c, "work/act-result", sent.State, sent.digest())})
}

// WorkNoReceipt is the error of a write to a work that left this node and got no receipt the caller can take: the link died, or what
// came back is not the node's signed answer. The write may or may not have been done there; done and drop are no-ops on a work
// already in that state, so running it again is safe.
type WorkNoReceipt struct {
	Node string
	Err  error
}

func (e *WorkNoReceipt) Error() string {
	return fmt.Sprintf("sent to %s, no receipt: %v", e.Node, e.Err)
}

func (e *WorkNoReceipt) Unwrap() error { return e.Err }

// WorkAct sends the owner's write to a work of a peer's crew (work/act) and returns the peer's receipt. The request is the owner's
// signature over the whole of it, bound to that node, to this session and to this node as its sender, good for requestLife: a relay
// that carries it can neither alter it nor send it later on a session of its own. It is refused before anything is sent when its
// fields are not what they claim to be, when this node holds no owner key, and when the peer did not say work_act in this session,
// so an older zmina is never sent an op it does not know. A refusal of the peer comes back as its error: the node writes nothing
// when it refuses, but an err line is not signed, so over a relay it is no proof that nothing was written (a relay may drop the
// receipt and send one); a retry is safe either way. A request that left and got no receipt comes back as a *WorkNoReceipt.
func (n *Node) WorkAct(ctx context.Context, t Transport, node string, req TerminalRequest) (WorkActResult, error) {
	if err := CheckWorkCall(WorkCall{Crew: req.Crew, ID: req.ID, Action: req.Action, Note: req.Text, Session: req.Session, Yes: req.Yes,
		Answer: req.Answer}); err != nil {
		return WorkActResult{}, err
	}

	if !n.HoldsOwnerKey() {
		return WorkActResult{}, errors.New("a work of another node's crew is closed with the owner's key, which only the owner's node holds")
	}

	rw, c, err := n.terminalConnect(ctx, t, node)
	if err != nil {
		return WorkActResult{}, err
	}

	defer func() { _ = rw.Close() }()

	if !c.peer.WorkAct || !c.peer.TerminalV2 || len(c.serverKey) != ed25519.PublicKeySize {
		return WorkActResult{}, fmt.Errorf("%s runs a zmina that takes no work writes over the mesh: update zmina there (zmina work %s "+
			"%s/%s/%s needs it)", node, req.Action, node, req.Crew, req.ID)
	}

	req.To = node

	if err = n.terminalRequest(c, "work/act", req); err != nil {
		return WorkActResult{}, &WorkNoReceipt{Node: node, Err: err}
	}

	w, err := c.expect("work/act-result")

	switch {
	case err != nil && w.Op == "err":
		// The node refused: it sends an err line only before its service ran.
		return WorkActResult{}, fmt.Errorf("%s: %w", node, err)
	case err != nil:
		return WorkActResult{}, &WorkNoReceipt{Node: node, Err: err}
	}

	var res WorkActResult
	if err := json.Unmarshal(w.Data, &res); err != nil {
		return WorkActResult{}, &WorkNoReceipt{Node: node, Err: fmt.Errorf("its receipt does not read: %w", err)}
	}

	// The receipt is the node's own, signed for this session: a relay that carried the request cannot make one up for a write it
	// dropped, nor change what the node said of it.
	if err := c.verifyResult(w, res.State, res.digest()); err != nil {
		return WorkActResult{}, &WorkNoReceipt{Node: node, Err: err}
	}

	if err := res.check(req.ID, req.Action); err != nil {
		return WorkActResult{}, &WorkNoReceipt{Node: node, Err: fmt.Errorf("its receipt does not read: %w", err)}
	}

	return res, nil
}
