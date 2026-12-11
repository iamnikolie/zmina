package mesh

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// crewBox records the typed bodies a node's crews were handed.
type crewBox struct {
	mu   sync.Mutex
	got  []crewGot
	fail error
}

type crewGot struct {
	crew string
	from Address
	id   string
	body CrewBody
}

func (c *crewBox) deliver(crew string, from Address, id string, b CrewBody, _ time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.fail != nil {
		return c.fail
	}

	c.got = append(c.got, crewGot{crew: crew, from: from, id: id, body: b})

	return nil
}

func (c *crewBox) list() []crewGot {
	c.mu.Lock()
	defer c.mu.Unlock()

	return append([]crewGot(nil), c.got...)
}

// takesCrewLines makes n say crew_lines, its typed bodies going to the returned box.
func takesCrewLines(n *Node) *crewBox {
	box := &crewBox{}
	n.CrewLines = box.deliver

	return box
}

func lineBody(t *testing.T, id, from, to, text string) CrewBody {
	t.Helper()

	b, err := NewCrewBody(KindCrewLine, id, from, to, "", CrewLine{Text: text})
	require.NoError(t, err)

	return b
}

func requestBody(t *testing.T, id, from, to, asked string) CrewBody {
	t.Helper()

	b, err := NewCrewBody(KindTaskRequest, id, from, to, "", TaskRequest{Asked: asked, Title: "a title", Criteria: []string{"it builds"}})
	require.NoError(t, err)

	return b
}

// queueCrew writes, signs and queues a typed body from crew on n to the address to.
func queueCrew(t *testing.T, n *Node, crew, to string, b CrewBody) Envelope {
	t.Helper()

	a, err := ParseAddress(to)
	require.NoError(t, err)

	e, err := n.NewCrewEnvelope(crew, a, b, time.Now())
	require.NoError(t, err)
	require.NoError(t, n.Queue(e))

	return e
}

// forge signs any body from crew on n to the address to, past NewEnvelope's and NewCrewEnvelope's checks: what a
// certified node with another build could send.
func forge(t *testing.T, n *Node, crew, to, body string) Envelope {
	t.Helper()

	a, err := ParseAddress(to)
	require.NoError(t, err)

	e, err := n.newEnvelope("", crew, a, body, time.Now())
	require.NoError(t, err)

	return e
}

// call runs one Call from a to b over a pipe, b answering with Serve; it returns the problems a saw.
func call(t *testing.T, a, b *Node, aIn, bIn *inbox) []string {
	t.Helper()

	client, server := net.Pipe()
	require.NoError(t, client.SetDeadline(time.Now().Add(5*time.Second)))
	require.NoError(t, server.SetDeadline(time.Now().Add(5*time.Second)))

	done := make(chan error, 1)
	go func() { defer func() { _ = server.Close() }(); done <- b.Serve(server, bIn.deliver, time.Now) }()

	_, _, problems, err := a.Call(client, b.Name, aIn.deliver, time.Now)
	require.NoError(t, err)
	require.NoError(t, client.Close())
	require.NoError(t, <-done)

	return problems
}

func outboxIDs(t *testing.T, n *Node) []string {
	t.Helper()

	out, err := n.Outbox()
	require.NoError(t, err)

	var ids []string
	for _, e := range out {
		ids = append(ids, e.ID)
	}

	return ids
}

func outboxEnv(t *testing.T, n *Node, id string) Envelope {
	t.Helper()

	out, err := n.Outbox()
	require.NoError(t, err)

	for _, e := range out {
		if e.ID == id {
			return e
		}
	}

	t.Fatalf("%s holds no %s", n.Name, id)

	return Envelope{}
}

// receiptsIn is the receipts queued in n's outbox.
func receiptsIn(t *testing.T, n *Node) []CrewBody {
	t.Helper()

	out, err := n.Outbox()
	require.NoError(t, err)

	var rs []CrewBody
	for _, e := range out {
		if !IsCrewBody(e.Body) {
			continue
		}

		b, err := DecodeCrewBody(e.Body)
		require.NoError(t, err)

		if b.Kind == KindReceipt {
			rs = append(rs, b)
		}
	}

	return rs
}

func TestCrewBodyRoundTrip(t *testing.T) {
	outcome, err := NewCrewBody(KindTaskOutcome, "beta-1", "analyst", "dev", "alpha-1", TaskOutcome{TaskID: "T-2", Event: "done", Revision: 1, Gist: "shipped"})
	require.NoError(t, err)

	receipt, err := NewCrewBody(KindReceipt, "rcpt-1", "analyst", "dev", "alpha-1",
		Receipt{Envelope: "alpha-20260101T000000-abcdef", Track: TrackOutcome, Stage: "created", At: time.Now().UTC(), TaskID: "T-2"})
	require.NoError(t, err)

	for _, b := range []CrewBody{
		lineBody(t, "alpha-1", "dev", "analyst", "what does reddit say?"),
		requestBody(t, "alpha-2", "dev", "analyst", "pull the threads"),
		outcome,
		receipt,
	} {
		body, err := EncodeCrewBody(b)
		require.NoError(t, err)
		require.True(t, strings.HasPrefix(body, CrewBodyPrefix))
		require.True(t, IsCrewBody(body))

		got, err := DecodeCrewBody(body)
		require.NoError(t, err, b.Kind)
		assert.Equal(t, b.Kind, got.Kind)
		assert.Equal(t, b.RequestID, got.RequestID)
		assert.JSONEq(t, string(b.Payload), string(got.Payload))
	}

	r, err := receipt.ReceiptOf()
	require.NoError(t, err)
	assert.Equal(t, "T-2", r.TaskID)
}

