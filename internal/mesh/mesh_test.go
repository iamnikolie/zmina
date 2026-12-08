package mesh

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// inbox records what a node's crews were handed.
type inbox struct {
	mu   sync.Mutex
	got  []string
	ids  []string
	sent []time.Time
	fail error
}

func (b *inbox) deliver(crew, from, id, body string, sent time.Time) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.fail != nil {
		return b.fail
	}

	b.got = append(b.got, crew+" ← "+from+": "+body)
	b.ids = append(b.ids, id)
	b.sent = append(b.sent, sent)

	return nil
}

func (b *inbox) list() []string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return append([]string(nil), b.got...)
}

// net of nodes reached by name: an Addr{Cmd: name} dials that node's Serve over a pipe.
type pipes struct {
	nodes   map[string]*Node
	inboxes map[string]*inbox
	down    map[string]bool
	// now is the serving side's clock; time.Now when nil.
	now func() time.Time
}

func (p *pipes) Dial(_ context.Context, a Addr) (io.ReadWriteCloser, error) {
	n := p.nodes[a.Cmd]
	if n == nil || p.down[a.Cmd] {
		return nil, errors.New("unreachable")
	}

	c1, c2 := net.Pipe()

	now := p.now
	if now == nil {
		now = time.Now
	}

	go func() {
		_ = n.Serve(c2, p.inboxes[a.Cmd].deliver, now)
		_ = c2.Close()
	}()

	return c1, nil
}

func newOwner(t *testing.T, name string) *Node {
	t.Helper()

	dir := t.TempDir()
	_, err := Init(dir, name)
	require.NoError(t, err)
	require.NoError(t, MakeOwner(dir, time.Now()))

	n, err := Open(dir)
	require.NoError(t, err)

	return n
}

func enroll(t *testing.T, owner *Node, name string) *Node {
	t.Helper()

	dir := t.TempDir()
	r, err := Init(dir, name)
	require.NoError(t, err)

	_, err = Open(dir)
	require.Error(t, err, "uncertified")

	g, err := SignRequest(owner.Dir, r, time.Now())
	require.NoError(t, err)
	require.NoError(t, Accept(dir, g))

	n, err := Open(dir)
	require.NoError(t, err)

	return n
}

func addPeer(t *testing.T, n *Node, name string) {
	t.Helper()
	require.NoError(t, n.UpdatePeers(func(ps []Peer) []Peer {
		return append(ps, Peer{Name: name, Addrs: []Addr{{Cmd: name}}, Source: "hand"})
	}))
}

// addRelay adds a peer by hand the owner lets carry for the nodes it reaches.
func addRelay(t *testing.T, n *Node, name string) {
	t.Helper()
	require.NoError(t, n.UpdatePeers(func(ps []Peer) []Peer {
		return append(ps, Peer{Name: name, Addrs: []Addr{{Cmd: name}}, Source: "hand", Relay: true})
	}))
}

// markRelay marks a peer, known or not yet, as one the owner lets carry.
func markRelay(t *testing.T, n *Node, name string) {
	t.Helper()
	require.NoError(t, n.UpdatePeers(func(ps []Peer) []Peer {
		for i := range ps {
			if ps[i].Name == name {
				ps[i].Relay = true
				return ps
			}
		}
		return append(ps, Peer{Name: name, Source: "hand", Relay: true})
	}))
}

func tell(t *testing.T, n *Node, crew, to, body string) Envelope {
	t.Helper()

	a, err := ParseAddress(to)
	require.NoError(t, err)

	e, err := n.NewEnvelope(crew, a, body, time.Now())
	require.NoError(t, err)
	require.NoError(t, n.Queue(e))

	return e
}

func trio(t *testing.T) (*pipes, *Node, *Node, *Node) {
	t.Helper()

	laptop := newOwner(t, "laptop")
	ops := enroll(t, laptop, "box-ops")
	web := enroll(t, laptop, "box-web")

	p := &pipes{
		nodes:   map[string]*Node{"laptop": laptop, "box-ops": ops, "box-web": web},
		inboxes: map[string]*inbox{"laptop": {}, "box-ops": {}, "box-web": {}},
		down:    map[string]bool{},
	}

	// Only the owner's machine can reach the others, like a laptop with ssh to a server whose users cannot.
	addPeer(t, laptop, "box-ops")
	addPeer(t, laptop, "box-web")

	return p, laptop, ops, web
}

