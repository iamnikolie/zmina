package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/shift"
)

const certTestDay = 24 * time.Hour

// zmIn is zm with something on stdin.
func zmIn(t *testing.T, crewFile, stdin string, args ...string) (string, error) {
	t.Helper()

	var out bytes.Buffer

	root := NewRoot(&out, io.Discard)
	root.SetIn(strings.NewReader(stdin))
	root.SetArgs(append([]string{"--crew", crewFile}, args...))
	err := root.Execute()

	return out.String(), err
}

// certAs gives this machine's node a certificate issued ago in the past, for life.
func certAs(t *testing.T, ago, life time.Duration) mesh.Cert {
	t.Helper()

	c, err := mesh.Renew(cli.MeshDir(), time.Now().Add(-ago), life)
	require.NoError(t, err)

	return c
}

// A node's own certificate and the revocation list show in zmina node ls, and the way the owner reads them in doctor.
func TestNodeLsAndDoctorSayWhereTheCertificateStands(t *testing.T) {
	def, _ := nodeHome(t)

	check := func() (level, detail string) {
		var lines []cli.DoctorCheck
		a := &app{App: &cli.App{CrewFile: def, Out: io.Discard, Err: io.Discard}}
		a.checkNode(func(name, level, format string, args ...any) {
			lines = append(lines, checkLine(name, level, format, args...))
		})
		require.NotEmpty(t, lines)

		return lines[0].Level, lines[0].Detail
	}

	level, detail := check()
	assert.Equal(t, "ok", level)
	assert.Regexp(t, `^laptop: certificate expires \d{4}-\d\d-\d\d \(in 365 days\)$`, detail)

	// 25 days to go: the warning window.
	certAs(t, 340*certTestDay, 365*certTestDay)
	level, detail = check()
	assert.Equal(t, "warn", level)
	assert.Contains(t, detail, "(in 25 days): on the owner's node run zmina node renew laptop")
	out, _, err := zm(t, def, "node", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "  certificate [warn]: expires ")
	assert.Contains(t, out, "zmina node renew laptop")

	// Past it: a failure, and what to run.
	certAs(t, 400*certTestDay, 365*certTestDay)
	level, detail = check()
	assert.Equal(t, "fail", level)
	assert.Contains(t, detail, "expired ")
	assert.Contains(t, detail, "35 days ago")
	assert.Contains(t, detail, "zmina node renew laptop")

	// One issued before certificates expired: it counts and warns that it never runs out.
	certAs(t, 10*certTestDay, 0)
	level, detail = check()
	assert.Equal(t, "warn", level)
	assert.Contains(t, detail, "no expiry (issued before certificates expired)")
	out, _, err = zm(t, def, "node", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "  certificate [warn]: no expiry (issued before certificates expired)")

	out, _, err = zm(t, def, "node", "ls", "--json")
	require.NoError(t, err)

	var v nodeView
	require.NoError(t, json.Unmarshal([]byte(out), &v))
	require.NotNil(t, v.Cert)
	assert.Equal(t, "none", v.Cert.State)
	assert.Nil(t, v.Revoked)
}

// checkLine is a doctor line, built the way diagnose builds it.
func checkLine(name, level, format string, args ...any) cli.DoctorCheck {
	return cli.DoctorCheck{Name: name, Level: level, Detail: fmt.Sprintf(format, args...)}
}

// zmina node renew on the owner's node, for itself: the same key and name, a fresh expiry.
func TestNodeRenewOnThisNode(t *testing.T) {
	def, _ := nodeHome(t)
	was := certAs(t, 300*certTestDay, 365*certTestDay)

	out, _, err := zm(t, def, "node", "renew")
	require.NoError(t, err)
	assert.Regexp(t, `^node laptop · certificate renewed, expires \d{4}-\d\d-\d\d \(in 365 days\)\n$`, out)

	me, err := mesh.Open(cli.MeshDir())
	require.NoError(t, err)
	assert.True(t, me.Cert.Key.Equal(was.Key))
	assert.True(t, me.Cert.Newer(was))
	state, _ := me.Cert.State(time.Now())
	assert.Equal(t, mesh.CertValid, state)

	out, _, err = zm(t, def, "node", "renew", "--days", "0")
	require.NoError(t, err)
	assert.Equal(t, "node laptop · certificate renewed, no expiry\n", out)

	_, _, err = zm(t, def, "node", "renew", "--days", "-1")
	require.ErrorContains(t, err, "--days is 0 or more")
}

