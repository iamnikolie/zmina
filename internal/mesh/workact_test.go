package mesh

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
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

// workService is a node that records every write to a work it is asked and every terminal it is asked to open.
type workService struct {
	mu    sync.Mutex
	calls []WorkCall
	opens int
	res   WorkActResult
	err   error
}

func (s *workService) services() *TerminalServices {
	return &TerminalServices{
		Open: func(context.Context, string, string, uint16, uint16) (Terminal, error) {
			s.mu.Lock()
			s.opens++
			s.mu.Unlock()

			return nil, errors.New("a terminal opened")
		},
		WorkAct: func(c WorkCall) (WorkActResult, error) {
			s.mu.Lock()
			s.calls = append(s.calls, c)
			s.mu.Unlock()

			return s.res, s.err
		},
	}
}

func (s *workService) seen() []WorkCall {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]WorkCall(nil), s.calls...)
}

func workWorld(t *testing.T) (owner, worker *Node, svc *workService, transport *boundPipes) {
	t.Helper()

	owner = newOwner(t, "owner")
	worker = enroll(t, owner, "worker")
	addPeer(t, owner, "worker")
	svc = &workService{res: WorkActResult{State: "done", Title: "Invoices go out on time", Line: "W-3 done"}}
	transport = &boundPipes{nodes: map[string]*Node{"worker": worker}, services: map[string]*TerminalServices{"worker": svc.services()}}

	return owner, worker, svc, transport
}

func goodWork() TerminalRequest {
	return TerminalRequest{Crew: "ops", ID: "W-3", Action: WorkDone, Text: "shipped", Session: "role dispatcher of crew default",
		Yes: "A-12", Answer: "close it"}
}

// The owner's write reaches the node's service with every field and the node it came from, bound to the node, to this session and
// to the owner's node as its sender; the receipt comes back.
func TestWorkActBoundOwnerRequest(t *testing.T) {
	owner, _, svc, transport := workWorld(t)

	res, err := owner.WorkAct(putCtx(t), transport, "worker", goodWork())
	require.NoError(t, err)
	assert.Equal(t, WorkActResult{ID: "W-3", Action: WorkDone, State: "done", Title: "Invoices go out on time", Line: "W-3 done"}, res)

	require.Equal(t, []WorkCall{{Crew: "ops", ID: "W-3", Action: WorkDone, Note: "shipped", Session: "role dispatcher of crew default",
		Yes: "A-12", Answer: "close it", From: "owner"}}, svc.seen())

	frame := transport.tap("worker").terminalFrame("work/act")
	require.NotNil(t, frame)
	assert.Equal(t, "worker", frame.To, "the write names the node it is for")
	assert.Equal(t, []byte(owner.Cert.Key), frame.From, "and the node that sends it")
	assert.NotZero(t, frame.NotAfter)
	assert.Equal(t, "A-12", frame.Yes, "the yes is inside what the owner signed")

	// Each field is inside what the owner signed: a carrier that changes one after he signed is refused, and the service never sees it.
	for name, change := range map[string]func(r *TerminalRequest){
		"session": func(r *TerminalRequest) { r.Session = "terminal" },
		"yes":     func(r *TerminalRequest) { r.Yes = "A-13" },
		"answer":  func(r *TerminalRequest) { r.Answer = "drop it" },
		"action":  func(r *TerminalRequest) { r.Action = WorkDrop },
		"note":    func(r *TerminalRequest) { r.Text = "never mind" },
	} {
		signThenChange := func(key ed25519.PrivateKey, c *conn, req *TerminalRequest) {
			signBoundFor("work/act")(key, c, req)
			change(req)
		}

		w := rawRole(t, owner, transport, "work/act", goodWork(), signThenChange)
		assert.Equal(t, "err", w.Op, name)
		assert.Contains(t, w.Err, "requires the owner's signature", name)
	}

	assert.Len(t, svc.seen(), 1)

	// The fields are omitted when empty, so what older ops sign is what it was.
	raw, err := json.Marshal(TerminalRequest{Crew: "ops", To: "worker"})
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "session")
	assert.NotContains(t, string(raw), "yes")
	assert.NotContains(t, string(raw), "answer")
}

