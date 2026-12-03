package mesh

import (
	"crypto/ed25519"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// takesOrgLines makes n say crew_lines and org_lines, its typed bodies going to the returned box.
func takesOrgLines(n *Node) *crewBox {
	box := takesCrewLines(n)
	n.OrgLines = true

	return box
}

// TestOrgLinesNegotiatedApartFromCrewLines: org_lines is a word of its own, said only with crew_lines, and recorded by
// both ends of a session from what the other signed in it.
func TestOrgLinesNegotiatedApartFromCrewLines(t *testing.T) {
	a := newOwner(t, "alpha")
	b := enroll(t, a, "beta")

	takesCrewLines(a)
	takesCrewLines(b)
	call(t, a, b, &inbox{}, &inbox{})
	require.True(t, peerNamed(t, a, "beta").CrewLines)
	require.False(t, peerNamed(t, a, "beta").OrgLines, "crew_lines alone does not say org_lines")
	require.False(t, peerNamed(t, b, "alpha").OrgLines)

	// Set without a taker for typed bodies, the node does not say it either.
	a.CrewLines, a.OrgLines = nil, true
	b.OrgLines = true
	call(t, a, b, &inbox{}, &inbox{})
	require.False(t, peerNamed(t, b, "alpha").OrgLines)
	require.True(t, peerNamed(t, a, "beta").OrgLines, "the caller records the server's signed word")

	takesOrgLines(a)
	call(t, a, b, &inbox{}, &inbox{})
	require.True(t, peerNamed(t, b, "alpha").OrgLines, "the server records the caller's signed word")

	// And takes it back when a later session does not say it.
	b.OrgLines = false
	call(t, a, b, &inbox{}, &inbox{})
	require.False(t, peerNamed(t, a, "beta").OrgLines)
}

// TestOrgLinesNeedsItsOwnSignature: the crew_lines signature, or the claim alone, does not grant org_lines.
func TestOrgLinesNeedsItsOwnSignature(t *testing.T) {
	a := newOwner(t, "alpha")
	b := enroll(t, a, "beta")
	takesOrgLines(a)
	takesOrgLines(b)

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
		require.NoError(t, c.send(wire{Op: "hello", V: protocolVersion, Cert: &b.Cert, Nonce: challenge, BodyMax: BodyMax,
			CrewLines: true, OrgLines: true}))
		hi, err := c.expect("hello")
		require.NoError(t, err)
		crewSig := ed25519.Sign(b.Key, crewLinesCapabilityMessage("client", hi.Nonce, BodyMax))
		require.NoError(t, c.send(wire{Op: "auth", Sig: ed25519.Sign(b.Key, helloMessage("client", hi.Nonce)),
			CrewLinesSig: crewSig, OrgLinesSig: crewSig}))
		_, err = c.expect("ok")
		require.ErrorContains(t, err, "unauthenticated org_lines")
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
			// crew_lines signed, org_lines only claimed.
			done <- c.send(wire{Op: "hello", V: protocolVersion, Cert: &b.Cert, Nonce: challenge, BodyMax: BodyMax,
				CrewLines: true, CrewLinesSig: ed25519.Sign(b.Key, crewLinesCapabilityMessage("server", hi.Nonce, BodyMax)),
				OrgLines: true, Sig: ed25519.Sign(b.Key, helloMessage("server", hi.Nonce))})
		}()

		_, _, _, err := a.Call(client, "beta", (&inbox{}).deliver, time.Now)
		require.ErrorContains(t, err, "unauthenticated org_lines")
		require.NoError(t, <-done)
	})
}

// TestOrgLineWaitsForAPeerWithoutOrgLines: a peer from before lines between crews (it says crew_lines only) gets a line
// between crews neither as a typed body nor as a plain line: it waits at its writer with an upgrade reason, while a line
// within one crew goes, and it goes unchanged once the peer says org_lines.
func TestOrgLineWaitsForAPeerWithoutOrgLines(t *testing.T) {
	a := newOwner(t, "alpha")
	b := enroll(t, a, "beta")
	takesOrgLines(a)
	box := takesCrewLines(b)
	plain := &inbox{}

	between := queueCrew(t, a, "web", "beta/office", lineBody(t, "alpha-r1", "dev", "analyst", "q"))
	within := queueCrew(t, a, "web", "beta/web", lineBody(t, "alpha-r2", "dev", "analyst", "q"))

	problems := call(t, a, b, &inbox{}, plain)
	assert.Contains(t, strings.Join(problems, ";"), "org_lines")
	assert.Empty(t, plain.list(), "never handed as a plain line")
	assert.Equal(t, []string{between.ID}, outboxIDs(t, a))

	got := byID(box.list())
	require.Len(t, got, 1)
	assert.Contains(t, got, within.ID)

	problem, err := a.PendingError(between.ID)
	require.NoError(t, err)
	assert.Contains(t, problem, "beta has no authenticated org_lines on this connection")
	assert.Contains(t, problem, "update zmina there")

	// Updated, the peer takes it, as it was written.
	b.OrgLines = true
	require.Empty(t, call(t, a, b, &inbox{}, plain))

	got = byID(box.list())
	require.Len(t, got, 2)
	assert.Equal(t, Address{Node: "alpha", Crew: "web"}, got[between.ID].from)
	assert.Equal(t, "office", got[between.ID].crew)
	assert.Empty(t, outboxIDs(t, a))

	problem, err = a.PendingError(between.ID)
	require.NoError(t, err)
	assert.Empty(t, problem)
}