// Certificates are issued with a life by sign and by enroll's way; --days sets it, 0 leaves none.
func TestNodeSignDays(t *testing.T) {
	def, _ := nodeHome(t)

	far := t.TempDir()
	req, err := mesh.Init(far, "box")
	require.NoError(t, err)
	raw, _ := json.Marshal(req)

	for _, c := range []struct {
		args []string
		want func(g mesh.Grant)
	}{
		{nil, func(g mesh.Grant) { assert.NotEmpty(t, g.Cert.Expires) }},
		{[]string{"--days", "30"}, func(g mesh.Grant) {
			at, has, err := g.Cert.Expiry()
			require.NoError(t, err)
			require.True(t, has)
			assert.InDelta(t, 30*24, time.Until(at).Hours(), 1)
		}},
		{[]string{"--days", "0"}, func(g mesh.Grant) { assert.Empty(t, g.Cert.Expires) }},
	} {
		out, err := zmIn(t, def, string(raw), append([]string{"node", "sign"}, c.args...)...)
		require.NoError(t, err)

		var g mesh.Grant
		require.NoError(t, json.Unmarshal([]byte(out), &g))
		require.NoError(t, g.Cert.Verify(g.Owner))
		c.want(g)
	}

	_, err = zmIn(t, def, string(raw), "node", "sign", "--days", "-5")
	require.ErrorContains(t, err, "--days is 0 or more")
}

// enroll ends with the first session with the new node, so the node has said crew_sync and a crew push is not refused
// for want of a session. A session that cannot be held is a warning, not a failure: the node is certified and in the
// book, and the owner is told to run zmina node sync.
func TestNodeEnrollMeetsTheNode(t *testing.T) {
	for _, c := range []struct {
		name  string
		serve string // what the far node's shell does when asked to serve a session
		ok    bool
	}{
		{"reachable", ":", true},
		{"serving fails", "echo 'no session today' >&2; exit 1", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			def, _ := nodeHome(t)

			homeB := t.TempDir()
			script := filepath.Join(t.TempDir(), "far-zmina")
			require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\n"+
				"if [ \"$1 $2\" = 'node serve' ]; then "+c.serve+"; fi\n"+
				"HOME='"+homeB+"' ZMINA_TELL_RECEIPTS_PROCESS=1 exec '"+os.Args[0]+
				"' -test.run='^TestTellReceiptsHelperProcess$' -- \"$@\"\n"), 0o700))

			out, errOut, err := zm(t, def, "node", "enroll", "box", "--cmd", script)
			require.NoError(t, err, "enroll has succeeded whatever the first session did")
			assert.Contains(t, out, "node box · certified, a peer at ")

			me, err := mesh.Open(cli.MeshDir())
			require.NoError(t, err)

			book, err := me.Peers()
			require.NoError(t, err)
			require.Len(t, book, 1)
			require.Equal(t, "box", book[0].Name)

			if c.ok {
				assert.Contains(t, out, "box: ok · ")
				assert.Empty(t, errOut)
				assert.False(t, book[0].OK.IsZero(), "the session is in the book")
				assert.Empty(t, cli.CrewSyncRefusal(book[0]), "a push to it is not refused")

				return
			}

			assert.NotContains(t, out, "box: ok")
			assert.Equal(t, 1, strings.Count(errOut, "\n"), "one line: %q", errOut)
			assert.Contains(t, errOut, "zmina: warning: no first session with box yet (")
			assert.Contains(t, errOut, "no session today")
			assert.Contains(t, errOut, "run zmina node sync")
			assert.NotEmpty(t, cli.CrewSyncRefusal(book[0]))
		})
	}
}