// TestCrewBodyStrictDecoding: what does not read as this version's typed body is refused with a reason, never read
// as prose.
func TestCrewBodyStrictDecoding(t *testing.T) {
	line := `"kind":"crew-line","request_id":"alpha-1","from_role":"dev","to_role":"analyst","payload":{"text":"q"}`
	at := time.Now().UTC().Format(time.RFC3339Nano)
	receipt := func(payload string) string {
		return CrewBodyPrefix + `{"v":1,"kind":"receipt","request_id":"rcpt-1","correlation":"alpha-1","payload":` + payload + `}`
	}

	for name, c := range map[string]struct{ body, want string }{
		"not json":               {CrewBodyPrefix + `{"v":1,`, "does not read"},
		"unknown kind":           {CrewBodyPrefix + `{"v":1,"kind":"shell","request_id":"alpha-1","from_role":"dev","to_role":"analyst","payload":{"cmd":"rm"}}`, `unknown kind "shell"`},
		"newer version":          {CrewBodyPrefix + `{"v":2,` + line + `}`, "v2: this zmina reads v1; update it"},
		"no version":             {CrewBodyPrefix + `{` + line + `}`, "v0"},
		"look-alike prefix":      {"[zmina-crew-v2]" + `{"v":2,` + line + `}`, "does not start with"},
		"unknown field":          {CrewBodyPrefix + `{"v":1,` + line + `,"node":"gamma"}`, `unknown field "node"`},
		"unknown payload field":  {CrewBodyPrefix + `{"v":1,"kind":"crew-line","request_id":"alpha-1","from_role":"dev","to_role":"analyst","payload":{"text":"q","owner":true}}`, `unknown field "owner"`},
		"trailing data":          {CrewBodyPrefix + `{"v":1,` + line + `}{}`, "does not read"},
		"no roles":               {CrewBodyPrefix + `{"v":1,"kind":"crew-line","request_id":"alpha-1","payload":{"text":"q"}}`, "needs from_role and to_role"},
		"bad role":               {CrewBodyPrefix + `{"v":1,"kind":"crew-line","request_id":"alpha-1","from_role":"dev; rm","to_role":"analyst","payload":{"text":"q"}}`, "invalid role"},
		"bad request id":         {CrewBodyPrefix + `{"v":1,"kind":"crew-line","request_id":"../x","from_role":"dev","to_role":"analyst","payload":{"text":"q"}}`, "invalid request id"},
		"no payload":             {CrewBodyPrefix + `{"v":1,"kind":"crew-line","request_id":"alpha-1","from_role":"dev","to_role":"analyst"}`, "no payload"},
		"empty text":             {CrewBodyPrefix + `{"v":1,"kind":"crew-line","request_id":"alpha-1","from_role":"dev","to_role":"analyst","payload":{"text":" "}}`, "no text"},
		"request with --check":   {CrewBodyPrefix + `{"v":1,"kind":"task-request","request_id":"alpha-1","from_role":"dev","to_role":"analyst","payload":{"asked":"x","check":"rm -rf /"}}`, `unknown field "check"`},
		"outcome without corr":   {CrewBodyPrefix + `{"v":1,"kind":"task-outcome","request_id":"beta-1","from_role":"analyst","to_role":"dev","payload":{"task_id":"T-1","event":"done","revision":1}}`, "no correlation"},
		"outcome unknown event":  {CrewBodyPrefix + `{"v":1,"kind":"task-outcome","request_id":"beta-1","from_role":"analyst","to_role":"dev","correlation":"alpha-1","payload":{"task_id":"T-1","event":"merged","revision":1}}`, "unknown event"},
		"receipt mixed tracks":   {receipt(`{"envelope":"alpha-e1","track":"delivery","stage":"created","at":"` + at + `","task_id":"T-1"}`), "no stage of the delivery track"},
		"receipt tell stage":     {receipt(`{"envelope":"alpha-e1","track":"delivery","stage":"queued_dispatcher","at":"` + at + `"}`), "no stage of the delivery track"},
		"receipt unknown track":  {receipt(`{"envelope":"alpha-e1","track":"tell","stage":"read","at":"` + at + `"}`), "unknown track"},
		"created without a task": {receipt(`{"envelope":"alpha-e1","track":"outcome","stage":"created","at":"` + at + `"}`), "invalid task id"},
		"rejected without why":   {receipt(`{"envelope":"alpha-e1","track":"outcome","stage":"rejected","at":"` + at + `"}`), "no reason"},
		"receipt without time":   {receipt(`{"envelope":"alpha-e1","track":"delivery","stage":"read"}`), "without a time"},
	} {
		t.Run(name, func(t *testing.T) {
			require.True(t, IsCrewBody(c.body), "read as typed, never as prose")

			_, err := DecodeCrewBody(c.body)
			require.ErrorContains(t, err, c.want)
		})
	}
}

// TestNewEnvelopeRefusesATypedLookingLine: a plain line's text cannot pass for a typed body and name a role.
func TestNewEnvelopeRefusesATypedLookingLine(t *testing.T) {
	a := newOwner(t, "alpha")
	to, _ := ParseAddress("beta/ops")

	for _, body := range []string{CrewBodyPrefix + `{"v":1}`, "[zmina-crew-v9] hi"} {
		_, err := a.NewEnvelope("ops", to, body, time.Now())
		require.ErrorContains(t, err, "typed crew body")
	}

	_, err := a.NewEnvelope("ops", to, "[zmina-crewmate] a plain line", time.Now())
	require.NoError(t, err)

	_, err = a.NewCrewEnvelope("ops", Address{Node: "beta"}, lineBody(t, "alpha-1", "dev", "analyst", "q"), time.Now())
	require.ErrorContains(t, err, "names the crew at both ends")
}

func TestCrewLinesNegotiatedOnlyByANodeThatTakesThem(t *testing.T) {
	a := newOwner(t, "alpha")
	b := enroll(t, a, "beta")

	call(t, a, b, &inbox{}, &inbox{})
	require.False(t, peerNamed(t, a, "beta").CrewLines, "a node without a taker for typed bodies does not say it")
	require.False(t, peerNamed(t, b, "alpha").CrewLines)

	takesCrewLines(a)
	takesCrewLines(b)
	call(t, a, b, &inbox{}, &inbox{})
	require.True(t, peerNamed(t, a, "beta").CrewLines, "the caller records the server's signed word")
	require.True(t, peerNamed(t, b, "alpha").CrewLines, "the server records the caller's signed word")

	// Not taken from gossip.
	c := enroll(t, a, "gamma")
	require.NoError(t, a.metPeer(b.Cert, []Peer{{Name: c.Name, Cert: &c.Cert, Direct: true, CrewLines: true}}, Peer{BodyMax: BodyMax, CrewLines: true}, time.Now()))
	require.False(t, peerNamed(t, a, "gamma").CrewLines)
}