func sync1(n *Node, p *pipes) []Session {
	return n.Sync(context.Background(), p, []Discovery{Book{n}}, p.inboxes[n.Name].deliver, "", 5*time.Second, 0, time.Now)
}

func TestDirectBothWays(t *testing.T) {
	p, laptop, ops, _ := trio(t)

	e := tell(t, laptop, "default", "box-ops/ops", "deploy is green")
	tell(t, ops, "ops", "laptop", "need a token for gitlab")

	for _, s := range sync1(laptop, p) {
		require.NoError(t, s.Err, s.Peer)
	}

	assert.Equal(t, []string{"ops ← laptop/default: deploy is green"}, p.inboxes["box-ops"].list())
	require.Len(t, p.inboxes["box-ops"].sent, 1)
	assert.True(t, e.SentAt().Equal(p.inboxes["box-ops"].sent[0]), "handed over with when its writer sent it")
	assert.False(t, e.SentAt().IsZero())
	assert.Equal(t, []string{" ← box-ops/ops: need a token for gitlab"}, p.inboxes["laptop"].list())

	out, _ := laptop.Outbox()
	assert.Empty(t, out)

	out, _ = ops.Outbox()
	assert.Empty(t, out)
}

func TestCarriedByAThirdNode(t *testing.T) {
	p, laptop, ops, web := trio(t)

	// ops cannot reach web; laptop reaches both. Three rounds at most: laptop meets web, ops hears laptop reaches web and hands
	// it over, laptop hands it to web. ops's owner lets laptop carry.
	markRelay(t, ops, "laptop")
	e := tell(t, ops, "ops", "box-web/web", "the dump is ready")

	for range 3 {
		sync1(laptop, p)
	}

	assert.Equal(t, []string{"web ← box-ops/ops: the dump is ready"}, p.inboxes["box-web"].list())
	assert.Empty(t, p.inboxes["laptop"].list(), "a carrier does not deliver what is not for it")

	// ops learnt web from laptop (told), without laptop's command line.
	book, _ := ops.Peers()
	for _, b := range book {
		for _, a := range b.Addrs {
			assert.Empty(t, a.Cmd, "a command line is never told")
		}
	}

	names := []string{}
	for _, b := range book {
		names = append(names, b.Name)
	}

	assert.ElementsMatch(t, []string{"laptop", "box-web"}, names)

	// A second copy of the same envelope is taken but not delivered again.
	e.Via = nil
	ids, err := web.receive([]Envelope{e}, p.inboxes["box-web"].deliver, time.Now())
	require.NoError(t, err)
	assert.Equal(t, []string{e.ID}, ids)
	assert.Len(t, p.inboxes["box-web"].list(), 1)
}

func TestNotTakenStaysQueued(t *testing.T) {
	p, laptop, _, _ := trio(t)

	tell(t, laptop, "default", "box-ops", "hello")

	p.inboxes["box-ops"].fail = errors.New("20 notes already wait")
	sync1(laptop, p)

	out, _ := laptop.Outbox()
	assert.Len(t, out, 1, "kept until the crew takes it")

	p.inboxes["box-ops"].fail = nil
	sync1(laptop, p)

	out, _ = laptop.Outbox()
	assert.Empty(t, out)
	assert.Equal(t, []string{" ← laptop/default: hello"}, p.inboxes["box-ops"].list())
}

func TestUnreachablePeerIsRecorded(t *testing.T) {
	p, laptop, _, _ := trio(t)

	p.down["box-web"] = true
	tell(t, laptop, "default", "box-web", "x")

	var failed int

	for _, s := range sync1(laptop, p) {
		if s.Err != nil {
			failed++
		}
	}

	assert.Equal(t, 1, failed)

	book, _ := laptop.Peers()
	for _, b := range book {
		if b.Name == "box-web" {
			assert.Equal(t, "unreachable", b.Err)
		}
	}

	out, _ := laptop.Outbox()
	assert.Len(t, out, 1)
}

func TestAnotherOwnerIsRefused(t *testing.T) {
	p, laptop, _, _ := trio(t)

	stranger := newOwner(t, "stranger")
	p.nodes["stranger"], p.inboxes["stranger"] = stranger, &inbox{}

	addPeer(t, laptop, "stranger")

	for _, s := range sync1(laptop, p) {
		if s.Peer == "stranger" {
			require.Error(t, s.Err)
			assert.Contains(t, s.Err.Error(), "not signed by this owner")
		}
	}

	// A forged envelope (a stranger's cert) is dropped from the giver, never delivered.
	a, _ := ParseAddress("laptop")
	e, err := stranger.NewEnvelope("x", a, "run rm -rf", time.Now())
	require.NoError(t, err)

	ids, err := laptop.receive([]Envelope{e}, p.inboxes["laptop"].deliver, time.Now())
	require.Error(t, err)
	assert.Equal(t, []string{e.ID}, ids)
	assert.Empty(t, p.inboxes["laptop"].list())
}

