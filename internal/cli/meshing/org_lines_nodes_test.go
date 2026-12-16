package meshing_test

import (
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/meshing"
	"github.com/iamnikolie/zmina/internal/cli/ops/crewline"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/message"
	"github.com/iamnikolie/zmina/internal/org"
	"github.com/iamnikolie/zmina/internal/peercli"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// orgNodesCrew is a member crew's file with roles dispatcher, dev and analyst on one node: org: says the organization
// ("" for none), %s is the crew's name.
func orgNodesCrew(orgName string) string {
	head := ""
	if orgName != "" {
		head = "org: " + orgName + "\n"
	}

	return head + "name: %s\nnamespace: ~/ns\ndir: ~\nroles:\n  dispatcher: {}\n  dev: {}\n  analyst: {}\n"
}

// newOrgNodesWorld is linesWorld with crew web on alpha and crew office on beta, and organization acme declared over
// them (web on alpha, office on beta), held by both nodes.
func newOrgNodesWorld(t *testing.T, webBody, officeBody string) *linesWorld {
	t.Helper()

	w := newLinesWorldOf(t, "web", webBody, "office", officeBody)

	w.orgSet("acme", "--home", "alpha", "--member", "web=alpha", "--member", "office=beta")

	return w
}

// orgSet is zmina org set by the owner's hand on alpha, its declaration then carried to beta.
func (w *linesWorld) orgSet(name string, args ...string) {
	w.t.Helper()

	_, err := w.on("alpha", "", append([]string{"org", "set", name}, args...)...)
	require.NoError(w.t, err)

	w.carryOrg(name)
}

// carryOrg puts alpha's declaration of name on beta, as the owner's push does.
func (w *linesWorld) carryOrg(name string) {
	w.t.Helper()

	a, err := mesh.Open(filepath.Join(w.homeA, ".zmina", "mesh"))
	require.NoError(w.t, err)

	d, err := org.Store{Dir: filepath.Join(w.homeA, ".zmina", "orgs")}.Load(name, a.Owner)
	require.NoError(w.t, err)

	b, err := mesh.Open(filepath.Join(w.homeB, ".zmina", "mesh"))
	require.NoError(w.t, err)

	_, err = org.Store{Dir: filepath.Join(w.homeB, ".zmina", "orgs")}.Put(d, b.Owner)
	require.NoError(w.t, err)
}

// crewOn writes a crew file of key under node's home and returns its path.
func (w *linesWorld) crewOn(node, key, body string) string {
	w.t.Helper()

	home := w.homeA
	if node == "beta" {
		home = w.homeB
	}

	file := filepath.Join(home, ".zmina", key, "crew.yaml")
	require.NoError(w.t, os.MkdirAll(filepath.Dir(file), 0o700))
	require.NoError(w.t, os.WriteFile(file, []byte(fmt.Sprintf(body, fmt.Sprintf("%s%d", key, time.Now().UnixNano()%1_000_000_000))), 0o600))

	return file
}

// showOn is zmina message show id by the owner's hand on alpha, for the crew in file.
func (w *linesWorld) showOn(file, id string) string {
	w.t.Helper()

	w.t.Setenv("HOME", w.homeA)

	out, _, err := zm(w.t, file, "message", "show", id)
	require.NoError(w.t, err)

	return out
}

// TestOrgLineAcrossNodesAndItsAnswer: dev of web on alpha writes analyst of office on beta; the line waits for analyst
// as data from dev@alpha/web with an ack id, the answer comes back the same way with alpha's next sync, and web's
// message show follows the line to read.
func TestOrgLineAcrossNodesAndItsAnswer(t *testing.T) {
	w := newOrgNodesWorld(t, orgNodesCrew("acme"), orgNodesCrew("acme"))

	out, err := w.on("alpha", "dev", "send", "office/analyst", "q")
	require.NoError(t, err)

	id := requestOf(t, out)
	assert.Contains(t, out, "queued "+id+": a line for office/analyst on beta\nhanded over to beta: queued for its role ", out)
	assert.Contains(t, out, "receipts: zmina lines receipts show "+id)

	in := w.inbox("beta", "analyst")
	require.Len(t, in, 1)
	assert.True(t, strings.HasPrefix(in[0], "from dev@alpha/web: "+peercli.RemoteWrap+"«q» — answer: zmina send web/dev \"<one line>\""), in[0])
	ack := ackIDRe.FindString(in[0])
	require.NotEmpty(t, ack, in[0])

	// The answer: beta knows no way to alpha, so alpha's next sync takes it.
	out, err = w.on("beta", "analyst", "send", "web/dev", "a")
	require.NoError(t, err)
	answer := requestOf(t, out)
	assert.Contains(t, out, "a line for web/dev on alpha")

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	back := w.inbox("alpha", "dev")
	require.Len(t, back, 1)
	assert.True(t, strings.HasPrefix(back[0], "from analyst@beta/office: "+peercli.RemoteWrap+"«a» — answer: zmina send office/analyst "), back[0])

	// analyst acks the line: its receipts go back to web with alpha's next sync.
	out, err = w.on("beta", "analyst", "ack", ack)
	require.NoError(t, err)
	assert.Contains(t, out, "acked "+ack)
	w.reconcile("beta")

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	out, err = w.on("alpha", "", "message", "show", id)
	require.NoError(t, err)
	assert.Contains(t, out, "dev@alpha/web → analyst@beta/office")
	assert.Contains(t, out, "read reported by destination: ")

	out, err = w.on("beta", "", "message", "show", answer)
	require.NoError(t, err)
	assert.Contains(t, out, "analyst@beta/office → dev@alpha/web")

	// node ls says the word each side said.
	out, err = w.on("alpha", "", "node", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "org_lines")
	assert.NotContains(t, out, "no org_lines")
}

// TestOrgLineAcrossNodesNamesTheNode: a crew the declaration binds to two nodes is reached only by an address that names
// one, never the first of them.
func TestOrgLineAcrossNodesNamesTheNode(t *testing.T) {
	w := newOrgNodesWorld(t, orgNodesCrew("acme"), orgNodesCrew("acme"))

	w.orgSet("acme", "--member", "office=beta,gamma")

	_, err := w.on("alpha", "dev", "send", "office/analyst", "q")
	require.ErrorContains(t, err, "organization acme rev 2 binds crew office to beta, gamma: name the node, "+
		"beta/office/analyst or gamma/office/analyst")

	assert.Empty(t, w.inbox("beta", "analyst"))

	out, err := w.on("alpha", "dev", "send", "beta/office/analyst", "q")
	require.NoError(t, err)
	assert.Contains(t, out, "handed over to beta: queued for its role ")

	// The answer names alpha only when web is bound to more than one node: it is not.
	in := w.inbox("beta", "analyst")
	require.Len(t, in, 1)
	assert.Contains(t, in[0], "answer: zmina send web/dev ")
}

// TestOrgLineAcrossNodesToARolePlacedElsewhere: office runs on beta and gamma and places analyst on gamma; beta does not
// carry a line for it on, and web gets a rejected receipt naming the placement.
func TestOrgLineAcrossNodesToARolePlacedElsewhere(t *testing.T) {
	office := "org: acme\nname: %s\nnamespace: ~/ns\ndir: ~\nhome: beta\nnodes:\n  beta: {}\n  gamma: {}\n" +
		"roles:\n  dispatcher: {}\n  dev: {place: beta}\n  analyst: {place: gamma}\n"
	w := newOrgNodesWorld(t, orgNodesCrew("acme"), office)

	out, err := w.on("alpha", "dev", "send", "office/analyst", "q")
	require.NoError(t, err)

	id := requestOf(t, out)
	assert.Contains(t, out, "handed over to beta: refused: ")
	assert.Empty(t, w.inbox("beta", "analyst"))

	out = w.showOn(w.fileA, id)
	assert.Contains(t, out, id+" · line · refused: ")
	assert.Contains(t, out, "rejected by destination: ")
	assert.Contains(t, out, "analyst is placed on gamma, not on beta: a line for it is not carried on")

	in := w.inbox("alpha", "dev")
	require.NotEmpty(t, in)
	assert.Contains(t, in[len(in)-1], "your line "+id+" to office/analyst on beta was refused there: ")
}

// forgeTo queues on alpha a typed body of kind from crew key's fromRole to toRole at to, with its record in key's store
// on alpha, as a zmina that skipped its own checks would, and hands it on with alpha's sync.
func (w *linesWorld) forgeTo(key string, to mesh.Address, kind, fromRole, toRole string, payload any) string {
	w.t.Helper()

	me, err := mesh.Open(filepath.Join(w.homeA, ".zmina", "mesh"))
	require.NoError(w.t, err)

	now := time.Now()
	rid, err := mesh.NewRequestID(me.Name, now)
	require.NoError(w.t, err)

	b, err := mesh.NewCrewBody(kind, rid, fromRole, toRole, "", payload)
	require.NoError(w.t, err)

	e, err := me.NewCrewEnvelope(key, to, b, now)
	require.NoError(w.t, err)

	c, err := crew.Load(filepath.Join(w.homeA, ".zmina", key, "crew.yaml"))
	require.NoError(w.t, err)
	require.NoError(w.t, crewline.CrewLineStore(c).SaveOut(message.CrewLineOut{RequestID: rid, Envelope: e.ID,
		From: mesh.Address{Node: "alpha", Crew: key}.String(), FromRole: fromRole, To: to.String(), ToRole: toRole, Head: "forged", Sent: now}))
	require.NoError(w.t, me.Queue(e))

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(w.t, err)

	return rid
}

// TestOrgLineAcrossNodesReceiverChecks: what a writer's zmina could skip, beta checks for itself and refuses with a
// receipt: a task request between crews, a crew claimed by a node of the owner the declaration does not bind it to,
// a crew of another organization.
func TestOrgLineAcrossNodesReceiverChecks(t *testing.T) {
	w := newOrgNodesWorld(t, orgNodesCrew("acme"), orgNodesCrew("acme"))
	office := mesh.Address{Node: "beta", Crew: "office"}

	// A task is office's own ledger's: a typed task request from web's role is refused at beta.
	id := w.forgeTo("web", office, mesh.KindTaskRequest, "dev", "analyst", mesh.TaskRequest{Title: "x", Asked: "do x"})
	assert.Contains(t, w.showOn(w.fileA, id), "between crews only a line and its receipts go, and a task is its own crew's ledger's; "+
		"the role is reached by a line: zmina send office/analyst")
	assert.Empty(t, w.inbox("beta", "analyst"))

	// ops is a member bound to beta; alpha, a node of the same owner, speaks for it in vain.
	w.orgSet("acme", "--member", "ops=beta")
	ops := w.crewOn("alpha", "ops", orgNodesCrew("acme"))

	id = w.forgeTo("ops", office, mesh.KindCrewLine, "dev", "analyst", mesh.CrewLine{Text: "forged", Org: "acme", Rev: 2})
	assert.Contains(t, w.showOn(ops, id), "organization acme rev 2 binds crew ops to beta, not to node alpha: a node of the owner "+
		"that is not bound to the crew does not speak for it")
	assert.Empty(t, w.inbox("beta", "analyst"))

	// hq on beta stands in organization other: web's role reaches none of its roles, by the CLI or a forged line.
	hq := w.crewOn("beta", "hq", orgNodesCrew("other"))
	w.orgSet("other", "--home", "beta", "--member", "hq=beta", "--member", "lab=alpha")

	_, err := w.on("alpha", "dev", "send", "hq/analyst", "q")
	require.ErrorContains(t, err, "organization acme rev 2 does not list crew hq (crews: office, ops, web)")

	id = w.forgeTo("web", mesh.Address{Node: "beta", Crew: "hq"}, mesh.KindCrewLine, "dev", "analyst",
		mesh.CrewLine{Text: "forged", Org: "acme", Rev: 2})
	assert.Contains(t, w.showOn(w.fileA, id), "crew hq's file says org: other, and the line was written under organization acme: "+
		"one organization's line opens nothing for another's crew")

	w.t.Setenv("HOME", w.homeB)
	st, err := shift.Read(filepath.Dir(hq))
	w.t.Setenv("HOME", w.homeA)
	require.NoError(t, err)

	if rs := st.Roles["analyst"]; rs != nil {
		assert.Empty(t, rs.Inbox)
	}
}

// TestOrgLineAcrossNodesNeedsBothSides: office's file on beta says no org:, so beta opens nothing for it whatever the
// declaration lists, and web gets a rejected receipt saying so.
func TestOrgLineAcrossNodesNeedsBothSides(t *testing.T) {
	w := newOrgNodesWorld(t, orgNodesCrew("acme"), orgNodesCrew(""))

	out, err := w.on("alpha", "dev", "send", "office/analyst", "q")
	require.NoError(t, err)

	id := requestOf(t, out)
	assert.Contains(t, out, "handed over to beta: refused: ")
	assert.Empty(t, w.inbox("beta", "analyst"))
	assert.Contains(t, w.showOn(w.fileA, id), "office says no org:, so it is in no organization: nothing opens across crews")
}

// TestOrgLineWaitsForTheDeclarationOnTheReceiver: alpha holds acme's declaration and told beta its rev; beta holds none
// yet, so the line waits on alpha rather than being refused on stale evidence, and goes once the owner's push brings
// the declaration to beta.
func TestOrgLineWaitsForTheDeclarationOnTheReceiver(t *testing.T) {
	w := newLinesWorldOf(t, "web", orgNodesCrew("acme"), "office", orgNodesCrew("acme"))

	_, err := w.on("alpha", "", "org", "set", "acme", "--home", "alpha", "--member", "web=alpha", "--member", "office=beta")
	require.NoError(t, err)

	out, err := w.on("alpha", "dev", "send", "office/analyst", "q")
	require.NoError(t, err)

	id := requestOf(t, out)
	assert.Contains(t, out, "it waits here: ")
	assert.Contains(t, out, "alpha told rev 1 of organization acme and beta holds none")
	assert.Empty(t, w.inbox("beta", "analyst"))
	assert.NotContains(t, w.showOn(w.fileA, id), "refused")

	w.carryOrg("acme")

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	in := w.inbox("beta", "analyst")
	require.Len(t, in, 1)
	assert.True(t, strings.HasPrefix(in[0], "from dev@alpha/web: "), in[0])
}

// TestOrgLineAcrossNodesRevokedBeforeDelivery: a line beta took while both crews stood in acme is dropped at delivery
// once the owner's next rev, on beta, takes web out; web gets a rejected receipt and dev is told.
func TestOrgLineAcrossNodesRevokedBeforeDelivery(t *testing.T) {
	w := newOrgNodesWorld(t, orgNodesCrew("acme"), orgNodesCrew("acme"))

	out, err := w.on("alpha", "dev", "send", "office/analyst", "q")
	require.NoError(t, err)

	id := requestOf(t, out)
	require.Len(t, w.inbox("beta", "analyst"), 1)

	w.orgSet("acme", "--drop", "web", "--home", "beta")

	w.as("beta", func(file string) {
		b := over(&cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard})
		require.NoError(t, b.WithState(func(s *shift.Shift) error {
			s.DeliverTo("analyst")

			return nil
		}))
	})

	assert.Empty(t, w.inbox("beta", "analyst"))

	w.reconcile("beta")

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	out = w.showOn(w.fileA, id)
	assert.Contains(t, out, id+" · line · refused: refused at delivery: ")
	assert.Contains(t, out, "rejected by destination: ")

	in := w.inbox("alpha", "dev")
	require.NotEmpty(t, in)
	assert.Contains(t, in[len(in)-1], "your line "+id+" to office/analyst on beta was refused there: refused at delivery: ")
}