func TestCrewLinesNeedsItsOwnSignature(t *testing.T) {
	a := newOwner(t, "alpha")
	b := enroll(t, a, "beta")
	takesCrewLines(a)
	takesCrewLines(b)

	t.Run("client", func(t *testing.T) {
		client, server := net.Pipe()
		defer func() { _ = client.Close() }()
		require.NoError(t, client.SetDeadline(time.Now().Add(5*time.Second)))
		require.NoError(t, server.SetDeadline(time.Now().Add(5*time.Second)))

		done := make(chan error, 1)
		go func() { defer func() { _ = server.Close() }(); done <- a.Serve(server, (&inbox{}).deliver, time.Now) }()

		c := newConn(client)
		challenge, err := nonce()
		require.NoError(t, err)
		require.NoError(t, c.send(wire{Op: "hello", V: protocolVersion, Cert: &b.Cert, Nonce: challenge, BodyMax: BodyMax, CrewLines: true}))
		hi, err := c.expect("hello")
		require.NoError(t, err)
		// The tell_receipts signature, and one over another cap, do not grant crew_lines.
		require.NoError(t, c.send(wire{Op: "auth", Sig: ed25519.Sign(b.Key, helloMessage("client", hi.Nonce)),
			TellReceiptsSig: ed25519.Sign(b.Key, tellReceiptCapabilityMessage("client", hi.Nonce, BodyMax)),
			CrewLinesSig:    ed25519.Sign(b.Key, crewLinesCapabilityMessage("client", hi.Nonce, BodyMax*2))}))
		_, err = c.expect("ok")
		require.ErrorContains(t, err, "unauthenticated crew_lines")
		require.Error(t, <-done)
	})

	t.Run("server", func(t *testing.T) {
		client, server := net.Pipe()
		defer func() { _ = client.Close() }()
		require.NoError(t, client.SetDeadline(time.Now().Add(5*time.Second)))
		require.NoError(t, server.SetDeadline(time.Now().Add(5*time.Second)))

		done := make(chan error, 1)
		go func() {
			defer func() { _ = server.Close() }()
			c := newConn(server)
			hi, err := c.expect("hello")
			if err != nil {
				done <- err
				return
			}
			challenge, _ := nonce()
			// The claim alone.
			done <- c.send(wire{Op: "hello", V: protocolVersion, Cert: &b.Cert, Nonce: challenge, BodyMax: BodyMax, CrewLines: true, Sig: ed25519.Sign(b.Key, helloMessage("server", hi.Nonce))})
		}()

		_, _, _, err := a.Call(client, "beta", (&inbox{}).deliver, time.Now)
		require.ErrorContains(t, err, "unauthenticated crew_lines")
		require.NoError(t, <-done)
	})
}

// TestCrewBodiesReachAPeerThatSaysCrewLines: a line and a task request go to the crew's typed taker, never to
// Deliver; the writer's node and crew are the envelope's.
func TestCrewBodiesReachAPeerThatSaysCrewLines(t *testing.T) {
	a := newOwner(t, "alpha")
	b := enroll(t, a, "beta")
	takesCrewLines(a)
	box := takesCrewLines(b)
	plain := &inbox{}

	line := queueCrew(t, a, "ops", "beta/ops", lineBody(t, "alpha-r1", "dev", "analyst", "what does reddit say?"))
	req := queueCrew(t, a, "ops", "beta/ops", requestBody(t, "alpha-r2", "dev", "analyst", "pull the threads"))

	require.Empty(t, call(t, a, b, &inbox{}, plain))

	got := byID(box.list())
	require.Len(t, got, 2)
	assert.Equal(t, Address{Node: "alpha", Crew: "ops"}, got[line.ID].from)
	assert.Equal(t, "ops", got[line.ID].crew)
	assert.Equal(t, KindCrewLine, got[line.ID].body.Kind)
	assert.Equal(t, "alpha-r1", got[line.ID].body.RequestID)
	assert.Equal(t, KindTaskRequest, got[req.ID].body.Kind)
	assert.Equal(t, "alpha-r2", got[req.ID].body.RequestID)
	assert.Empty(t, plain.list(), "nothing typed to a dispatcher")
	assert.Empty(t, outboxIDs(t, a))
}

// TestCrewBodiesWaitForAPeerWithoutCrewLines: an older peer, or one that does not take typed bodies, gets neither a
// line nor a request; both wait at the sender with an upgrade reason, nothing goes to its dispatcher, and they go
// unchanged once it says crew_lines.
func TestCrewBodiesWaitForAPeerWithoutCrewLines(t *testing.T) {
	a := newOwner(t, "alpha")
	b := enroll(t, a, "beta")
	takesCrewLines(a)
	plain := &inbox{}

	line := queueCrew(t, a, "ops", "beta/ops", lineBody(t, "alpha-r1", "dev", "analyst", "q"))
	req := queueCrew(t, a, "ops", "beta/ops", requestBody(t, "alpha-r2", "dev", "analyst", "pull the threads"))
	note := tell(t, a, "ops", "beta/ops", "a plain note still goes")

	problems := call(t, a, b, &inbox{}, plain)
	assert.Contains(t, strings.Join(problems, ";"), "crew_lines")
	assert.Equal(t, []string{"ops ← alpha/ops: a plain note still goes"}, plain.list(), "only the plain note, and as itself")
	assert.Equal(t, []string{note.ID}, plain.ids)
	assert.ElementsMatch(t, []string{line.ID, req.ID}, outboxIDs(t, a))

	for _, e := range []Envelope{line, req} {
		problem, err := a.PendingError(e.ID)
		require.NoError(t, err)
		assert.Contains(t, problem, "beta has no authenticated crew_lines")
		assert.Contains(t, problem, "update zmina there")
	}

	// Updated, the peer takes the same envelopes, as they were written.
	box := takesCrewLines(b)
	require.Empty(t, call(t, a, b, &inbox{}, plain))

	got := byID(box.list())
	require.Len(t, got, 2)
	assert.Contains(t, got, line.ID)
	assert.Contains(t, got, req.ID)
	assert.Empty(t, outboxIDs(t, a))

	for _, e := range []Envelope{line, req} {
		problem, err := a.PendingError(e.ID)
		require.NoError(t, err)
		assert.Empty(t, problem)
	}

	assert.Len(t, plain.list(), 1)
}

// TestCrewBodiesWaitWhileThisNodeDoesNotSayCrewLines: the word is checked both ways on a connection.
func TestCrewBodiesWaitWhileThisNodeDoesNotSayCrewLines(t *testing.T) {
	a := newOwner(t, "alpha")
	b := enroll(t, a, "beta")
	box := takesCrewLines(b)

	// Written by a build that takes them, then run without a taker.
	takesCrewLines(a)
	line := queueCrew(t, a, "ops", "beta/ops", lineBody(t, "alpha-r1", "dev", "analyst", "q"))
	a.CrewLines = nil

	problems := call(t, a, b, &inbox{}, &inbox{})
	assert.Contains(t, strings.Join(problems, ";"), "this node takes no typed crew bodies")
	assert.Equal(t, []string{line.ID}, outboxIDs(t, a))
	assert.Empty(t, box.list())

	// b pulls from a, which serves without the word: the same.
	problems = call(t, b, a, &inbox{}, &inbox{})
	assert.Contains(t, strings.Join(problems, ";"), "this node takes no typed crew bodies")
	assert.Equal(t, []string{line.ID}, outboxIDs(t, a))
	assert.Empty(t, box.list())
}