// renew for another node goes the way enroll went: its zmina is asked for its request through the book's address, the
// owner signs, the far side accepts. It keeps the key; an address that reaches another key is refused and nothing is
// signed; a node without the owner key says to renew from the owner's.
func TestNodeRenewOfAPeer(t *testing.T) {
	def, _ := nodeHome(t)
	homeA := os.Getenv("HOME")

	homeB := t.TempDir()
	boxMesh := filepath.Join(homeB, ".zmina", "mesh")
	r, err := mesh.Init(boxMesh, "box")
	require.NoError(t, err)
	g, err := mesh.SignRequestFor(filepath.Join(homeA, ".zmina", "mesh"), r, time.Now().Add(-400*certTestDay), 365*certTestDay)
	require.NoError(t, err)
	require.NoError(t, mesh.AcceptAt(boxMesh, g, time.Now().Add(-400*certTestDay)))

	script := func(home string) string {
		path := filepath.Join(t.TempDir(), "far-zmina")
		require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\nHOME='"+home+"' ZMINA_TELL_RECEIPTS_PROCESS=1 exec '"+
			os.Args[0]+"' -test.run='^TestTellReceiptsHelperProcess$' -- \"$@\"\n"), 0o700))

		return path
	}

	// Not met yet: nothing to check the key against.
	_, _, err = zm(t, def, "node", "peer", "add", "box", "--cmd", script(homeB))
	require.NoError(t, err)
	_, _, err = zm(t, def, "node", "renew", "box")
	require.ErrorContains(t, err, "no certificate of box in this node's book")

	// The owner met it once: the book holds its (now expired) certificate.
	me, err := mesh.Open(cli.MeshDir())
	require.NoError(t, err)
	require.NoError(t, me.UpdatePeers(func(ps []mesh.Peer) []mesh.Peer {
		for i := range ps {
			if ps[i].Name == "box" {
				ps[i].Cert = &g.Cert
			}
		}

		return ps
	}))

	out, _, err := zm(t, def, "node", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "box · hand · at ", "the book's entry")
	assert.Contains(t, out, " · certificate expired (zmina node renew box)")

	// Another machine at that address, with a key of its own: refused, nothing signed.
	homeC := t.TempDir()
	_, err = mesh.Init(filepath.Join(homeC, ".zmina", "mesh"), "box")
	require.NoError(t, err)
	_, _, err = zm(t, def, "node", "peer", "add", "box", "--cmd", script(homeC))
	require.NoError(t, err)
	require.NoError(t, me.UpdatePeers(func(ps []mesh.Peer) []mesh.Peer {
		for i := range ps {
			if ps[i].Name == "box" {
				ps[i].Addrs = []mesh.Addr{{Cmd: script(homeC)}}
			}
		}

		return ps
	}))
	_, _, err = zm(t, def, "node", "renew", "box")
	require.ErrorContains(t, err, "not box with the key this owner certified")

	// The right machine: renewed, same key, a new expiry; the owner's book holds the new certificate.
	require.NoError(t, me.UpdatePeers(func(ps []mesh.Peer) []mesh.Peer {
		for i := range ps {
			if ps[i].Name == "box" {
				ps[i].Addrs = []mesh.Addr{{Cmd: script(homeB)}}
			}
		}

		return ps
	}))
	out, _, err = zm(t, def, "node", "renew", "box")
	require.NoError(t, err)
	assert.Regexp(t, `^node box · certificate renewed, expires \d{4}-\d\d-\d\d \(in 365 days\)\n$`, out)

	box, err := mesh.Open(boxMesh)
	require.NoError(t, err)
	assert.True(t, box.Cert.Key.Equal(g.Cert.Key))
	assert.True(t, box.Cert.Newer(g.Cert))
	require.NoError(t, box.Cert.Verify(me.Owner))
	require.NoError(t, box.Cert.Expired(time.Now()))

	book, err := me.Peers()
	require.NoError(t, err)
	for _, p := range book {
		if p.Name == "box" {
			assert.Equal(t, box.Cert.At, p.Cert.At)
		}
	}

	out, _, err = zm(t, def, "node", "ls")
	require.NoError(t, err)
	assert.NotContains(t, out, "certificate expired")

	// No address here: renewed by hand.
	require.NoError(t, me.UpdatePeers(func(ps []mesh.Peer) []mesh.Peer {
		for i := range ps {
			if ps[i].Name == "box" {
				ps[i].Addrs = nil
			}
		}

		return ps
	}))
	_, _, err = zm(t, def, "node", "renew", "box")
	require.ErrorContains(t, err, "has no address here")

	// A node without the owner key says where to renew.
	t.Setenv("HOME", homeB)
	_, _, err = zm(t, filepath.Join(homeB, ".zmina", "crew.yaml"), "node", "renew")
	require.ErrorContains(t, err, "does not hold the owner key: renew from the owner's node (zmina node renew box there)")
}