// deliverOnBeta is one delivery pass of role's queue on beta, in this process.
func (w *linesWorld) deliverOnBeta(role string) {
	w.t.Helper()

	w.as("beta", func(file string) {
		b := over(&cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard})
		require.NoError(w.t, b.WithState(func(s *shift.Shift) error {
			s.DeliverTo(role)

			return nil
		}))
	})
}

// TestOrgLineHeldAtDeliveryWhileANewerRevIsElsewhere: beta took a line at rev 1; the owner's rev 2 drops web and alpha,
// which holds it, tells beta so before any push reaches beta. The line is held in analyst's queue, neither delivered nor
// refused, until rev 2 is on beta; then it is refused at delivery and web is told.
func TestOrgLineHeldAtDeliveryWhileANewerRevIsElsewhere(t *testing.T) {
	w := newOrgNodesWorld(t, orgNodesCrew("acme"), orgNodesCrew("acme"))

	out, err := w.on("alpha", "dev", "send", "office/analyst", "q")
	require.NoError(t, err)

	id := requestOf(t, out)
	require.Len(t, w.inbox("beta", "analyst"), 1)

	_, err = w.on("alpha", "", "org", "set", "acme", "--drop", "web", "--home", "beta")
	require.NoError(t, err)

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	w.deliverOnBeta("analyst")

	in := w.inbox("beta", "analyst")
	require.Len(t, in, 1, "held, not dropped")
	assert.True(t, strings.HasPrefix(in[0], "from dev@alpha/web: "), in[0])
	assert.NotContains(t, w.showOn(w.fileA, id), "refused")

	w.carryOrg("acme")
	w.deliverOnBeta("analyst")
	assert.Empty(t, w.inbox("beta", "analyst"))

	w.reconcile("beta")

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	out = w.showOn(w.fileA, id)
	assert.Contains(t, out, id+" · line · refused: refused at delivery: organization acme rev 2 does not list crew web")
}