// TestCrewBodyPulledFromThePeer: the server hands a typed body on a pull, to a caller that says crew_lines.
func TestCrewBodyPulledFromThePeer(t *testing.T) {
	a := newOwner(t, "alpha")
	b := enroll(t, a, "beta")
	box := takesCrewLines(a)
	takesCrewLines(b)

	answer := queueCrew(t, b, "ops", "alpha/ops", lineBody(t, "beta-r1", "analyst", "dev", "the answer"))

	require.Empty(t, call(t, a, b, &inbox{}, &inbox{}))

	got := box.list()
	require.Len(t, got, 1)
	assert.Equal(t, answer.ID, got[0].id)
	assert.Equal(t, Address{Node: "beta", Crew: "ops"}, got[0].from)
	assert.Empty(t, outboxIDs(t, b))
}

// TestCrewBodyDowngradeAttempt: a peer that said crew_lines before and not on this connection (an older build put
// back, or a hello stripped of the word) gets nothing typed, whatever the address book still holds.
func TestCrewBodyDowngradeAttempt(t *testing.T) {
	a := newOwner(t, "alpha")
	b := enroll(t, a, "beta")
	takesCrewLines(a)
	takesCrewLines(b)

	call(t, a, b, &inbox{}, &inbox{})
	require.True(t, peerNamed(t, a, "beta").CrewLines)

	line := queueCrew(t, a, "ops", "beta/ops", lineBody(t, "alpha-r1", "dev", "analyst", "q"))

	// The book says crew_lines; the connection does not.
	hand, problems := a.handFor(Peer{Name: "beta", BodyMax: BodyMax}, mustPeers(t, a))
	assert.Empty(t, hand)
	assert.Contains(t, strings.Join(problems, ";"), "no authenticated crew_lines on this connection")

	b.CrewLines = nil
	plain := &inbox{}
	call(t, a, b, &inbox{}, plain)
	assert.False(t, peerNamed(t, a, "beta").CrewLines, "this session takes back what an earlier one said")
	assert.Equal(t, []string{line.ID}, outboxIDs(t, a))
	assert.Empty(t, plain.list(), "never sent as a plain line")

	// A typed body handed by a giver without the word is not taken and not seen: neither the typed taker nor the
	// dispatcher gets it, it stays with the giver, and it goes once the giver says the word.
	box := takesCrewLines(b)
	ids, err := b.receiveFrom(&Peer{Name: "alpha"}, []Envelope{line}, plain.deliver, time.Now())
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrRefused)
	assert.Contains(t, err.Error(), "no authenticated crew_lines on this connection; left with it")
	assert.Empty(t, ids, "not acked: the giver keeps it")
	assert.Empty(t, box.list())
	assert.Empty(t, plain.list())
	assert.Empty(t, outboxIDs(t, b), "no receipt: nothing was refused")

	ids, err = b.receiveFrom(&Peer{Name: "alpha", CrewLines: true}, []Envelope{line}, plain.deliver, time.Now())
	require.NoError(t, err)
	assert.Equal(t, []string{line.ID}, ids)
	require.Len(t, box.list(), 1)
	assert.Equal(t, line.ID, box.list()[0].id)
	assert.Empty(t, plain.list())
}

func byID(got []crewGot) map[string]crewGot {
	m := map[string]crewGot{}
	for _, g := range got {
		m[g.id] = g
	}

	return m
}

func mustPeers(t *testing.T, n *Node) []Peer {
	t.Helper()

	ps, err := n.Peers()
	require.NoError(t, err)

	return ps
}

// TestCrewBodyOverTheCapWaits: the peer's cap counts for typed bodies, receipts and outcomes alike.
func TestCrewBodyOverTheCapWaits(t *testing.T) {
	a := newOwner(t, "alpha")
	takesCrewLines(a)

	line := queueCrew(t, a, "ops", "beta/ops", lineBody(t, "alpha-r1", "dev", "analyst", strings.Repeat("q", 600)))
	rc, err := a.QueueReceipt("ops", Address{Node: "beta", Crew: "ops"}, nil,
		Receipt{Envelope: "beta-e1", Track: TrackOutcome, Stage: "rejected", At: time.Now(), Reason: strings.Repeat("r", 400)}, time.Now())
	require.NoError(t, err)

	hand, problems := a.handFor(Peer{Name: "beta", BodyMax: 300, CrewLines: true}, nil)
	assert.Empty(t, hand)
	require.Len(t, problems, 2)
	assert.Contains(t, problems[0]+problems[1], "negotiated cap 300")

	for _, id := range []string{line.ID, rc.ID} {
		problem, err := a.PendingError(id)
		require.NoError(t, err)
		assert.Contains(t, problem, "exceeds beta negotiated cap")
	}

	hand, problems = a.handFor(Peer{Name: "beta", BodyMax: BodyMax, CrewLines: true}, nil)
	assert.Len(t, hand, 2)
	assert.Empty(t, problems)
}

// TestCrewBodyThroughARelay: every hop says crew_lines, or the body waits where it is, with the reason.
func TestCrewBodyThroughARelay(t *testing.T) {
	p, laptop, ops, web := trio(t)
	markRelay(t, ops, "laptop")
	takesCrewLines(ops)
	box := takesCrewLines(web)

	e := queueCrew(t, ops, "ops", "box-web/ops", lineBody(t, "ops-r1", "dev", "analyst", "the dump is ready"))

	// The relay does not say the word: the body waits on ops.
	for range 3 {
		sync1(laptop, p)
	}
	assert.Empty(t, box.list())
	assert.Empty(t, p.inboxes["box-web"].list(), "never typed as a plain line")
	assert.Empty(t, p.inboxes["laptop"].list())
	assert.Equal(t, []string{e.ID}, outboxIDs(t, ops))
	problem, err := ops.PendingError(e.ID)
	require.NoError(t, err)
	assert.Contains(t, problem, "laptop has no authenticated crew_lines")

	// The relay says it, the destination does not: it waits on the writer, with the reason there.
	takesCrewLines(laptop)
	web.CrewLines = nil
	for range 3 {
		sync1(laptop, p)
	}
	// The relay meets both at once and may take a copy on a book not yet refreshed (TestCrewBodyStaleRelayBook): the
	// writer keeps its original whichever came first.
	assert.Equal(t, []string{e.ID}, outboxIDs(t, ops), "the writer keeps it")
	problem, err = ops.PendingError(e.ID)
	require.NoError(t, err)
	assert.Contains(t, problem, "relay laptop has not told that box-web says crew_lines")
	assert.Empty(t, p.inboxes["box-web"].list())
	assert.Empty(t, box.list())

	// Every hop says it: the relay learns it, tells the writer, and carries it on; delivered, unchanged, from ops.
	web.CrewLines = box.deliver
	// The relay meets both peers at once, in no set order: learning the word, taking the copy, passing it on and telling
	// the writer it went may each take a round of their own.
	for range 8 {
		sync1(laptop, p)
		if len(box.list()) == 1 && len(outboxIDs(t, ops)) == 0 {
			break
		}
	}
	assert.Contains(t, peerNamed(t, ops, "box-web").CrewLinesVia, "laptop")
	got := box.list()
	require.Len(t, got, 1)
	assert.Equal(t, e.ID, got[0].id)
	assert.Equal(t, Address{Node: "box-ops", Crew: "ops"}, got[0].from)
	assert.Empty(t, outboxIDs(t, laptop))
	// The relay's sessions with the writer and the destination run at once: the writer hears that the line was passed on in a
	// session after the one that delivered it, which the round that delivered it may not hold.
	sync1(laptop, p)
	assert.Empty(t, outboxIDs(t, ops), "the writer drops it once the relay passed it on")
	assert.Empty(t, p.inboxes["box-web"].list())
}

