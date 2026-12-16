package meshing_test

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/meshing"
	"github.com/iamnikolie/zmina/internal/cli/ops/crewline"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/message"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The one rule of a line between crews (org_lines.go): every decision to hand one over, take it or deliver it reads
// the organization and rev on the line's own record; what is unknown, does not read, is not registered or is older than
// a rev the node knows keeps the line where it is, with why. One test per decision point and case.

// orgDeclHere is the path of this node's declaration of acme, in the one-node world.
func orgDeclHere() string {
	return filepath.Join(os.Getenv("HOME"), ".zmina", "orgs", "acme", "org.json")
}

// orgLineEnvelope is a line from dev of crew from on alpha to analyst of office on alpha, as a node that skipped every
// check would write it, under the organization and rev given ("" and 0: none).
func orgLineEnvelope(t *testing.T, from, name string, rev int64) mesh.Envelope {
	t.Helper()

	me, err := mesh.Open(localnode.MeshDir())
	require.NoError(t, err)

	now := time.Now()
	rid, err := mesh.NewRequestID(me.Name, now)
	require.NoError(t, err)

	b, err := mesh.NewCrewBody(mesh.KindCrewLine, rid, "dev", "analyst", "", mesh.CrewLine{Text: "q", Org: name, Rev: rev})
	require.NoError(t, err)

	e, err := me.NewCrewEnvelope(from, mesh.Address{Node: "alpha", Crew: "office"}, b, now)
	require.NoError(t, err)

	return e
}

// takeHere is office taking e on alpha with no writer's hold in front: the receiving crew's decision alone.
func takeHere(t *testing.T, office string, e mesh.Envelope) error {
	t.Helper()

	me, err := mesh.Open(localnode.MeshDir())
	require.NoError(t, err)

	a := over(&cli.App{CrewFile: office, Out: io.Discard, Err: io.Discard})
	me.CrewLines, me.OrgLines = a.CrewLinesFrom(), true

	_, err = me.DeliverLocal(e, a.DeliverFrom(), time.Now())

	return err
}

// handHere queues e in alpha's outbox and pumps it as the ticker does: the writer's hold, then the receiving crew. It
// returns why the line still waits there ("" when it went).
func handHere(t *testing.T, web string, e mesh.Envelope) string {
	t.Helper()

	me, err := mesh.Open(localnode.MeshDir())
	require.NoError(t, err)
	require.NoError(t, me.Queue(e))

	a := over(&cli.App{CrewFile: web, Out: io.Discard, Err: io.Discard})
	require.NoError(t, a.PumpLocalReports())

	if !meshing.Queued(me, e.ID) {
		return ""
	}

	problem, err := me.PendingError(e.ID)
	require.NoError(t, err)
	require.NotEmpty(t, problem, "a line that waits says why")

	return problem
}

// takenRecord is office's one record of a line taken.
func takenRecord(t *testing.T, office string) message.CrewLineIn {
	t.Helper()

	c, err := crew.Load(office)
	require.NoError(t, err)

	all, err := crewline.CrewLineStore(c).AllIn()
	require.NoError(t, err)
	require.Len(t, all, 1)

	return all[0]
}

func saveTaken(t *testing.T, office string, rec message.CrewLineIn) {
	t.Helper()

	c, err := crew.Load(office)
	require.NoError(t, err)
	require.NoError(t, crewline.CrewLineStore(c).SaveIn(rec))
}

// Point 1, send (lineOrg), unknown: a declaration that does not read opens nothing, and nothing is queued. The stale case
// is TestOrgLineNotSentWhileItsNodeKnowsANewerRev.
func TestOrgRuleSendUnknownDeclaration(t *testing.T) {
	web, office := orgLinesWorld(t, false)
	require.NoError(t, os.WriteFile(orgDeclHere(), []byte("{"), 0o600))

	_, err := asRole(t, web, "dev", "send", "office/analyst", "q")
	require.Error(t, err)
	assert.Empty(t, crewInbox(t, office, "analyst"))

	me, err := mesh.Open(localnode.MeshDir())
	require.NoError(t, err)

	out, err := me.Outbox()
	require.NoError(t, err)
	assert.Empty(t, out)
}