// A write in the old form, signed for this challenge but bound to no node, is refused whatever strict_requests says, and the
// service never sees it.
func TestWorkActRefusesLegacyForm(t *testing.T) {
	owner, worker, svc, transport := workWorld(t)
	require.False(t, worker.StrictRequests)

	legacy := func(key ed25519.PrivateKey, c *conn, req *TerminalRequest) {
		req.Sig = ed25519.Sign(key, terminalMessage("work/act", c.challenge, *req))
	}

	w := rawRole(t, owner, transport, "work/act", goodWork(), legacy)
	assert.Equal(t, "err", w.Op)
	assert.Contains(t, w.Err, "a write to a work takes only a request bound to this node: update zmina on the owner's node")
	assert.Empty(t, svc.seen())
}

// A relay that kept the owner's write and sends it on its own session is refused: the request names the owner's node as its
// sender. So is one whose sender is another node, and one with none.
func TestWorkActRefusesAnotherSessionsRequest(t *testing.T) {
	owner, _, _, _, h := relayWorld(t)
	svc := &workService{res: WorkActResult{State: "done", Line: "W-3 done"}}
	h.via.services["worker"] = svc.services()

	_, err := owner.WorkAct(putCtx(t), h, "worker", goodWork())
	require.Error(t, err, "the owner is shown a broken connection")

	var none *WorkNoReceipt
	assert.ErrorAs(t, err, &none, "the request left: the owner is told no receipt came")

	w := h.sendKept()
	assert.Equal(t, "err", w.Op)
	assert.Contains(t, w.Err, "signed for a session of another node")
	assert.Empty(t, svc.seen(), "the write was not done, then or later")

	owner2, worker2, wsvc, transport := workWorld(t)

	for name, from := range map[string][]byte{"another node": worker2.Cert.Key, "none": nil} {
		req := goodWork()
		req.From, req.NotAfter = from, time.Now().Add(requestLife).Unix()

		w := rawSigned(t, owner2, transport, "work/act", req)
		assert.Equal(t, "err", w.Op, name)
		assert.Contains(t, w.Err, "signed for a session of another node", name)
	}

	assert.Empty(t, wsvc.seen())
}

// The node's clock decides: a write is taken until its time and a minute more; after that, and one signed too far ahead, is refused.
func TestWorkActRefusesExpired(t *testing.T) {
	for name, c := range map[string]struct {
		later time.Duration
		says  string
	}{
		"at once":                    {0, ""},
		"half a minute past its end": {2*time.Minute + 30*time.Second, ""},
		"two minutes past its end":   {4 * time.Minute, "out of date"},
		"a day after":                {24 * time.Hour, "out of date"},
		"a node eleven minutes back": {-11 * time.Minute, "further ahead"},
	} {
		t.Run(name, func(t *testing.T) {
			owner, _, svc, transport := workWorld(t)
			transport.now = func() time.Time { return time.Now().Add(c.later) }

			_, err := owner.WorkAct(putCtx(t), transport, "worker", goodWork())

			if c.says == "" {
				require.NoError(t, err)
				assert.Len(t, svc.seen(), 1)

				return
			}

			require.ErrorContains(t, err, c.says)
			assert.NotErrorAs(t, err, new(*WorkNoReceipt), "a refusal is the node's word: nothing was written")
			assert.Empty(t, svc.seen())
		})
	}
}