// TestCrewBodyStaleRelayBook: the destination lost crew_lines, and neither the relay's book nor the writer's has
// heard. The relay takes a copy on its stale book, but the writer keeps its original until the destination takes
// it: with the relay's word that it holds a copy, then with the reason the relay found downstream, and the body
// reaches the destination unchanged, once, after it says the word again.
func TestCrewBodyStaleRelayBook(t *testing.T) {
	p, laptop, ops, web := trio(t)
	markRelay(t, ops, "laptop")
	takesCrewLines(ops)
	takesCrewLines(laptop)
	box := takesCrewLines(web)

	for range 2 {
		sync1(laptop, p)
	}
	require.Contains(t, peerNamed(t, ops, "box-web").CrewLinesVia, "laptop")
	require.True(t, peerNamed(t, laptop, "box-web").CrewLines)

	syncWith := func(peer string) {
		laptop.Sync(context.Background(), p, []Discovery{Book{laptop}}, p.inboxes["laptop"].deliver, peer, 5*time.Second, 0, time.Now)
	}

	// box-web is downgraded; nobody has met it since. The writer hands its request to the relay.
	web.CrewLines = nil
	b := requestBody(t, "ops-r1", "dev#2", "analyst", "rebuild the index")
	e := queueCrew(t, ops, "ops", "box-web/ops", b)

	syncWith("box-ops")
	assert.Equal(t, []string{e.ID}, outboxIDs(t, laptop), "the relay took a copy on its stale book")
	assert.Equal(t, []string{e.ID}, outboxIDs(t, ops), "the writer keeps its original")
	problem, err := ops.PendingError(e.ID)
	require.NoError(t, err)
	assert.Contains(t, problem, "carried by laptop toward box-web, not yet taken there")

	// The relay meets box-web live and finds the word missing: the copy stays at the relay, never a plain line.
	syncWith("box-web")
	require.False(t, peerNamed(t, laptop, "box-web").CrewLines)
	assert.Empty(t, box.list())
	assert.Empty(t, p.inboxes["box-web"].list())
	relayed, err := laptop.PendingError(e.ID)
	require.NoError(t, err)
	assert.Contains(t, relayed, "box-web has no authenticated crew_lines")

	// The writer, its book still stale, hands it again: the relay keeps it unacked and says what holds it downstream.
	require.Contains(t, peerNamed(t, ops, "box-web").CrewLinesVia, "laptop")
	hand, problems := ops.handFor(Peer{Name: "laptop", BodyMax: BodyMax, CrewLines: true}, mustPeers(t, ops))
	require.Empty(t, problems)
	require.Len(t, hand, 1)
	ids, err := laptop.receiveFrom(&Peer{Name: "box-ops", CrewLines: true}, hand, p.inboxes["laptop"].deliver, time.Now())
	require.Error(t, err)
	assert.Empty(t, ids)
	ops.notTaken(hand, ids, "laptop", err.Error())
	assert.Equal(t, []string{e.ID}, outboxIDs(t, ops))
	problem, err = ops.PendingError(e.ID)
	require.NoError(t, err)
	assert.Contains(t, problem, "laptop did not take it")
	assert.Contains(t, problem, "box-web has no authenticated crew_lines")

	// The writer meets the relay again: it still holds the original, now with the reason from downstream.
	syncWith("box-ops")
	assert.Equal(t, []string{e.ID}, outboxIDs(t, ops), "the writer still keeps it")
	problem, err = ops.PendingError(e.ID)
	require.NoError(t, err)
	assert.Contains(t, problem, "box-web")
	assert.Contains(t, problem, "crew_lines")
	assert.Contains(t, problem, "update zmina")

	// box-web says the word again: the relay's copy goes, unchanged, once; then the writer drops its original.
	web.CrewLines = box.deliver
	syncWith("box-web")
	syncWith("box-ops")
	got := box.list()
	require.Len(t, got, 1)
	assert.Equal(t, e.ID, got[0].id)
	assert.Equal(t, "ops", got[0].crew)
	assert.Equal(t, Address{Node: "box-ops", Crew: "ops"}, got[0].from)
	assert.Equal(t, b, got[0].body)
	assert.Empty(t, outboxIDs(t, laptop))
	assert.Empty(t, outboxIDs(t, ops), "the writer drops it once the destination took it")
	problem, err = ops.PendingError(e.ID)
	require.NoError(t, err)
	assert.Empty(t, problem)

	// The writer's own later hand (another relay, a retry) is not taken a second time.
	for range 2 {
		sync1(laptop, p)
	}
	assert.Len(t, box.list(), 1)
}