// zmina node revoke: the key of the certificate the book holds goes on the list; the list shows in node ls and doctor;
// revoking twice, an unknown node or this node says why not.
func TestNodeRevoke(t *testing.T) {
	def, _ := nodeHome(t)

	me, err := mesh.Open(cli.MeshDir())
	require.NoError(t, err)

	far := t.TempDir()
	r, err := mesh.Init(far, "box")
	require.NoError(t, err)
	g, err := mesh.SignRequest(cli.MeshDir(), r, time.Now())
	require.NoError(t, err)
	require.NoError(t, me.UpdatePeers(func(ps []mesh.Peer) []mesh.Peer {
		return append(ps, mesh.Peer{Name: "box", Cert: &g.Cert, Source: "hand", Addrs: []mesh.Addr{{Cmd: "false"}}})
	}))

	out, _, err := zm(t, def, "node", "revoke", "box")
	require.NoError(t, err)
	assert.Contains(t, out, "revoked box (key "+keyWord(g.Cert.Key)+"…) · revocation list version 1, 1 keys.")

	out, _, err = zm(t, def, "node", "revoke", "box")
	require.NoError(t, err)
	assert.Equal(t, "box is on the revocation list already (version 1, 1 keys)\n", out)

	out, _, err = zm(t, def, "node", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "  revoked (list version 1): box (key "+keyWord(g.Cert.Key)+"…)\n")
	assert.Contains(t, out, " · key revoked")

	out, _, err = zm(t, def, "node", "ls", "--json")
	require.NoError(t, err)

	var v nodeView
	require.NoError(t, json.Unmarshal([]byte(out), &v))
	require.NotNil(t, v.Revoked)
	assert.EqualValues(t, 1, v.Revoked.Version)

	_, _, err = zm(t, def, "node", "revoke", "nobody")
	require.ErrorContains(t, err, "has not met that node")
	_, _, err = zm(t, def, "node", "revoke", "laptop")
	require.ErrorContains(t, err, "cannot revoke itself")

	var lines []cli.DoctorCheck
	a := &app{App: &cli.App{CrewFile: def, Out: io.Discard, Err: io.Discard}}
	a.checkNode(func(name, level, format string, args ...any) {
		lines = append(lines, checkLine(name, level, format, args...))
	})

	var seen []string
	for _, l := range lines {
		seen = append(seen, l.Detail)
	}

	assert.Contains(t, seen, "revocation list version 1: 1 keys revoked")
}