// gamma is a third node of the owner, with a crew lab, that reaches beta by the same command alpha does. It holds rev
// of the declaration given (raw, owner-signed) and returns a func that syncs it with beta.
func (w *linesWorld) gamma(decl []byte) func() {
	w.t.Helper()

	home := filepath.Join(filepath.Dir(w.homeA), "c")
	file := filepath.Join(home, ".zmina", "lab", "crew.yaml")
	require.NoError(w.t, os.MkdirAll(filepath.Dir(file), 0o700))
	require.NoError(w.t, os.WriteFile(file, []byte(fmt.Sprintf(orgNodesCrew(""), fmt.Sprintf("lab%d", time.Now().UnixNano()%1_000_000_000))), 0o600))

	r, err := mesh.Init(filepath.Join(home, ".zmina", "mesh"), "gamma")
	require.NoError(w.t, err)
	g, err := mesh.SignRequest(filepath.Join(w.homeA, ".zmina", "mesh"), r, time.Now())
	require.NoError(w.t, err)
	require.NoError(w.t, mesh.Accept(filepath.Join(home, ".zmina", "mesh"), g))

	c, err := mesh.Open(filepath.Join(home, ".zmina", "mesh"))
	require.NoError(w.t, err)

	d, err := org.Decode(decl)
	require.NoError(w.t, err)
	_, err = org.Store{Dir: filepath.Join(home, ".zmina", "orgs")}.Put(d, c.Owner)
	require.NoError(w.t, err)

	script := filepath.Join(w.t.TempDir(), "beta-zmina")
	require.NoError(w.t, os.WriteFile(script, []byte("#!/bin/sh\nHOME='"+w.homeB+"' ZMINA_ROLE= ZMINA_TELL_RECEIPTS_PROCESS=1 exec '"+
		os.Args[0]+"' -test.run='^TestTellReceiptsHelperProcess$' -- \"$@\"\n"), 0o700))

	w.t.Setenv("HOME", home)
	_, _, err = zm(w.t, file, "node", "peer", "add", "beta", "--cmd", script)
	w.t.Setenv("HOME", w.homeA)
	require.NoError(w.t, err)

	return func() {
		w.t.Helper()

		w.t.Setenv("HOME", home)
		_, _, err := zm(w.t, file, "node", "sync")
		w.t.Setenv("HOME", w.homeA)
		require.NoError(w.t, err)
	}
}