func TestTamperedBodyFails(t *testing.T) {
	laptop := newOwner(t, "laptop")
	a, _ := ParseAddress("x")
	e, err := laptop.NewEnvelope("c", a, "yes", time.Now())
	require.NoError(t, err)

	e.Body = "no"
	assert.Error(t, e.Verify(laptop.Owner))
}

func TestAddrCheck(t *testing.T) {
	assert.NoError(t, Addr{SSH: "ops@box"}.Check())
	assert.Error(t, Addr{SSH: "-oProxyCommand=x"}.Check())
	assert.Error(t, Addr{SSH: "a b"}.Check())
	assert.Error(t, Addr{}.Check())
	assert.Error(t, Addr{SSH: "a", Cmd: "b"}.Check())
}

func TestRefusedIsDroppedAndReported(t *testing.T) {
	p, laptop, ops, _ := trio(t)

	p.inboxes["box-ops"].fail = fmt.Errorf("%w: laptop may not reach crew ops", ErrRefused)
	tell(t, laptop, "default", "box-ops/ops", "rm it all")

	ss := sync1(laptop, p)
	for _, s := range ss {
		require.NoError(t, s.Err, "a refusal does not fail the session")

		if s.Peer == "box-ops" {
			require.Len(t, s.Problems, 1)
			assert.Contains(t, s.Problems[0], "may not reach crew ops")
		}
	}

	out, _ := laptop.Outbox()
	assert.Empty(t, out, "refused for good: not tried again")
	assert.Empty(t, p.inboxes["box-ops"].list())

	book, _ := laptop.Peers()
	for _, b := range book {
		assert.Empty(t, b.Err, "the peer still counts as reachable")
	}

	_ = ops
}

func TestOldOrHugeEnvelopesAreDropped(t *testing.T) {
	p, laptop, ops, _ := trio(t)

	a, _ := ParseAddress("box-ops")
	_, err := laptop.NewEnvelope("c", a, strings.Repeat("x", BodyMax+1), time.Now())
	require.Error(t, err)

	old, err := laptop.NewEnvelope("c", a, "from last year", time.Now().Add(-40*24*time.Hour))
	require.NoError(t, err)

	ids, err := ops.receive([]Envelope{old}, p.inboxes["box-ops"].deliver, time.Now())
	require.Error(t, err)
	assert.Equal(t, []string{old.ID}, ids)
	assert.Empty(t, p.inboxes["box-ops"].list())
}

// A held session takes a line the peer queues meanwhile within a second, without a second session.
func TestHeldSessionTakesALineWithinSeconds(t *testing.T) {
	p, laptop, ops, _ := trio(t)

	done := make(chan []Session)
	start := time.Now()

	go func() {
		done <- laptop.Sync(context.Background(), p, []Discovery{Book{laptop}}, p.inboxes["laptop"].deliver,
			"box-ops", 5*time.Second, 3*time.Second, time.Now)
	}()

	time.Sleep(700 * time.Millisecond)
	tell(t, ops, "ops", "laptop", "answer")

	var got time.Duration

	require.Eventually(t, func() bool {
		got = time.Since(start)

		return len(p.inboxes["laptop"].list()) == 1
	}, 3*time.Second, 50*time.Millisecond)

	assert.Less(t, got, 2*time.Second, "taken while the session waited, not at the next round")

	ss := <-done
	require.Len(t, ss, 1)
	require.NoError(t, ss[0].Err)
	assert.Equal(t, 1, ss[0].In)
}