// Point 2, the writer's hand on its own node (orgLineHold through DeliverLocal), unknown: a line with no organization on
// its record, one whose writing crew's file names none now, one whose writing crew's file does not load, and one this node's
// declaration does not read for: each waits in the outbox, with why, and office never has it.
func TestOrgRuleLocalHandUnknown(t *testing.T) {
	web, office := orgLinesWorld(t, false)

	problem := handHere(t, web, orgLineEnvelope(t, "web", "", 0))
	assert.Contains(t, problem, "it carries no organization and rev of its own")

	raw, err := os.ReadFile(web)
	require.NoError(t, err)

	require.NoError(t, os.WriteFile(web, raw[len("org: acme\n"):], 0o600))
	problem = handHere(t, web, orgLineEnvelope(t, "web", "acme", 1))
	assert.Contains(t, problem, "crew web's file says no org: now, and the line was written under organization acme")

	require.NoError(t, os.WriteFile(web, []byte("org: acme\nroles: [\n"), 0o600))
	problem = handHere(t, web, orgLineEnvelope(t, "web", "acme", 1))
	assert.Contains(t, problem, "where it stands in organization acme is not known")

	require.NoError(t, os.WriteFile(web, raw, 0o600))
	require.NoError(t, os.WriteFile(orgDeclHere(), []byte("{"), 0o600))
	problem = handHere(t, web, orgLineEnvelope(t, "web", "acme", 1))
	assert.Contains(t, problem, "this node's declaration of organization acme does not read")

	assert.Empty(t, crewInbox(t, office, "analyst"))
}

// Point 2, the writer's hand on its own node, stale: a line written under rev 2 while this node holds rev 1 waits.
func TestOrgRuleLocalHandStale(t *testing.T) {
	web, office := orgLinesWorld(t, false)

	problem := handHere(t, web, orgLineEnvelope(t, "web", "acme", 2))
	assert.Contains(t, problem, "the line was written under rev 2 of organization acme and alpha holds rev 1")
	assert.Empty(t, crewInbox(t, office, "analyst"))

	// Under rev 1 it goes.
	assert.Empty(t, handHere(t, web, orgLineEnvelope(t, "web", "acme", 1)))
	assert.Len(t, crewInbox(t, office, "analyst"), 1)
}

// Point 3, the receiving crew's take (takeCrewLine, orgLineRefusal), unknown: with no writer's hold in front, a line with
// no organization, a declaration that does not read, a writing crew of this node that is not registered here, and a
// receiving crew that is not registered here each leave the line with its writer, never refused.
func TestOrgRuleTakeUnknown(t *testing.T) {
	web, office := orgLinesWorld(t, false)

	waits := func(err error, why string) {
		t.Helper()

		require.Error(t, err)
		assert.NotErrorIs(t, err, mesh.ErrRefused)
		assert.ErrorContains(t, err, why)
		assert.Empty(t, crewInbox(t, office, "analyst"))
	}

	waits(takeHere(t, office, orgLineEnvelope(t, "web", "", 0)), "it carries no organization and rev of its own")

	decl, err := os.ReadFile(orgDeclHere())
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(orgDeclHere(), []byte("{"), 0o600))
	waits(takeHere(t, office, orgLineEnvelope(t, "web", "acme", 1)), "this node's declaration of organization acme does not read")
	require.NoError(t, os.WriteFile(orgDeclHere(), decl, 0o600))

	gone := filepath.Join(filepath.Dir(filepath.Dir(web)), "web-away")
	require.NoError(t, os.Rename(filepath.Dir(web), gone))
	waits(takeHere(t, office, orgLineEnvelope(t, "web", "acme", 1)), "crew web wrote it on this node and is not registered here")
	require.NoError(t, os.Rename(gone, filepath.Dir(web)))

	e := orgLineEnvelope(t, "web", "acme", 1)
	away := filepath.Join(filepath.Dir(filepath.Dir(office)), "office-away")
	require.NoError(t, os.Rename(filepath.Dir(office), away))

	me, err := mesh.Open(localnode.MeshDir())
	require.NoError(t, err)

	a := over(&cli.App{CrewFile: web, Out: io.Discard, Err: io.Discard})
	me.CrewLines, me.OrgLines = a.CrewLinesFrom(), true
	_, err = me.DeliverLocal(e, a.DeliverFrom(), time.Now())
	require.Error(t, err)
	assert.NotErrorIs(t, err, mesh.ErrRefused)
	assert.ErrorContains(t, err, "no crew office is registered on this node")
	require.NoError(t, os.Rename(away, filepath.Dir(office)))

	// With all of it there, it is taken.
	require.NoError(t, takeHere(t, office, orgLineEnvelope(t, "web", "acme", 1)))
	assert.Len(t, crewInbox(t, office, "analyst"), 1)
}