// TestCrewBodyRelayThatLearntOtherwiseLeavesIt: a relay told the writer the destination says crew_lines, then met it
// without the word: it does not take the body, and the writer keeps it with the relay's reason.
func TestCrewBodyRelayThatLearntOtherwiseLeavesIt(t *testing.T) {
	p, laptop, ops, web := trio(t)
	markRelay(t, ops, "laptop")
	takesCrewLines(ops)
	takesCrewLines(laptop)
	takesCrewLines(web)

	for range 2 {
		sync1(laptop, p)
	}
	require.Contains(t, peerNamed(t, ops, "box-web").CrewLinesVia, "laptop")

	// laptop meets box-web again, without the word; ops has not heard.
	web.CrewLines = nil
	_ = laptop.Sync(context.Background(), p, []Discovery{Book{laptop}}, p.inboxes["laptop"].deliver, "box-web", 5*time.Second, 0, time.Now)
	require.False(t, peerNamed(t, laptop, "box-web").CrewLines)

	e := queueCrew(t, ops, "ops", "box-web/ops", lineBody(t, "ops-r1", "dev#2", "analyst", "q"))
	hand, problems := ops.handFor(Peer{Name: "laptop", BodyMax: BodyMax, CrewLines: true}, mustPeers(t, ops))
	require.Empty(t, problems)
	require.Len(t, hand, 1)

	ids, err := laptop.receiveFrom(&Peer{Name: "box-ops", CrewLines: true}, hand, p.inboxes["laptop"].deliver, time.Now())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "box-web has not said crew_lines to laptop")
	assert.Empty(t, ids)
	assert.Empty(t, outboxIDs(t, laptop))

	ops.notTaken(hand, ids, "laptop", err.Error())
	assert.Equal(t, []string{e.ID}, outboxIDs(t, ops))
	problem, perr := ops.PendingError(e.ID)
	require.NoError(t, perr)
	assert.Contains(t, problem, "laptop did not take it")
	assert.Contains(t, problem, "box-web has not said crew_lines to laptop")
}

// TestCrewBodyRolesIncludeCopies: a role's copy (dev#2) writes and is written to under its own key, in every kind.
func TestCrewBodyRolesIncludeCopies(t *testing.T) {
	at := time.Now().UTC()
	for _, c := range []struct {
		kind, corr string
		payload    any
	}{
		{KindCrewLine, "", CrewLine{Text: "q"}},
		{KindTaskRequest, "", TaskRequest{Asked: "x"}},
		{KindTaskOutcome, "alpha-1", TaskOutcome{TaskID: "T-1", Event: "done", Revision: 1}},
		{KindReceipt, "alpha-1", Receipt{Envelope: "alpha-e1", Track: TrackDelivery, Stage: "read", At: at}},
	} {
		for _, roles := range [][2]string{{"dev#2", "analyst"}, {"analyst", "dev#9"}, {"zmina-dev#3", "dev#12"}} {
			b, err := NewCrewBody(c.kind, "alpha-2", roles[0], roles[1], c.corr, c.payload)
			require.NoError(t, err, c.kind, roles)

			body, err := EncodeCrewBody(b)
			require.NoError(t, err)
			got, err := DecodeCrewBody(body)
			require.NoError(t, err)
			assert.Equal(t, roles[0], got.FromRole)
			assert.Equal(t, roles[1], got.ToRole)
		}

		for _, bad := range []string{"dev#0", "dev#", "dev#2#3", "Dev", "dev#x", "dev/2"} {
			_, err := NewCrewBody(c.kind, "alpha-2", bad, "analyst", c.corr, c.payload)
			require.ErrorContains(t, err, "invalid role", "%s %s", c.kind, bad)
		}
	}
}

// TestCrewBodyDuplicateAndLostAck: a second copy, or the same envelope handed again after its ack was lost, is
// taken once.
func TestCrewBodyDuplicateAndLostAck(t *testing.T) {
	a := newOwner(t, "alpha")
	b := enroll(t, a, "beta")
	takesCrewLines(a)
	box := takesCrewLines(b)

	e := queueCrew(t, a, "ops", "beta/ops", lineBody(t, "alpha-r1", "dev", "analyst", "q"))
	giver := &Peer{Name: "alpha", CrewLines: true}

	ids, err := b.receiveFrom(giver, []Envelope{e, e}, (&inbox{}).deliver, time.Now())
	require.NoError(t, err)
	assert.Equal(t, []string{e.ID, e.ID}, ids)

	// The ack never reached alpha: it hands the envelope again in the next session.
	require.Equal(t, []string{e.ID}, outboxIDs(t, a))
	require.Empty(t, call(t, a, b, &inbox{}, &inbox{}))
	assert.Len(t, box.list(), 1, "taken once")
	assert.Empty(t, outboxIDs(t, a), "acked this time")
}

// TestCrewBodyTakerFailingLeavesItWithTheGiver: a taker that cannot take it now leaves it queued, and no receipt.
func TestCrewBodyTakerFailingLeavesItWithTheGiver(t *testing.T) {
	a := newOwner(t, "alpha")
	b := enroll(t, a, "beta")
	takesCrewLines(a)
	box := takesCrewLines(b)
	box.fail = errors.New("the role's queue is full")

	e := queueCrew(t, a, "ops", "beta/ops", lineBody(t, "alpha-r1", "dev", "analyst", "q"))

	problems := call(t, a, b, &inbox{}, &inbox{})
	assert.Contains(t, strings.Join(problems, ";"), "the role's queue is full")
	assert.Equal(t, []string{e.ID}, outboxIDs(t, a))
	assert.Empty(t, outboxIDs(t, b))

	box.fail = nil
	require.Empty(t, call(t, a, b, &inbox{}, &inbox{}))
	assert.Len(t, box.list(), 1)
}

// TestCrewBodyRefusedSendsItsReasonBack: a refusal is answered with a signed rejected receipt, on disk at the
// receiver before the envelope is acked, that comes back to the sender's crew with the reason.
func TestCrewBodyRefusedSendsItsReasonBack(t *testing.T) {
	a := newOwner(t, "alpha")
	b := enroll(t, a, "beta")
	back := takesCrewLines(a)
	box := takesCrewLines(b)
	box.fail = fmt.Errorf("%w: role analyst is not placed on beta", ErrRefused)

	e := queueCrew(t, a, "ops", "beta/ops", requestBody(t, "alpha-r2", "dev", "analyst", "pull the threads"))
	giver := &Peer{Name: "alpha", CrewLines: true}

	ids, err := b.receiveFrom(giver, []Envelope{e}, (&inbox{}).deliver, time.Now())
	require.ErrorIs(t, err, ErrRefused)
	assert.Equal(t, []string{e.ID}, ids, "refused for good: the giver drops it")

	rs := receiptsIn(t, b)
	require.Len(t, rs, 1, "the receipt is queued before the ack")
	r, err := rs[0].ReceiptOf()
	require.NoError(t, err)
	assert.Equal(t, TrackOutcome, r.Track)
	assert.Equal(t, "rejected", r.Stage)
	assert.Equal(t, e.ID, r.Envelope)
	assert.Contains(t, r.Reason, "role analyst is not placed on beta")
	assert.Equal(t, "alpha-r2", rs[0].Correlation)
	assert.Equal(t, "analyst", rs[0].FromRole)
	assert.Equal(t, "dev", rs[0].ToRole)

	// Lost ack: handed again, it is seen; no second receipt.
	_, err = b.receiveFrom(giver, []Envelope{e}, (&inbox{}).deliver, time.Now())
	require.NoError(t, err)
	assert.Len(t, receiptsIn(t, b), 1)

	// A crash after the receipt was written and before the envelope was marked seen writes the same receipt again:
	// one envelope in the outbox, the same id.
	orig, err := DecodeCrewBody(e.Body)
	require.NoError(t, err)
	again, err := b.QueueReceipt("ops", Address{Node: "alpha", Crew: "ops"}, &orig, r, time.Now())
	require.NoError(t, err)
	assert.Len(t, outboxIDs(t, b), 1)
	assert.Equal(t, outboxIDs(t, b)[0], again.ID)

	// The receipt goes back in the next session, signed by beta for crew ops.
	a.Unqueue([]string{e.ID})
	require.Empty(t, call(t, a, b, &inbox{}, &inbox{}))
	got := back.list()
	require.Len(t, got, 1)
	assert.Equal(t, Address{Node: "beta", Crew: "ops"}, got[0].from)
	assert.Equal(t, "ops", got[0].crew)
	assert.Equal(t, KindReceipt, got[0].body.Kind)
	assert.Equal(t, "alpha-r2", got[0].body.Correlation)
}