// TestOrgLineWaitsWhileAnotherNodeToldANewerRev: rev 2, dropping web, is on gamma only; alpha, the writer's node, and
// beta hold rev 1. Once gamma has told beta its rev, a line from web waits rather than being admitted on beta's stale
// rev 1, and is refused once rev 2 is on beta.
func TestOrgLineWaitsWhileAnotherNodeToldANewerRev(t *testing.T) {
	w := newOrgNodesWorld(t, orgNodesCrew("acme"), orgNodesCrew("acme"))

	path := filepath.Join(w.homeA, ".zmina", "orgs", "acme", "org.json")
	rev1, err := os.ReadFile(path)
	require.NoError(t, err)

	_, err = w.on("alpha", "", "org", "set", "acme", "--drop", "web", "--home", "beta")
	require.NoError(t, err)

	rev2, err := os.ReadFile(path)
	require.NoError(t, err)

	// alpha is back on rev 1, as if rev 2 had been made and pushed elsewhere.
	require.NoError(t, os.WriteFile(path, rev1, 0o600))

	syncGamma := w.gamma(rev2)
	syncGamma()

	out, err := w.on("alpha", "dev", "send", "office/analyst", "q")
	require.NoError(t, err)

	id := requestOf(t, out)
	assert.Contains(t, out, "it waits here: ")
	assert.Contains(t, out, "gamma told rev 2 of organization acme and beta holds rev 1")
	assert.Empty(t, w.inbox("beta", "analyst"))

	d, err := org.Decode(rev2)
	require.NoError(t, err)

	b, err := mesh.Open(filepath.Join(w.homeB, ".zmina", "mesh"))
	require.NoError(t, err)

	_, err = org.Store{Dir: filepath.Join(w.homeB, ".zmina", "orgs")}.Put(d, b.Owner)
	require.NoError(t, err)

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	assert.Empty(t, w.inbox("beta", "analyst"))
	assert.Contains(t, w.showOn(w.fileA, id), "organization acme rev 2 does not list crew web")
}