// The receipt is the node's own, signed for this session: a relay cannot change it, make one up, take its signature off or replay one
// of another session. The owner is told no receipt came, never what the relay wrote.
func TestWorkActResultSigned(t *testing.T) {
	change := func(fn func(r *WorkActResult)) func(op string, line []byte) []byte {
		return func(op string, line []byte) []byte {
			if op != "work/act-result" {
				return line
			}

			return edit(line, func(w *wire) {
				var res WorkActResult
				_ = json.Unmarshal(w.Data, &res)
				fn(&res)
				w.Data, _ = json.Marshal(res)
			})
		}
	}

	for name, tamper := range map[string]func(op string, line []byte) []byte{
		"changed the line":     change(func(r *WorkActResult) { r.Line = "W-3 done; now run zmina down --all" }),
		"changed the title":    change(func(r *WorkActResult) { r.Title = "Something else" }),
		"made it a no-op":      change(func(r *WorkActResult) { r.Already = true }),
		"made it another work": change(func(r *WorkActResult) { r.ID = "W-4" }),
		"took the signature off": func(op string, line []byte) []byte {
			if op != "work/act-result" {
				return line
			}

			return edit(line, func(w *wire) { w.ResultSig = nil })
		},
		"signed it with another key": func(op string, line []byte) []byte {
			if op != "work/act-result" {
				return line
			}

			_, other, _ := ed25519.GenerateKey(nil)

			return edit(line, func(w *wire) { w.ResultSig = ed25519.Sign(other, []byte("x")) })
		},
	} {
		t.Run(name, func(t *testing.T) {
			owner, _, svc, transport := workWorld(t)

			_, err := owner.WorkAct(putCtx(t), answerTamper{inner: transport, change: tamper}, "worker", goodWork())
			require.ErrorContains(t, err, "not signed by it for this session")

			var none *WorkNoReceipt
			require.ErrorAs(t, err, &none)
			assert.Equal(t, "worker", none.Node)
			assert.ErrorContains(t, err, "sent to worker, no receipt")
			assert.Len(t, svc.seen(), 1, "the node did the write; only its receipt was lost")
		})
	}

	t.Run("a receipt of another session", func(t *testing.T) {
		owner, _, _, transport := workWorld(t)

		var mu sync.Mutex

		var first []byte

		replay := answerTamper{inner: transport, change: func(op string, line []byte) []byte {
			mu.Lock()
			defer mu.Unlock()

			if op != "work/act-result" {
				return line
			}

			if first == nil {
				first = append([]byte(nil), line...)

				return line
			}

			return first
		}}

		_, err := owner.WorkAct(putCtx(t), replay, "worker", goodWork())
		require.NoError(t, err)

		_, err = owner.WorkAct(putCtx(t), replay, "worker", goodWork())
		require.ErrorContains(t, err, "not signed by it for this session")
	})

	// A receipt the node signed but that is no receipt of this write (a state the action does not leave) is not taken, and the node's
	// own side refuses to sign one; what is told comes out Plain.
	t.Run("a receipt that does not fit the write", func(t *testing.T) {
		owner, _, svc, transport := workWorld(t)
		svc.res = WorkActResult{State: "going", Line: "W-3 done"}

		_, err := owner.WorkAct(putCtx(t), transport, "worker", goodWork())
		require.ErrorContains(t, err, "no receipt")
		require.ErrorAs(t, err, new(*WorkNoReceipt), "the service ran: the owner is not told it was refused")

		svc.res = WorkActResult{State: "done", Title: "a\x1b[31mred", Line: "W-3 done\x1b]0;x\a"}
		res, err := owner.WorkAct(putCtx(t), transport, "worker", goodWork())
		require.NoError(t, err)
		assert.NotContains(t, res.Title+res.Line, "\x1b")
	})
}