// A certificate near its end or past it is one item on the owner's todo, from zmina, with the command that renews it: made once
// however many beats, closed once it is fresh, and never a note to the dispatcher. On the owner's node the peers' certificates
// get theirs.
func TestCertBeatPutsAnExpiringCertificateOnTheOwnersTodo(t *testing.T) {
	def, _ := nodeHome(t)
	a := &app{App: &cli.App{CrewFile: def, Out: io.Discard, Err: io.Discard}}
	c, err := crew.Load(def)
	require.NoError(t, err)

	heard := func() (certEvents []events.Event, notes []string, open []asks.Ask) {
		evs, err := cli.EventLog(c).Read(events.Filter{})
		require.NoError(t, err)

		for _, e := range evs {
			if e.Event == "node-cert" {
				certEvents = append(certEvents, e)
			}
		}

		if st, err := shift.Read(c.StateDir()); err == nil {
			notes = st.Notes
		}

		for _, it := range cli.AskStore(c).Pending() {
			if it.By == "zmina housekeeping" {
				open = append(open, it)
			}
		}

		return certEvents, notes, open
	}

	me, err := mesh.Open(cli.MeshDir())
	require.NoError(t, err)
	now := time.Now()

	a.certBeat(me, now)
	evs, notes, open := heard()
	assert.Empty(t, evs, "a fresh certificate says nothing")
	assert.Empty(t, notes)
	assert.Empty(t, open)

	// 25 days from its end.
	certAs(t, 340*certTestDay, 365*certTestDay)
	me, err = mesh.Open(cli.MeshDir())
	require.NoError(t, err)

	a.certBeat(me, now)
	evs, notes, open = heard()
	require.Len(t, evs, 1)
	require.Len(t, open, 1)
	assert.Equal(t, "zmina", open[0].Role, "the item says it is zmina's")
	assert.Equal(t, "cert/laptop", open[0].Cond)
	assert.Contains(t, open[0].Title, "The mesh certificate of laptop expires ")
	assert.Contains(t, open[0].Text, "This node's certificate expires ")
	assert.Contains(t, open[0].Text, "(in 25 days)")
	assert.Contains(t, open[0].Text, "To fix it, run: zmina node renew laptop")
	assert.Empty(t, notes, "nothing goes to the dispatcher")

	a.certBeat(me, now.Add(time.Hour))
	a.certBeat(me, now.Add(50*time.Hour))
	evs, _, open = heard()
	assert.Len(t, evs, 1, "once, however many beats")
	assert.Len(t, open, 1, "one open item for the condition")

	// A peer's certificate, past its end: the owner's node raises that too.
	far := t.TempDir()
	r, err := mesh.Init(far, "box")
	require.NoError(t, err)
	g, err := mesh.SignRequestFor(cli.MeshDir(), r, now.Add(-400*certTestDay), 365*certTestDay)
	require.NoError(t, err)
	require.NoError(t, me.UpdatePeers(func(ps []mesh.Peer) []mesh.Peer {
		return append(ps, mesh.Peer{Name: "box", Cert: &g.Cert, Source: "hand"})
	}))

	a.certBeat(me, now.Add(51*time.Hour))
	evs, _, open = heard()
	require.Len(t, evs, 2)
	require.Len(t, open, 2)
	assert.Contains(t, open[1].Text, "The certificate of box expired ")
	assert.Contains(t, open[1].Text, "To fix it, run: zmina node renew box")

	// Renewed: both items close, by zmina.
	certAs(t, 0, 365*certTestDay)
	require.NoError(t, me.UpdatePeers(func(ps []mesh.Peer) []mesh.Peer {
		for i := range ps {
			if ps[i].Name == "box" {
				fresh, err := mesh.SignRequestFor(cli.MeshDir(), r, now, 365*certTestDay)
				require.NoError(t, err)
				ps[i].Cert = &fresh.Cert
			}
		}

		return ps
	}))

	me, err = mesh.Open(cli.MeshDir())
	require.NoError(t, err)
	a.certBeat(me, now.Add(52*time.Hour))
	_, _, open = heard()
	assert.Empty(t, open, "closed once the certificates are fresh")
}