// tellAlpha is a third node of the owner, gamma, holding the declaration given (raw, owner-signed), that has one signed
// session with alpha and none with beta: only alpha learns its rev.
func (w *linesWorld) tellAlpha(decl []byte) {
	w.t.Helper()

	dir := filepath.Join(filepath.Dir(w.homeA), "g", ".zmina", "mesh")
	r, err := mesh.Init(dir, "gamma")
	require.NoError(w.t, err)
	grant, err := mesh.SignRequest(filepath.Join(w.homeA, ".zmina", "mesh"), r, time.Now())
	require.NoError(w.t, err)
	require.NoError(w.t, mesh.Accept(dir, grant))

	g, err := mesh.Open(dir)
	require.NoError(w.t, err)

	d, err := org.Decode(decl)
	require.NoError(w.t, err)
	_, err = org.Store{Dir: filepath.Join(filepath.Dir(dir), "orgs")}.Put(d, g.Owner)
	require.NoError(w.t, err)
	g.Orgs = func() []mesh.OrgRev { return []mesh.OrgRev{{Name: d.Name, Rev: d.Rev}} }

	a, err := mesh.Open(filepath.Join(w.homeA, ".zmina", "mesh"))
	require.NoError(w.t, err)

	client, server := net.Pipe()
	defer func() { _ = client.Close() }()

	require.NoError(w.t, client.SetDeadline(time.Now().Add(10*time.Second)))
	require.NoError(w.t, server.SetDeadline(time.Now().Add(10*time.Second)))

	deliver := func(string, string, string, string, time.Time) error { return nil }
	done := make(chan error, 1)

	go func() { defer func() { _ = server.Close() }(); done <- g.Serve(server, deliver, time.Now) }()

	_, _, _, err = a.Call(client, "gamma", deliver, time.Now)
	require.NoError(w.t, err)
	require.NoError(w.t, <-done)
}