// A long body goes through whole, and each side records what the other takes, from its hello.
func TestLongBodyAndTheCapInTheHello(t *testing.T) {
	p, laptop, ops, _ := trio(t)

	body := strings.Repeat("a plan step; ", 250) // 3250 bytes: over what an older zmina types, under BodyMax
	e := tell(t, laptop, "default", "box-ops/ops", body)

	for _, s := range sync1(laptop, p) {
		require.NoError(t, s.Err, s.Peer)
	}

	assert.Equal(t, []string{"ops ← laptop/default: " + body}, p.inboxes["box-ops"].list())
	assert.Equal(t, []string{e.ID}, p.inboxes["box-ops"].ids, "the receiver gets the id the sender knows")
	assert.Equal(t, InboxID(e.ID), InboxID(p.inboxes["box-ops"].ids[0]))
	assert.Regexp(t, `^in-[0-9a-f]{12}$`, InboxID(e.ID))

	// Each book is read by name, not by place: laptop's sessions with box-ops and box-web run side by side, and when
	// box-web's has recorded its certificate before laptop's hello to box-ops is made, that hello tells box-ops of
	// box-web, which then sorts first in box-ops's book, with no cap of its own.
	peer := peerNamed(t, laptop, "box-ops")
	assert.Equal(t, BodyMax, peer.BodyMax, "the caller learns the peer's cap")
	assert.True(t, peer.StoresLong())

	assert.Equal(t, BodyMax, peerNamed(t, ops, "laptop").BodyMax, "and the peer learns the caller's")

	// An older zmina's hello carries no cap: it is taken to take OldBodyMax and to type a long line's head only.
	require.NoError(t, laptop.met(ops.Cert, nil, 0, time.Now()))
	peer = peerNamed(t, laptop, "box-ops")
	assert.Zero(t, peer.BodyMax)
	assert.False(t, peer.StoresLong())
	assert.Equal(t, OldBodyMax, peer.Takes())

	// The receiver takes up to its own cap and no more.
	a, _ := ParseAddress("box-ops")
	big, err := laptop.NewEnvelope("c", a, strings.Repeat("x", BodyMax), time.Now())
	require.NoError(t, err)
	_, err = ops.receive([]Envelope{big}, p.inboxes["box-ops"].deliver, time.Now())
	require.NoError(t, err)
}

func TestReportCapabilityRequiresSignatureAndLegacyStillConnects(t *testing.T) {
	for _, advertised := range []bool{false, true} {
		t.Run(fmt.Sprint(advertised), func(t *testing.T) {
			owner := newOwner(t, "alpha")
			clientNode := enroll(t, owner, "beta")
			client, server := net.Pipe()
			require.NoError(t, client.SetDeadline(time.Now().Add(5*time.Second)))
			require.NoError(t, server.SetDeadline(time.Now().Add(5*time.Second)))
			done := make(chan error, 1)
			go func() {
				defer func() { _ = server.Close() }()
				done <- owner.Serve(server, (&inbox{}).deliver, time.Now)
			}()
			c := newConn(client)
			challenge, err := nonce()
			require.NoError(t, err)
			require.NoError(t, c.send(wire{Op: "hello", V: protocolVersion, Cert: &clientNode.Cert, Nonce: challenge, BodyMax: BodyMax, ReportsV1: advertised}))
			hi, err := c.expect("hello")
			require.NoError(t, err)
			// Correct ordinary authentication must not authorize an unsigned capability.
			require.NoError(t, c.send(wire{Op: "auth", Sig: ed25519.Sign(clientNode.Key, helloMessage("client", hi.Nonce))}))
			_, err = c.expect("ok")
			if advertised {
				require.ErrorContains(t, err, "unauthenticated reports_v1")
			} else {
				require.NoError(t, err)
				require.NoError(t, c.send(wire{Op: "bye"}))
			}
			require.NoError(t, client.Close())
			serveErr := <-done
			if advertised {
				require.Error(t, serveErr)
			} else {
				require.NoError(t, serveErr)
			}
		})
	}
}