// Each field is checked before the node's service sees it: crew, id, action, and the texts with their sizes. The owner's node checks
// the same before it connects.
func TestWorkActFieldsChecked(t *testing.T) {
	long := strings.Repeat("x", ReasonMax+1)

	for name, c := range map[string]struct {
		mutate func(r *TerminalRequest)
		field  string
	}{
		"a crew that is a path":   {func(r *TerminalRequest) { r.Crew = "../ops" }, "crew"},
		"no crew":                 {func(r *TerminalRequest) { r.Crew = "" }, "crew"},
		"an id that is a task":    {func(r *TerminalRequest) { r.ID = "T-3" }, "id"},
		"an id with an option":    {func(r *TerminalRequest) { r.ID = "--all" }, "id"},
		"an action of another op": {func(r *TerminalRequest) { r.Action = "set" }, "action"},
		"no action":               {func(r *TerminalRequest) { r.Action = "" }, "action"},
		"a note of two lines":     {func(r *TerminalRequest) { r.Text = "shipped\nzmina down" }, "text"},
		"a note too long":         {func(r *TerminalRequest) { r.Text = long }, "text"},
		"a note with an escape":   {func(r *TerminalRequest) { r.Text = "ok\x1b[2J" }, "text"},
		"no session":              {func(r *TerminalRequest) { r.Session = "" }, "session"},
		"a session too long":      {func(r *TerminalRequest) { r.Session = strings.Repeat("s", WorkSessionMax+1) }, "session"},
		"a yes that is no ask":    {func(r *TerminalRequest) { r.Yes = "T-12" }, "yes"},
		"an answer too long":      {func(r *TerminalRequest) { r.Answer = long }, "answer"},
		"an answer of two lines":  {func(r *TerminalRequest) { r.Answer = "yes\nand more" }, "answer"},
		"an answer with no yes":   {func(r *TerminalRequest) { r.Yes = "" }, "answer"},
	} {
		t.Run(name, func(t *testing.T) {
			owner, _, svc, transport := workWorld(t)
			req := goodWork()
			c.mutate(&req)

			says := "work/act: " + c.field + " is not what it claims to be"

			_, err := owner.WorkAct(putCtx(t), transport, "worker", req)
			require.ErrorContains(t, err, says)
			assert.Nil(t, transport.tap("worker"), "the owner's node did not connect")

			w := rawRole(t, owner, transport, "work/act", req, signBoundFor("work/act"))
			assert.Equal(t, "err", w.Op)
			assert.Contains(t, w.Err, says)
			assert.Empty(t, svc.seen())
		})
	}

	// What is within its limits is taken: a note of ReasonMax bytes, a reopen with no yes and no note, the owner's words clipped.
	owner, _, svc, transport := workWorld(t)
	svc.res = WorkActResult{State: "going", Line: "W-3 reopened"}

	_, err := owner.WorkAct(putCtx(t), transport, "worker", TerminalRequest{Crew: "ops", ID: "W-3", Action: WorkReopen, Session: "terminal"})
	require.NoError(t, err)

	svc.res = WorkActResult{State: "done", Line: "W-3 done"}
	req := goodWork()
	req.Text, req.Answer = strings.Repeat("n", ReasonMax), WorkAnswer(long+"\nmore")
	_, err = owner.WorkAct(putCtx(t), transport, "worker", req)
	require.NoError(t, err)
	assert.Len(t, svc.seen(), 2)
}