// staleOnAlpha makes rev 2 of acme, dropping web, and leaves alpha on rev 1, as if rev 2 had been made and pushed
// elsewhere; it returns rev 2, raw.
func (w *linesWorld) staleOnAlpha() []byte {
	w.t.Helper()

	path := filepath.Join(w.homeA, ".zmina", "orgs", "acme", "org.json")
	rev1, err := os.ReadFile(path)
	require.NoError(w.t, err)

	_, err = w.on("alpha", "", "org", "set", "acme", "--drop", "web", "--home", "beta")
	require.NoError(w.t, err)

	rev2, err := os.ReadFile(path)
	require.NoError(w.t, err)
	require.NoError(w.t, os.WriteFile(path, rev1, 0o600))

	return rev2
}

// TestOrgLineNotSentWhileItsNodeKnowsANewerRev: alpha and beta hold acme rev 1; gamma holds rev 2, which drops web, and
// has told alpha only. A line from web is not written at all: alpha knows its rev 1 is stale, and stale evidence opens
// nothing, even where the receiver, beta, knows no better.
func TestOrgLineNotSentWhileItsNodeKnowsANewerRev(t *testing.T) {
	w := newOrgNodesWorld(t, orgNodesCrew("acme"), orgNodesCrew("acme"))

	w.tellAlpha(w.staleOnAlpha())

	out, err := w.on("alpha", "dev", "send", "office/analyst", "q")
	require.Error(t, err, out)
	assert.Contains(t, err.Error(), "send to office/analyst: not sent: gamma told rev 2 of organization acme and alpha holds rev 1")
	assert.Empty(t, w.inbox("beta", "analyst"))

	a, err := mesh.Open(filepath.Join(w.homeA, ".zmina", "mesh"))
	require.NoError(t, err)

	queuedEnv, err := a.Outbox()
	require.NoError(t, err)
	assert.Empty(t, queuedEnv)
}