// Every crew of a node runs the beat, and the certificate is the node's: one item on the owner's todo however many crews there are,
// for this node's certificate and for each peer's alike; the crew that took it keeps it, and the others make none.
func TestCertBeatOfSeveralCrewsOfOneNodeMakesOneItem(t *testing.T) {
	def, ops := nodeHome(t)
	first, second := &app{App: &cli.App{CrewFile: def, Out: io.Discard, Err: io.Discard}}, &app{App: &cli.App{CrewFile: ops, Out: io.Discard, Err: io.Discard}}
	now := time.Now()

	certAs(t, 340*certTestDay, 365*certTestDay)
	me, err := mesh.Open(cli.MeshDir())
	require.NoError(t, err)

	r, err := mesh.Init(t.TempDir(), "box")
	require.NoError(t, err)
	g, err := mesh.SignRequestFor(cli.MeshDir(), r, now.Add(-400*certTestDay), 365*certTestDay)
	require.NoError(t, err)
	require.NoError(t, me.UpdatePeers(func(ps []mesh.Peer) []mesh.Peer {
		return append(ps, mesh.Peer{Name: "box", Cert: &g.Cert, Source: "hand"})
	}))

	items := func() (n int, conds []string) {
		for _, file := range []string{def, ops} {
			for _, it := range zminaItems(t, file) {
				n++

				conds = append(conds, it.Cond)
			}
		}

		return n, conds
	}

	for i := range 3 {
		second.certBeat(me, now.Add(time.Duration(i)*time.Minute))
		first.certBeat(me, now.Add(time.Duration(i)*time.Minute))
	}

	n, conds := items()
	assert.Equal(t, 2, n, "this node's certificate and the peer's: one item each, not one for each crew: %v", conds)
	assert.ElementsMatch(t, []string{"cert/laptop", "cert/box"}, conds)
	assert.Len(t, zminaItems(t, ops), 2, "the crew whose beat came first holds them")
	assert.Empty(t, zminaItems(t, def))

	// Renewed: the crew that holds the items closes them.
	certAs(t, 0, 365*certTestDay)
	require.NoError(t, me.UpdatePeers(func(ps []mesh.Peer) []mesh.Peer {
		fresh, err := mesh.SignRequestFor(cli.MeshDir(), r, now, 365*certTestDay)
		require.NoError(t, err)

		for i := range ps {
			ps[i].Cert = &fresh.Cert
		}

		return ps
	}))

	me, err = mesh.Open(cli.MeshDir())
	require.NoError(t, err)

	first.certBeat(me, now.Add(time.Hour))
	second.certBeat(me, now.Add(time.Hour))

	n, _ = items()
	assert.Zero(t, n)
}

// ageDuties makes every hold in the machine's claims as old as by, as if its holder had been silent that long.
func ageDuties(t *testing.T, by time.Duration) {
	t.Helper()

	path := filepath.Join(zminaHome(), "claims.json")

	raw, err := os.ReadFile(path)
	require.NoError(t, err)

	var book map[string]any
	require.NoError(t, json.Unmarshal(raw, &book))

	duties, _ := book["duties"].(map[string]any)
	require.NotEmpty(t, duties)

	for _, v := range duties {
		v.(map[string]any)["at"] = time.Now().Add(-by).UTC().Format(time.RFC3339Nano)
	}

	raw, err = json.Marshal(book)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, raw, 0o600))
}

// The crew that held the duty stops: the one that takes it over closes the item left in the stopped crew's todo and has its own, and
// the stopped crew, back, finds nothing to do. A crew whose state is locked this moment is not waited for: its item stays until its
// own beat closes it.
func TestCertBeatOfTheCrewThatTakesTheDutyClosesTheLastHoldersItem(t *testing.T) {
	def, ops := nodeHome(t)
	first, second := &app{App: &cli.App{CrewFile: ops, Out: io.Discard, Err: io.Discard}}, &app{App: &cli.App{CrewFile: def, Out: io.Discard, Err: io.Discard}}
	now := time.Now()

	certAs(t, 340*certTestDay, 365*certTestDay)
	me, err := mesh.Open(cli.MeshDir())
	require.NoError(t, err)

	first.certBeat(me, now)
	require.Len(t, zminaItems(t, ops), 1)
	second.certBeat(me, now)
	require.Empty(t, zminaItems(t, def), "ops holds it")

	// ops stops; its hold is old.
	ageDuties(t, claimTTL+time.Minute)
	second.certBeat(me, now.Add(time.Minute))

	require.Len(t, zminaItems(t, def), 1, "def has its own")
	assert.Empty(t, zminaItems(t, ops), "and ops's is closed, though ops is not running")

	closed, err := cli.AskStore(mustCrew(t, ops)).Get("A-1")
	require.NoError(t, err)
	assert.Contains(t, closed.Answer, "another crew of this machine keeps it now")

	first.certBeat(me, now.Add(2*time.Minute))
	assert.Empty(t, zminaItems(t, ops), "ops, back, makes none")
	assert.Len(t, zminaItems(t, def), 1)

	// And once more, def stops and ops takes it over, while def's state is locked by another zmina: nothing waits for it.
	ageDuties(t, claimTTL+time.Minute)

	l, err := shift.Lock(mustCrew(t, def).StateDir())
	require.NoError(t, err)

	first.certBeat(me, now.Add(3*time.Minute))
	l.Release()

	assert.Len(t, zminaItems(t, ops), 1, "ops has its own")
	assert.Len(t, zminaItems(t, def), 1, "def's stays: it could not be reached")

	second.certBeat(me, now.Add(4*time.Minute))
	assert.Empty(t, zminaItems(t, def), "def's own beat closes it, the duty being ops's")
	assert.Len(t, zminaItems(t, ops), 1)
}