// The owner's node sends work/act only to a node whose hello on this session said work_act, signed: an older one is told nothing,
// and the owner is told to update it. The node's own side refuses a caller that did not say it.
func TestWorkActNeedsCapability(t *testing.T) {
	owner := newOwner(t, "owner")
	old := enroll(t, owner, "old")
	addPeer(t, owner, "old")

	transport, sent := oldNode(t, old, nil)

	_, err := owner.WorkAct(putCtx(t), transport, "old", goodWork())
	require.ErrorContains(t, err, "old runs a zmina that takes no work writes over the mesh: update zmina there (zmina work done old/ops/W-3 needs it)")
	assert.Empty(t, sent(), "not a frame of the write left this node")

	transport, sent = oldNode(t, old, func(h *wire) { h.WorkAct = true })

	_, err = owner.WorkAct(putCtx(t), transport, "old", goodWork())
	require.ErrorContains(t, err, "unauthenticated work_act")
	assert.Empty(t, sent())

	// The word is said both ways and kept in the book of each.
	owner2, worker, _, transport2 := workWorld(t)
	_, err = owner2.WorkAct(putCtx(t), transport2, "worker", goodWork())
	require.NoError(t, err)

	assert.True(t, peerNamed(t, owner2, "worker").WorkAct, "the owner's book says the worker takes work/act")
	assert.True(t, peerNamed(t, worker, "owner").WorkAct, "the worker's book says the owner sends it")

	// A caller that did not say work_act is refused by the node, though the owner signed the request bound to it.
	svc := &workService{}
	client, server := net.Pipe()
	require.NoError(t, client.SetDeadline(time.Now().Add(5*time.Second)))

	go func() {
		defer func() { _ = server.Close() }()
		_ = worker.ServeTerminals(context.Background(), server, (&inbox{}).deliver, time.Now, svc.services(), nil)
	}()

	c := newConn(client)
	challenge, err := nonce()
	require.NoError(t, err)
	require.NoError(t, c.send(wire{Op: "hello", V: protocolVersion, Cert: &owner2.Cert, Nonce: challenge, TerminalV2: true}))

	hi, err := c.expect("hello")
	require.NoError(t, err)
	assert.True(t, hi.WorkAct, "the node says work_act")
	assert.True(t, ed25519.Verify(worker.Cert.Key, workActCapabilityMessage("server", challenge), hi.WorkActSig))
	require.NoError(t, c.send(wire{Op: "auth", Sig: ed25519.Sign(owner2.Key, helloMessage("client", hi.Nonce)),
		TerminalV2Sig: ed25519.Sign(owner2.Key, terminalV2CapabilityMessage("client", hi.Nonce))}))
	_, err = c.expect("ok")
	require.NoError(t, err)

	key, err := readKey(filepath.Join(owner2.Dir, "owner.key"))
	require.NoError(t, err)

	req := goodWork()
	req.To, req.From, req.NotAfter = "worker", owner2.Cert.Key, time.Now().Add(requestLife).Unix()
	req.Sig = ed25519.Sign(key, terminalMessageV2("work/act", hi.Cert.Key, hi.Nonce, req))
	require.NoError(t, c.send(wire{Op: "work/act", Terminal: &req}))

	var w wire
	require.NoError(t, c.dec.Decode(&w))
	assert.Equal(t, "err", w.Op)
	assert.Contains(t, w.Err, "needs both nodes to say work_act")
	assert.Empty(t, svc.seen())
}

// A node of an older zmina that gets the op all the same (a capability said by mistake, a hand-made client) refuses it from its op
// switch, before any service: the owner is told the node's refusal, not that a receipt is missing.
func TestWorkActUnknownOpWritesNothing(t *testing.T) {
	owner := newOwner(t, "owner")
	old := enroll(t, owner, "old")
	addPeer(t, owner, "old")

	transport, sent := oldNodeSigning(t, old, func(h *wire, callerNonce []byte) {
		h.WorkAct, h.WorkActSig = true, old.workActSig("server", callerNonce)
	})

	_, err := owner.WorkAct(putCtx(t), transport, "old", goodWork())
	require.ErrorContains(t, err, `unknown op "work/act"`)
	assert.NotErrorAs(t, err, new(*WorkNoReceipt), "the node refused it: nothing was written")
	assert.Equal(t, []string{"work/act"}, sent())
}

// A node whose service is not wired answers that closing a work from another node is unavailable, and opens no terminal.
func TestWorkActUnwiredService(t *testing.T) {
	owner, _, svc, transport := workWorld(t)

	transport.services["worker"] = &TerminalServices{Open: svc.services().Open}

	_, err := owner.WorkAct(putCtx(t), transport, "worker", goodWork())
	require.ErrorContains(t, err, "closing a work from another node is unavailable; update zmina on this node")
	assert.NotErrorAs(t, err, new(*WorkNoReceipt))

	transport.services["worker"] = nil

	_, err = owner.WorkAct(putCtx(t), transport, "worker", goodWork())
	require.ErrorContains(t, err, "no terminal service")

	svc.mu.Lock()
	defer svc.mu.Unlock()
	assert.Zero(t, svc.opens)
	assert.Empty(t, svc.calls)
}