// Point 3, the receiving crew's take, stale: a line written under rev 2 while this node holds rev 1 is not read on rev 1.
func TestOrgRuleTakeStale(t *testing.T) {
	_, office := orgLinesWorld(t, false)

	err := takeHere(t, office, orgLineEnvelope(t, "web", "acme", 2))
	require.Error(t, err)
	assert.NotErrorIs(t, err, mesh.ErrRefused)
	assert.ErrorContains(t, err, "the line was written under rev 2 of organization acme and alpha holds rev 1")
	assert.Empty(t, crewInbox(t, office, "analyst"))
}

// Point 4, delivery (meshing.OrgLineAdmitted), unknown: a record from before lines carried their organization, and a declaration
// that does not read, hold the line in its role's queue, with why on its record and in message show, never dropped; once
// it reads again, the hold is cleared.
func TestOrgRuleDeliveryUnknown(t *testing.T) {
	web, office := orgLinesWorld(t, false)
	rec := queueOrgLine(t, web, office)
	assert.Equal(t, "acme", rec.Org)
	assert.Equal(t, int64(1), rec.Rev)

	old := rec
	old.Org, old.Rev = "", 0
	saveTaken(t, office, old)

	deliverTo(t, office, "analyst")
	require.Len(t, crewInbox(t, office, "analyst"), 1, "held, not dropped")

	held := takenRecord(t, office)
	assert.Empty(t, held.Refused)
	assert.Contains(t, held.Held, "it carries no organization and rev of its own")

	out, err := asRole(t, office, "", "message", "show", rec.RequestID)
	require.NoError(t, err)
	assert.Contains(t, out, "held in analyst's queue since ")

	held.Org, held.Rev = "acme", 1
	saveTaken(t, office, held)
	require.NoError(t, os.WriteFile(orgDeclHere(), []byte("{"), 0o600))

	deliverTo(t, office, "analyst")
	require.Len(t, crewInbox(t, office, "analyst"), 1, "held, not dropped")
	assert.Contains(t, takenRecord(t, office).Held, "this node's declaration of organization acme does not read")
}

// Point 4, delivery, stale: a record of rev 2 while this node holds rev 1 holds the line; under the rev held, the hold
// is cleared and nothing is refused.
func TestOrgRuleDeliveryStale(t *testing.T) {
	web, office := orgLinesWorld(t, false)
	rec := queueOrgLine(t, web, office)

	newer := rec
	newer.Rev = 2
	saveTaken(t, office, newer)

	deliverTo(t, office, "analyst")
	require.Len(t, crewInbox(t, office, "analyst"), 1, "held, not dropped")
	assert.Contains(t, takenRecord(t, office).Held, "the line was written under rev 2 of organization acme and alpha holds rev 1")

	back := takenRecord(t, office)
	back.Rev = 1
	saveTaken(t, office, back)

	deliverTo(t, office, "analyst")

	after := takenRecord(t, office)
	assert.Empty(t, after.Held)
	assert.Empty(t, after.Refused)
}

// betaAway makes beta out of reach of alpha and returns the func that brings it back.
func (w *linesWorld) betaAway() func() {
	w.t.Helper()

	a, err := mesh.Open(filepath.Join(w.homeA, ".zmina", "mesh"))
	require.NoError(w.t, err)

	book, err := a.Peers()
	require.NoError(w.t, err)

	i := slices.IndexFunc(book, func(p mesh.Peer) bool { return p.Name == "beta" })
	require.GreaterOrEqual(w.t, i, 0)
	require.NotEmpty(w.t, book[i].Addrs)

	script := book[i].Addrs[0].Cmd
	reach, err := os.ReadFile(script)
	require.NoError(w.t, err)
	require.NoError(w.t, os.WriteFile(script, []byte("#!/bin/sh\nexit 1\n"), 0o700))

	return func() { require.NoError(w.t, os.WriteFile(script, reach, 0o700)) }
}