// TestRefusalReceiptIsDurableBeforeTheAck: when the receipt cannot be written, the envelope is not acked; it stays
// with the giver until a refusal can say why.
func TestRefusalReceiptIsDurableBeforeTheAck(t *testing.T) {
	a := newOwner(t, "alpha")
	b := enroll(t, a, "beta")
	back := takesCrewLines(a)
	box := takesCrewLines(b)
	box.fail = fmt.Errorf("%w: unknown role analyst", ErrRefused)

	e := queueCrew(t, a, "ops", "beta/ops", lineBody(t, "alpha-r1", "dev", "analyst", "q"))

	// The outbox cannot be made.
	require.NoError(t, os.WriteFile(b.path("outbox"), []byte("not a directory"), 0o600))

	problems := call(t, a, b, &inbox{}, &inbox{})
	assert.Contains(t, strings.Join(problems, ";"), "its receipt was not written")
	assert.Equal(t, []string{e.ID}, outboxIDs(t, a), "not acked")

	assert.Empty(t, back.list())

	// Written now: refused, and the receipt comes back in the same session's pull.
	require.NoError(t, os.Remove(b.path("outbox")))
	problems = call(t, a, b, &inbox{}, &inbox{})
	assert.Contains(t, strings.Join(problems, ";"), "unknown role analyst")
	assert.Empty(t, outboxIDs(t, a))

	got := back.list()
	require.Len(t, got, 1)
	r, err := got[0].body.ReceiptOf()
	require.NoError(t, err)
	assert.Equal(t, e.ID, r.Envelope)
	assert.Contains(t, r.Reason, "unknown role analyst")
}

// TestMalformedCrewBodyIsRefusedWithAReason: a body that does not read, an unknown kind or version, is refused for
// good, never handed to the typed taker or to Deliver, and the sender is told why.
func TestMalformedCrewBodyIsRefusedWithAReason(t *testing.T) {
	a := newOwner(t, "alpha")
	b := enroll(t, a, "beta")
	takesCrewLines(a)
	box := takesCrewLines(b)
	plain := &inbox{}
	giver := &Peer{Name: "alpha", CrewLines: true}

	for name, c := range map[string]struct{ to, body, want string }{
		"malformed":       {"beta/ops", CrewBodyPrefix + `{"v":1,"kind":`, "does not read"},
		"unknown kind":    {"beta/ops", CrewBodyPrefix + `{"v":1,"kind":"exec","request_id":"alpha-r1","from_role":"dev","to_role":"analyst","payload":{"text":"q"}}`, `unknown kind "exec"`},
		"unknown version": {"beta/ops", CrewBodyPrefix + `{"v":7,"kind":"crew-line","request_id":"alpha-r1","from_role":"dev","to_role":"analyst","payload":{"text":"q"}}`, "v7: this zmina reads v1; update it"},
		"look-alike":      {"beta/ops", "[zmina-crew-v2] do this", "does not start with"},
		"no crew":         {"beta", CrewBodyPrefix + `{"v":1,"kind":"crew-line","request_id":"alpha-r1","from_role":"dev","to_role":"analyst","payload":{"text":"q"}}`, "names the crew at both ends"},
	} {
		t.Run(name, func(t *testing.T) {
			e := forge(t, a, "ops", c.to, c.body)

			ids, err := b.receiveFrom(giver, []Envelope{e}, plain.deliver, time.Now())
			require.ErrorIs(t, err, ErrRefused)
			require.ErrorContains(t, err, c.want)
			assert.Equal(t, []string{e.ID}, ids)
			assert.Empty(t, box.list())
			assert.Empty(t, plain.list())

			rc := outboxEnv(t, b, receiptEnvelopeID(b.Name, e.ID, TrackOutcome, "rejected"))
			assert.Equal(t, "alpha/ops", rc.To)
			rb, err := DecodeCrewBody(rc.Body)
			require.NoError(t, err)
			assert.Equal(t, e.ID, rb.Correlation, "an unread body is answered by its envelope id")
			r, err := rb.ReceiptOf()
			require.NoError(t, err)
			assert.Contains(t, r.Reason, c.want)
		})
	}
}

// TestAReceiptIsNeverAnsweredWithOne: a refused receipt, readable or not, gets nothing back: no loop.
func TestAReceiptIsNeverAnsweredWithOne(t *testing.T) {
	a := newOwner(t, "alpha")
	b := enroll(t, a, "beta")
	takesCrewLines(a)
	box := takesCrewLines(b)
	box.fail = fmt.Errorf("%w: no record of this line", ErrRefused)
	giver := &Peer{Name: "alpha", CrewLines: true}

	good, err := NewCrewBody(KindReceipt, "rcpt-1", "analyst", "dev", "beta-r1",
		Receipt{Envelope: "beta-e1", Track: TrackDelivery, Stage: "read", At: time.Now().UTC()})
	require.NoError(t, err)
	e1 := queueCrew(t, a, "ops", "beta/ops", good)
	e2 := forge(t, a, "ops", "beta/ops", CrewBodyPrefix+`{"v":1,"kind":"receipt","request_id":"rcpt-2","payload":{"track":"nope"}}`)

	_, err = b.receiveFrom(giver, []Envelope{e1, e2}, (&inbox{}).deliver, time.Now())
	require.ErrorIs(t, err, ErrRefused)
	assert.Empty(t, outboxIDs(t, b))
}