// TestOrgLineWaitsWhileThisNodeDoesNotSayOrgLines: the word is checked both ways, and on the taking side as well as the
// handing one: a line between crews is taken only from a giver that said org_lines on this connection, by a node that
// says it.
func TestOrgLineWaitsWhileThisNodeDoesNotSayOrgLines(t *testing.T) {
	a := newOwner(t, "alpha")
	b := enroll(t, a, "beta")
	takesCrewLines(a)
	box := takesOrgLines(b)

	e := queueCrew(t, a, "web", "beta/office", lineBody(t, "alpha-r1", "dev", "analyst", "q"))

	call(t, a, b, &inbox{}, &inbox{})
	assert.Empty(t, box.list())

	problem, err := a.PendingError(e.ID)
	require.NoError(t, err)
	assert.Contains(t, problem, "this node does not say org_lines")

	// Handed anyway, by a giver that did not say it: left with it, not seen.
	ids, err := b.receiveFrom(&Peer{Name: "alpha", CrewLines: true}, []Envelope{e}, (&inbox{}).deliver, time.Now())
	require.ErrorContains(t, err, "which has no authenticated org_lines on this connection")
	assert.Empty(t, ids)
	assert.Empty(t, box.list())

	// Nor by a node that does not say it itself.
	b.OrgLines = false
	ids, err = b.receiveFrom(&Peer{Name: "alpha", CrewLines: true, OrgLines: true}, []Envelope{e}, (&inbox{}).deliver, time.Now())
	require.ErrorContains(t, err, "this node does not say org_lines")
	assert.Empty(t, ids)
	assert.Empty(t, box.list())

	b.OrgLines = true
	ids, err = b.receiveFrom(&Peer{Name: "alpha", CrewLines: true, OrgLines: true}, []Envelope{e}, (&inbox{}).deliver, time.Now())
	require.NoError(t, err)
	assert.Equal(t, []string{e.ID}, ids)
	require.Len(t, box.list(), 1)
}

// TestOrgLineThroughARelay: every hop says org_lines, or the line between crews waits on its writer with the reason; a
// relay that says crew_lines only does not carry it.
func TestOrgLineThroughARelay(t *testing.T) {
	p, laptop, ops, web := trio(t)
	markRelay(t, ops, "laptop")
	takesOrgLines(ops)
	box := takesOrgLines(web)
	takesCrewLines(laptop)

	e := queueCrew(t, ops, "ops", "box-web/web", lineBody(t, "ops-r1", "dev", "analyst", "the dump is ready"))

	for range 3 {
		sync1(laptop, p)
	}
	assert.Empty(t, box.list())
	assert.Empty(t, p.inboxes["box-web"].list(), "never typed as a plain line")
	assert.Equal(t, []string{e.ID}, outboxIDs(t, ops))
	problem, err := ops.PendingError(e.ID)
	require.NoError(t, err)
	assert.Contains(t, problem, "laptop has no authenticated org_lines")

	// The relay says it, the destination does not: it waits on the writer.
	laptop.OrgLines = true
	web.OrgLines = false
	for range 3 {
		sync1(laptop, p)
	}
	assert.Equal(t, []string{e.ID}, outboxIDs(t, ops), "the writer keeps it")
	problem, err = ops.PendingError(e.ID)
	require.NoError(t, err)
	assert.Contains(t, problem, "org_lines")
	assert.Empty(t, box.list())

	// Every hop says it: delivered, unchanged, from ops.
	web.OrgLines = true
	for range 8 {
		sync1(laptop, p)
		if len(box.list()) == 1 && len(outboxIDs(t, ops)) == 0 {
			break
		}
	}
	assert.Contains(t, peerNamed(t, ops, "box-web").OrgLinesVia, "laptop")
	got := box.list()
	require.Len(t, got, 1)
	assert.Equal(t, e.ID, got[0].id)
	assert.Equal(t, Address{Node: "box-ops", Crew: "ops"}, got[0].from)
	assert.Equal(t, "web", got[0].crew)
}