// What the owner closed stays closed when the duty changes hands: the crew that takes it over makes no item again for a certificate
// that is still near its end, and a certificate that runs out again after it was renewed is a new item.
func TestCertBeatKeepsTheOwnersCloseWhenTheDutyChangesHands(t *testing.T) {
	def, ops := nodeHome(t)
	first, second := &app{App: &cli.App{CrewFile: ops, Out: io.Discard, Err: io.Discard}}, &app{App: &cli.App{CrewFile: def, Out: io.Discard, Err: io.Discard}}
	now := time.Now()

	certAs(t, 340*certTestDay, 365*certTestDay)
	me, err := mesh.Open(cli.MeshDir())
	require.NoError(t, err)

	first.certBeat(me, now)

	items := zminaItems(t, ops)
	require.Len(t, items, 1)

	// The owner puts it aside; the holder's next beat sees it so.
	_, err = cli.AskStore(mustCrew(t, ops)).Close(items[0].ID, asks.Done, "later", now)
	require.NoError(t, err)
	first.certBeat(me, now.Add(time.Minute))

	// ops stops; def takes the duty over and makes nothing.
	ageDuties(t, claimTTL+time.Minute)
	second.certBeat(me, now.Add(2*time.Minute))
	second.certBeat(me, now.Add(3*time.Minute))
	assert.Empty(t, zminaItems(t, def), "the owner said later")
	assert.Empty(t, zminaItems(t, ops))

	// Renewed: def settles, and forgets what the owner said; at the next end it is a new item.
	certAs(t, 0, 365*certTestDay)
	me, err = mesh.Open(cli.MeshDir())
	require.NoError(t, err)
	second.certBeat(me, now.Add(4*time.Minute))

	certAs(t, 340*certTestDay, 365*certTestDay)
	me, err = mesh.Open(cli.MeshDir())
	require.NoError(t, err)
	second.certBeat(me, now.Add(5*time.Minute))
	assert.Len(t, zminaItems(t, def), 1)
}

// An address book that does not read says nothing of the peers' certificates: the items made for them stay open, none is made
// for a read that failed, and the item for this node's own certificate goes on as it was.
func TestCertBeatThatCannotReadThePeersClosesAndRaisesNothingForThem(t *testing.T) {
	def, _ := nodeHome(t)
	a := &app{App: &cli.App{CrewFile: def, Out: io.Discard, Err: io.Discard}}
	now := time.Now()

	certAs(t, 340*certTestDay, 365*certTestDay)
	me, err := mesh.Open(cli.MeshDir())
	require.NoError(t, err)

	r, err := mesh.Init(t.TempDir(), "box")
	require.NoError(t, err)
	g, err := mesh.SignRequestFor(cli.MeshDir(), r, now.Add(-400*certTestDay), 365*certTestDay)
	require.NoError(t, err)
	require.NoError(t, me.UpdatePeers(func(ps []mesh.Peer) []mesh.Peer {
		return append(ps, mesh.Peer{Name: "box", Cert: &g.Cert, Source: "hand"})
	}))

	conds := func() []string {
		var out []string
		for _, it := range zminaItems(t, def) {
			out = append(out, it.Cond)
		}

		return out
	}

	a.certBeat(me, now)
	require.ElementsMatch(t, []string{"cert/laptop", "cert/box"}, conds())

	// The book is torn: the read fails, whatever the certificates say.
	raw, err := os.ReadFile(filepath.Join(cli.MeshDir(), "peers.json"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(cli.MeshDir(), "peers.json"), []byte("{torn"), 0o600))

	a.certBeat(me, now.Add(time.Hour))
	a.certBeat(me, now.Add(2*time.Hour))
	assert.ElementsMatch(t, []string{"cert/laptop", "cert/box"}, conds(), "the peer's item stays open, nothing new")

	// And with this node's own certificate fresh meanwhile, only its item closes: the peers are not known.
	certAs(t, 0, 365*certTestDay)
	me, err = mesh.Open(cli.MeshDir())
	require.NoError(t, err)

	a.certBeat(me, now.Add(3*time.Hour))
	assert.Equal(t, []string{"cert/box"}, conds(), "the node's own was read, so it closed; the peer's was not, so it stayed")

	// The book reads again, the certificate of box still past its end: still one item.
	require.NoError(t, os.WriteFile(filepath.Join(cli.MeshDir(), "peers.json"), raw, 0o600))
	a.certBeat(me, now.Add(4*time.Hour))
	assert.Equal(t, []string{"cert/box"}, conds())
}