// queuedOnAlpha is dev of web writing analyst of office while beta is out of reach: the envelope that waits on alpha.
func (w *linesWorld) queuedOnAlpha() (string, mesh.Envelope) {
	w.t.Helper()

	back := w.betaAway()
	defer back()

	out, err := w.on("alpha", "dev", "send", "office/analyst", "q")
	require.NoError(w.t, err)

	a, err := mesh.Open(filepath.Join(w.homeA, ".zmina", "mesh"))
	require.NoError(w.t, err)

	env, err := a.Outbox()
	require.NoError(w.t, err)
	require.Len(w.t, env, 1)

	return requestOf(w.t, out), env[0]
}

// syncAlpha is alpha's sync with beta; it returns why e still waits on alpha ("" when it went).
func (w *linesWorld) syncAlpha(e mesh.Envelope) string {
	w.t.Helper()

	_, err := w.on("alpha", "", "node", "sync")
	require.NoError(w.t, err)

	a, err := mesh.Open(filepath.Join(w.homeA, ".zmina", "mesh"))
	require.NoError(w.t, err)

	if !meshing.Queued(a, e.ID) {
		return ""
	}

	problem, err := a.PendingError(e.ID)
	require.NoError(w.t, err)

	return problem
}

// Point 5, the writer's hand to a peer (orgLineHold through handFor), unknown: the writer's file names no org. A line queued under rev 1; then
// alpha learns rev 2 (drops web) and web's own file drops org: acme. The hold reads the line's organization from the line,
// not from web's file now, and beta, which still holds rev 1, never gets it.
func TestOrgRuleHandWriterFileNamesNoOrg(t *testing.T) {
	w := newOrgNodesWorld(t, orgNodesCrew("acme"), orgNodesCrew("acme"))
	_, e := w.queuedOnAlpha()

	w.tellAlpha(w.staleOnAlpha())
	require.NoError(t, os.WriteFile(w.fileA, []byte(fmt.Sprintf(orgNodesCrew(""), "web")), 0o600))

	assert.NotEmpty(t, w.syncAlpha(e), "it waits in alpha's outbox")
	assert.Empty(t, w.inbox("beta", "analyst"), "beta (rev 1) must not get a line alpha knows is stale")
}

// Point 5, unknown: web's file names no organization now, with no newer rev anywhere: the line waits on what web's file
// says against the line's own organization; and alpha's declaration that does not read holds it too.
func TestOrgRuleHandUnknown(t *testing.T) {
	w := newOrgNodesWorld(t, orgNodesCrew("acme"), orgNodesCrew("acme"))
	id, e := w.queuedOnAlpha()

	raw, err := os.ReadFile(w.fileA)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(w.fileA, []byte(fmt.Sprintf(orgNodesCrew(""), "web")), 0o600))

	assert.Contains(t, w.syncAlpha(e), "crew web's file says no org: now, and the line was written under organization acme")
	assert.Empty(t, w.inbox("beta", "analyst"))

	require.NoError(t, os.WriteFile(w.fileA, raw, 0o600))

	path := filepath.Join(w.homeA, ".zmina", "orgs", "acme", "org.json")
	decl, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, []byte("{"), 0o600))

	assert.Contains(t, w.syncAlpha(e), "this node's declaration of organization acme does not read")
	assert.Empty(t, w.inbox("beta", "analyst"))
	assert.Contains(t, w.showOn(w.fileA, id), "does not read")

	require.NoError(t, os.WriteFile(path, decl, 0o600))
	assert.Empty(t, w.syncAlpha(e))
	assert.Len(t, w.inbox("beta", "analyst"), 1)
}

// Point 5, stale: a line queued under rev 1; the owner's rev 2 is made on alpha and not yet on beta, which tells rev 1.
// alpha knows rev 2 and beta would read the line on rev 1: it waits until beta holds rev 2, then goes.
func TestOrgRuleHandStaleDestination(t *testing.T) {
	w := newOrgNodesWorld(t, orgNodesCrew("acme"), orgNodesCrew("acme"))
	id, e := w.queuedOnAlpha()
	assert.Contains(t, w.showOn(w.fileA, id), "written under: organization acme rev 1")

	_, err := w.on("alpha", "", "org", "set", "acme", "--space-max", "1G")
	require.NoError(t, err)

	assert.Contains(t, w.syncAlpha(e), "rev 2 of organization acme is newer than rev 1 the line was written under, and beta told rev 1")
	assert.Empty(t, w.inbox("beta", "analyst"))

	w.carryOrg("acme")

	assert.Empty(t, w.syncAlpha(e))
	assert.Len(t, w.inbox("beta", "analyst"), 1)
}