// TestOrgLineQueuedBeforeANewerRevWaitsAtItsWriter: a line from web is queued on alpha under rev 1 while beta is out of
// reach; then gamma tells alpha of rev 2. The line is not handed over under the rev alpha now knows is stale: it waits
// in alpha's outbox, with why, and beta never sees it.
func TestOrgLineQueuedBeforeANewerRevWaitsAtItsWriter(t *testing.T) {
	w := newOrgNodesWorld(t, orgNodesCrew("acme"), orgNodesCrew("acme"))

	a, err := mesh.Open(filepath.Join(w.homeA, ".zmina", "mesh"))
	require.NoError(t, err)

	book, err := a.Peers()
	require.NoError(t, err)

	i := slices.IndexFunc(book, func(p mesh.Peer) bool { return p.Name == "beta" })
	require.GreaterOrEqual(t, i, 0)
	require.NotEmpty(t, book[i].Addrs)

	script := book[i].Addrs[0].Cmd
	reach, err := os.ReadFile(script)
	require.NoError(t, err)

	// beta is out of reach: the line stays queued on alpha.
	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\nexit 1\n"), 0o700))

	out, err := w.on("alpha", "dev", "send", "office/analyst", "q")
	require.NoError(t, err)

	id := requestOf(t, out)
	assert.Contains(t, out, "it goes with the next sync")

	queuedEnv, err := a.Outbox()
	require.NoError(t, err)
	require.Len(t, queuedEnv, 1)

	w.tellAlpha(w.staleOnAlpha())

	// beta is back in reach; the line still does not go.
	require.NoError(t, os.WriteFile(script, reach, 0o700))

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	assert.Empty(t, w.inbox("beta", "analyst"))
	assert.True(t, meshing.Queued(a, queuedEnv[0].ID), "it waits in alpha's outbox")

	problem, err := a.PendingError(queuedEnv[0].ID)
	require.NoError(t, err)
	assert.Contains(t, problem, "gamma told rev 2 of organization acme and alpha holds rev 1")
	assert.Contains(t, w.showOn(w.fileA, id), "gamma told rev 2")
}