// zmina doctor carries the node's lines on a machine that is a node, and none on one that is not.
func TestDoctorShowsTheNodeOnlyOnANode(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ZMINA_ROLE", "")

	file := filepath.Join(home, ".zmina", "crew.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o700))
	require.NoError(t, os.WriteFile(file, []byte("namespace: "+filepath.Join(home, "ns")+"\ndir: "+home+
		"\nclaude: /usr/bin/true\nremote_control: false\nroles:\n  dispatcher:\n    boot: hello\n"), 0o600))

	nodeLines := func() []cli.DoctorCheck {
		var out []cli.DoctorCheck

		for _, c := range (&app{App: &cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard}}).diagnose() {
			if c.Name == "node" {
				out = append(out, c)
			}
		}

		return out
	}

	assert.Empty(t, nodeLines(), "not a node: nothing")

	_, _, err := zm(t, file, "node", "init", "--name", "laptop", "--owner")
	require.NoError(t, err)

	lines := nodeLines()
	require.Len(t, lines, 1)
	assert.Equal(t, "ok", lines[0].Level)
	assert.Contains(t, lines[0].Detail, "laptop: certificate expires ")
}

// A certificate with an expiry is not issued while a peer this node met says no terminal_v2: a zmina from before
// expiries would refuse its holder. The old form (--days 0) still goes, and a peer not met is not asked about.
func TestExpiringCertificatesWaitForOlderPeers(t *testing.T) {
	def, _ := nodeHome(t)

	me, err := mesh.Open(cli.MeshDir())
	require.NoError(t, err)

	peer := func(name string, met, v2 bool) mesh.Peer {
		r, err := mesh.Init(t.TempDir(), name)
		require.NoError(t, err)

		g, err := mesh.SignRequest(cli.MeshDir(), r, time.Now())
		require.NoError(t, err)

		p := mesh.Peer{Name: name, Cert: &g.Cert, Source: "hand", TerminalV2: v2}
		if met {
			p.OK = time.Now()
		}

		return p
	}

	older := peer("older", true, false)
	require.NoError(t, me.UpdatePeers(func(ps []mesh.Peer) []mesh.Peer {
		return append(ps, older, peer("newer", true, true), peer("unmet", false, false))
	}))

	_, _, err = zm(t, def, "node", "renew")
	require.ErrorContains(t, err, "older did not say terminal_v2 in its last session")
	assert.NotContains(t, err.Error(), "newer")
	assert.NotContains(t, err.Error(), "unmet")
	assert.ErrorContains(t, err, "--days 0")

	req, _ := json.Marshal(mesh.Request{Name: "far", Key: older.Cert.Key})
	_, err = zmIn(t, def, string(req), "node", "sign")
	require.ErrorContains(t, err, "older did not say terminal_v2")

	_, _, err = zm(t, def, "node", "enroll", "far", "--cmd", "false")
	require.ErrorContains(t, err, "older did not say terminal_v2")

	out, _, err := zm(t, def, "node", "renew", "--days", "0")
	require.NoError(t, err)
	assert.Equal(t, "node laptop · certificate renewed, no expiry\n", out)

	// It updated: the next session said so.
	require.NoError(t, me.UpdatePeers(func(ps []mesh.Peer) []mesh.Peer {
		for i := range ps {
			if ps[i].Name == "older" {
				ps[i].TerminalV2 = true
			}
		}

		return ps
	}))
	_, _, err = zm(t, def, "node", "renew")
	require.NoError(t, err)
}