// TestQueueReceiptShortensTheReason: a long reason is cut between characters, as one plain line.
func TestQueueReceiptShortensTheReason(t *testing.T) {
	a := newOwner(t, "alpha")

	e, err := a.QueueReceipt("ops", Address{Node: "beta", Crew: "ops"}, nil,
		Receipt{Envelope: "beta-e1", Track: TrackOutcome, Stage: "rejected", At: time.Now(), Reason: "line\none " + strings.Repeat("ж", 400)}, time.Now())
	require.NoError(t, err)

	b, err := DecodeCrewBody(e.Body)
	require.NoError(t, err)
	r, err := b.ReceiptOf()
	require.NoError(t, err)
	assert.LessOrEqual(t, len(r.Reason), ReasonMax)
	assert.True(t, strings.HasPrefix(r.Reason, "line one "))
	assert.True(t, strings.HasSuffix(r.Reason, "…"))
	assert.True(t, json.Valid([]byte(e.Body[len(CrewBodyPrefix):])))
}

// TestQueueOutcomeIsFixedByItsRevision: an outcome queued again for the same request, track and revision has the same envelope
// id (it replaces the first in the outbox); another revision or track has another. It reads back as the task-outcome it is,
// correlated to the request, from the task's role to the role that asked.
func TestQueueOutcomeIsFixedByItsRevision(t *testing.T) {
	b := newOwner(t, "beta")
	to := Address{Node: "alpha", Crew: "ops"}

	queue := func(event string, rev int) Envelope {
		e, err := b.QueueOutcome("ops", to, "alpha-r1", "analyst", "dev", TaskOutcome{TaskID: "T-4", Event: event, Revision: rev,
			Gist: ShortGist("the table\nis in " + strings.Repeat("ж", 400))}, time.Now())
		require.NoError(t, err)

		return e
	}

	first := queue("done", 1)
	assert.Equal(t, first.ID, queue("parked", 1).ID, "one revision of a track, one envelope")
	assert.NotEqual(t, first.ID, queue("done", 2).ID)
	assert.NotEqual(t, first.ID, queue("result-ready", 1).ID, "the result is a track of its own")
	assert.Len(t, outboxIDs(t, b), 3)

	body, err := DecodeCrewBody(first.Body)
	require.NoError(t, err)
	assert.Equal(t, KindTaskOutcome, body.Kind)
	assert.Equal(t, "alpha-r1", body.Correlation)
	assert.Equal(t, "analyst", body.FromRole)
	assert.Equal(t, "dev", body.ToRole)

	var p TaskOutcome
	require.NoError(t, json.Unmarshal(body.Payload, &p))
	assert.LessOrEqual(t, len(p.Gist), GistMax)
	assert.True(t, strings.HasPrefix(p.Gist, "the table is in "), p.Gist)

	_, err = b.QueueOutcome("ops", to, "alpha-r1", "analyst", "dev", TaskOutcome{TaskID: "T-4", Event: "done", Revision: 1,
		Gist: strings.Repeat("x", GistMax+1)}, time.Now())
	require.Error(t, err, "a gist over GistMax is refused, as the receiver refuses it")
}

// TestOutcomeAnswerIsBoundedAndOnlyForAClosure: the answer a waited task's closure carries is at most AnswerMax and is no
// part of a result's outcome; a request that waits says so, and one that does not says nothing of it. AnswerFits says whether the
// body holding an answer is within BodyMax at the longest ids, which its length alone does not (JSON writes a quote as two bytes).
func TestOutcomeAnswerIsBoundedAndOnlyForAClosure(t *testing.T) {
	b := newOwner(t, "beta")
	to := Address{Node: "alpha", Crew: "ops"}

	_, err := b.QueueOutcome("ops", to, "alpha-r1", "analyst", "dev", TaskOutcome{TaskID: "T-4", Event: "done", Revision: 1,
		Answer: strings.Repeat("a", AnswerMax)}, time.Now())
	require.NoError(t, err)

	_, err = b.QueueOutcome("ops", to, "alpha-r1", "analyst", "dev", TaskOutcome{TaskID: "T-4", Event: "done", Revision: 2,
		Answer: strings.Repeat("a", AnswerMax+1)}, time.Now())
	require.ErrorContains(t, err, "an answer of 12001 bytes, at most 12000")

	_, err = b.QueueOutcome("ops", to, "alpha-r1", "analyst", "dev", TaskOutcome{TaskID: "T-4", Event: "result-ready", Revision: 1,
		Answer: "the table"}, time.Now())
	require.ErrorContains(t, err, "result-ready carries no answer: only a closure does")

	assert.True(t, AnswerFits(TaskOutcome{TaskID: "T-4", Event: "done", Revision: 1, Gist: strings.Repeat("g", GistMax),
		Answer: strings.Repeat("a", 12000)}))
	assert.False(t, AnswerFits(TaskOutcome{TaskID: "T-4", Event: "done", Revision: 1, Answer: strings.Repeat("\"", 9000)}),
		"nine thousand quotes are eighteen thousand bytes of JSON")

	req, err := NewCrewBody(KindTaskRequest, "alpha-2", "dev", "analyst", "", TaskRequest{Asked: "x", Wait: true})
	require.NoError(t, err)
	assert.Contains(t, string(req.Payload), `"wait":true`)

	req, err = NewCrewBody(KindTaskRequest, "alpha-2", "dev", "analyst", "", TaskRequest{Asked: "x"})
	require.NoError(t, err)
	assert.NotContains(t, string(req.Payload), "wait", "a request that does not wait reads as it did before")
}

// TestCrewBodySyncBothWays: over the transport, a question and its answer.
func TestCrewBodySyncBothWays(t *testing.T) {
	p, laptop, ops, _ := trio(t)
	atLaptop := takesCrewLines(laptop)
	atOps := takesCrewLines(ops)

	q := queueCrew(t, laptop, "ops", "box-ops/ops", lineBody(t, "laptop-r1", "dev", "analyst", "q"))
	a := queueCrew(t, ops, "ops", "laptop/ops", lineBody(t, "box-ops-r1", "analyst", "dev", "a"))

	for _, s := range laptop.Sync(context.Background(), p, []Discovery{Book{laptop}}, p.inboxes["laptop"].deliver, "", 5*time.Second, 0, time.Now) {
		require.NoError(t, s.Err, s.Peer)
	}

	require.Len(t, atOps.list(), 1)
	assert.Equal(t, q.ID, atOps.list()[0].id)
	require.Len(t, atLaptop.list(), 1)
	assert.Equal(t, a.ID, atLaptop.list()[0].id)
	assert.Empty(t, p.inboxes["box-ops"].list())
	assert.Empty(t, p.inboxes["laptop"].list())
}