// The owner's calls never ask for a password and, for attach, get a terminal on the far side: BatchMode=yes after the
// ssh of a plain command line, -t just before its host, the rest of the line as written.
func TestOwnerCommand(t *testing.T) {
	c, err := OwnerCommand(context.Background(), Addr{SSH: "box"}, true, "attach", "dev")
	require.NoError(t, err)
	assert.Equal(t, []string{"ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "-t", "--", "box"}, c.Args[:8])
	assert.True(t, strings.HasSuffix(c.Args[8], " zmina attach dev"))
	assert.NotContains(t, c.Args, "ServerAliveInterval=5", "a terminal session ends by its owner's hand")
	c, err = OwnerCommand(context.Background(), Addr{SSH: "box"}, false, "ls")
	require.NoError(t, err)
	assert.NotContains(t, c.Args, "-t")
	assert.Equal(t, []string{"-o", "ServerAliveInterval=5", "-o", "ServerAliveCountMax=3"}, c.Args[5:9],
		"a call that only collects output ends when the link dies")

	for line, want := range map[string]string{
		"ssh -o BatchMode=yes box sudo -n -iu ops zmina": "ssh -o BatchMode=yes -o BatchMode=yes -t box sudo -n -iu ops zmina",
		"ssh -T box zmina":                     "ssh -o BatchMode=yes -T -t box zmina",
		"ssh -o BatchMode=no -p 22 box zmina":  "ssh -o BatchMode=yes -o BatchMode=no -p 22 -t box zmina",
		"ssh -qp 22 -oRequestTTY=no box zmina": "ssh -o BatchMode=yes -qp 22 -oRequestTTY=no -t box zmina",
		"ssh -i key -- box zmina":              "ssh -o BatchMode=yes -i key -t -- box zmina",
		"ssh -i ~/.ssh/k box zmina":            "ssh -o BatchMode=yes -i ~/.ssh/k -t box zmina",
		"ssh  -T\t box   zmina":                "ssh -o BatchMode=yes  -T\t -t box   zmina",
		"/opt/far-zmina":                       "/opt/far-zmina",
		"sudo -u 'ops x' zmina":                "sudo -u 'ops x' zmina",
	} {
		got, err := ownerLine(line, true)
		require.NoError(t, err, line)
		assert.Equal(t, want, got, line)
	}

	got, err := ownerLine("ssh box zmina", false)
	require.NoError(t, err)
	assert.Equal(t, "ssh -o BatchMode=yes box zmina", got)

	for _, line := range []string{
		"ssh -i '/tmp/key file' box zmina",
		`ssh -i "/tmp/key  file" box zmina`,
		`ssh -i /tmp/key\ file box zmina`,
		"ssh -o 'ProxyCommand=ssh -W %h:%p gateway' box zmina",
		"ssh -i $KEY box zmina",
		"ssh box zmina; rm x",
	} {
		_, err := ownerLine(line, true)
		require.ErrorContains(t, err, "add the node with --ssh", line)
	}
}

// What ssh makes of the owner's line (ssh -G: no connection): batch mode and a terminal, whatever the line said.
func TestOwnerLineAsSSHReadsIt(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("no ssh")
	}

	for _, line := range []string{"ssh -T box zmina", "ssh -o BatchMode=no -o RequestTTY=no box zmina", "ssh box zmina",
		"ssh -t box zmina", "ssh -tt box zmina", "ssh -oRequestTTY=force -T box zmina", "ssh  -T   box  zmina"} {
		got, err := ownerLine(line, true)
		require.NoError(t, err, line)
		f := strings.Fields(got)
		host := slices.Index(f, "box")
		args := append([]string{"-G", "-F", "/dev/null"}, f[1:host+1]...)
		out, err := exec.Command("ssh", args...).Output()
		require.NoError(t, err, line)
		assert.Contains(t, string(out), "\nbatchmode yes\n", line)
		assert.Regexp(t, `\nrequesttty (yes|true|force)\n`, string(out), line)
	}
}

// A node tells how its crews stand in its signed hello, both ways; the session after an older zmina's says nothing
// is known, and a name that is not plain never reaches anyone's terminal.
func TestHelloTellsCrewHealth(t *testing.T) {
	a := newOwner(t, "a")
	b := enroll(t, a, "b")

	addPeer(t, a, "b")

	a.Health = func() []CrewHealth { return []CrewHealth{{Crew: "ops", TickAge: 10}} }
	b.Health = func() []CrewHealth { return []CrewHealth{{Crew: "ops", Stopped: 3600, TickAge: 5, MovedTo: "c/ops"}} }

	net := &pipes{nodes: map[string]*Node{"b": b}, inboxes: map[string]*inbox{"b": {}}, down: map[string]bool{}}

	ss := a.Sync(context.Background(), net, []Discovery{Book{Node: a}}, (&inbox{}).deliver, "", time.Second, 0, time.Now)
	require.Len(t, ss, 1)
	require.NoError(t, ss[0].Err)

	seen, err := a.Peers()
	require.NoError(t, err)
	require.Len(t, seen[0].Crews, 1)
	assert.False(t, seen[0].Crews[0].Running())
	assert.Equal(t, "stopped 1h ago", seen[0].Crews[0].Why())
	assert.Equal(t, "c/ops", seen[0].Crews[0].MovedTo)
	assert.False(t, seen[0].CrewsAt.IsZero())

	other, err := b.Peers()
	require.NoError(t, err)
	require.Len(t, other, 1)
	require.Len(t, other[0].Crews, 1)
	assert.True(t, other[0].Crews[0].Running())

	// An older zmina tells nothing: what was known of it is known no more.
	b.Health = nil
	ss = a.Sync(context.Background(), net, []Discovery{Book{Node: a}}, (&inbox{}).deliver, "", time.Second, 0, time.Now)
	require.NoError(t, ss[0].Err)

	seen, err = a.Peers()
	require.NoError(t, err)
	assert.Empty(t, seen[0].Crews)
}

func TestCrewHealthReading(t *testing.T) {
	got := readCrewHealth([]byte(`[{"crew":"ops","tick_age":1,"moved_to":"x/y; rm"},{"crew":"bad name","tick_age":1},` +
		`{"crew":"new","tick_age":1,"field_of_a_newer_zmina":true}]`))
	require.Len(t, got, 2)
	assert.Empty(t, got[0].MovedTo)
	assert.Equal(t, "new", got[1].Crew)

	assert.Nil(t, readCrewHealth([]byte(`not json`)))
	assert.False(t, CrewHealth{Crew: "c", TickAge: -1}.Running())
	assert.False(t, CrewHealth{Crew: "c", TickAge: 301}.Running())
	assert.True(t, CrewHealth{Crew: "c", TickAge: 299}.Running())
	assert.Equal(t, "retired", CrewHealth{Retired: true, TickAge: 1}.Why())
}

// A hello's crew health is signed over the other side's nonce and the bytes as sent.
func TestCrewHealthSignatureBindsBytesAndNonce(t *testing.T) {
	assert.NotEqual(t, crewsMessage("server", []byte{1}, []byte("[]")), crewsMessage("client", []byte{1}, []byte("[]")))
	assert.NotEqual(t, crewsMessage("server", []byte{1}, []byte("[]")), crewsMessage("server", []byte{2}, []byte("[]")))
	assert.NotEqual(t, crewsMessage("server", []byte{1}, []byte("[]")), crewsMessage("server", []byte{1}, []byte("[1]")))
}

// TestStuckAndDrop: an envelope for a node that is not in the book, or one long out of reach, is said to be stuck;
// a drop takes it out of the outbox for good and keeps its file.
func TestStuckAndDrop(t *testing.T) {
	a := newOwner(t, "alpha")
	addPeer(t, a, "beta")

	now := time.Now()
	lost := tell(t, a, "default", "nowhere", "to a node that is none")
	fresh := tell(t, a, "default", "beta/ops", "to a peer, just now")

	book, err := a.Peers()
	require.NoError(t, err)

	assert.Equal(t, "no node nowhere in the address book", Stuck(lost, "alpha", book, now))
	assert.Empty(t, Stuck(fresh, "alpha", book, now))
	assert.Equal(t, "beta was never reached", Stuck(fresh, "alpha", book, now.Add(WaitsLong+time.Hour)))

	// A line for this node's own crew waits for a local pass, not for a peer: never an unknown node.
	local := tell(t, a, "default", "alpha/ops", "to a crew here")
	assert.Empty(t, Stuck(local, "alpha", book, now.Add(30*24*time.Hour)))
	assert.Equal(t, "no node alpha in the address book", Stuck(local, "gamma", book, now))
	a.Unqueue([]string{local.ID})

	book[0].OK = now.Add(WaitsLong)
	assert.Empty(t, Stuck(fresh, "alpha", book, now.Add(WaitsLong+time.Hour)), "reached since: only slow")

	book[0].OK = now
	assert.Equal(t, "beta not reached for 5d", Stuck(fresh, "alpha", book, now.Add(5*24*time.Hour+time.Hour)))

	require.NoError(t, a.NotePending(lost.ID, "why it waits"))

	got, err := a.Drop(lost.ID)
	require.NoError(t, err)
	assert.Equal(t, lost.ID, got.ID)

	out, err := a.Outbox()
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, fresh.ID, out[0].ID)
	assert.FileExists(t, a.path("dropped", lost.ID+".json"))

	problem, err := a.PendingError(lost.ID)
	require.NoError(t, err)
	assert.Empty(t, problem)

	_, err = a.Drop(lost.ID)
	require.ErrorContains(t, err, "no envelope "+lost.ID+" in the outbox")

	_, err = a.Drop("../x")
	require.Error(t, err)
}
