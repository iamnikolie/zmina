package cmd

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/message"
	"github.com/iamnikolie/zmina/internal/shift"
)

// orgLinesWorld is orgWorld with a role analyst in both crews and, unless bare, organization acme declared over web and
// office on alpha, each crew file saying org: acme.
func orgLinesWorld(t *testing.T, bare bool) (web, office string) {
	t.Helper()

	web, office = orgWorld(t)

	for _, f := range []string{web, office} {
		raw, err := os.ReadFile(f)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(f, append(raw, []byte("  analyst: {}\n")...), 0o600))
	}

	if bare {
		return web, office
	}

	sayOrg(t, web, "acme")
	sayOrg(t, office, "acme")

	_, _, err := zm(t, web, "org", "set", "acme", "--home", "alpha", "--member", "web=alpha", "--member", "office=alpha")
	require.NoError(t, err)

	return web, office
}

// asRole runs a command line on crewFile as role ("" for the owner's hand).
func asRole(t *testing.T, crewFile, role string, args ...string) (string, error) {
	t.Helper()

	t.Setenv("ZMINA_ROLE", role)
	defer t.Setenv("ZMINA_ROLE", "")

	out, errOut, err := zm(t, crewFile, args...)
	if err != nil {
		return out, &cmdErr{err: err, errOut: errOut}
	}

	return out, nil
}

type cmdErr struct {
	err    error
	errOut string
}

func (e *cmdErr) Error() string { return e.err.Error() + ": " + e.errOut }

func crewInbox(t *testing.T, crewFile, role string) []string {
	t.Helper()

	st, err := shift.Read(filepath.Dir(crewFile))
	require.NoError(t, err)

	if rs := st.Roles[role]; rs != nil {
		return rs.Inbox
	}

	return nil
}

func reconcileCrew(t *testing.T, crewFile string) {
	t.Helper()

	b := &app{App: &cli.App{CrewFile: crewFile, Out: io.Discard, Err: io.Discard}}
	for range 2 {
		require.NoError(t, b.WithState(b.reconcileMessages))
	}

	require.NoError(t, b.pumpLocalReports())
}

// TestOrgLineBetweenCrewsAndItsAnswer: dev of web writes analyst of office on the same node; the line waits for analyst
// as data from dev@alpha/web with an ack id, the answer comes back the same way, and web's message show follows the
// line to read.
func TestOrgLineBetweenCrewsAndItsAnswer(t *testing.T) {
	web, office := orgLinesWorld(t, false)

	out, err := asRole(t, web, "dev", "send", "office/analyst", "q")
	require.NoError(t, err)

	id := requestOf(t, out)
	assert.Contains(t, out, "queued "+id+": a line for office/analyst on alpha\nhanded over: queued for its role ", out)
	assert.Contains(t, out, "receipts: zmina lines receipts show "+id)

	in := crewInbox(t, office, "analyst")
	require.Len(t, in, 1)
	assert.True(t, strings.HasPrefix(in[0], "from dev@alpha/web: "+cli.RemoteWrap+"«q» — answer: zmina send web/dev \"<one line>\""), in[0])
	ack := ackIDRe.FindString(in[0])
	require.NotEmpty(t, ack, in[0])

	// The answer, the same way back.
	out, err = asRole(t, office, "analyst", "send", "web/dev", "a")
	require.NoError(t, err)
	assert.Contains(t, out, "a line for web/dev on alpha\nhanded over: queued for its role ")

	back := crewInbox(t, web, "dev")
	require.Len(t, back, 1)
	assert.True(t, strings.HasPrefix(back[0], "from analyst@alpha/office: "+cli.RemoteWrap+"«a»"), back[0])

	// analyst reads and acks the line: its receipts go back to web.
	out, err = asRole(t, office, "analyst", "ack", ack)
	require.NoError(t, err)
	assert.Contains(t, out, "acked "+ack)
	reconcileCrew(t, office)

	out, err = asRole(t, web, "", "message", "show", id)
	require.NoError(t, err)
	assert.Contains(t, out, "dev@alpha/web → analyst@alpha/office")
	assert.Contains(t, out, "read reported by destination: ")
}

// TestOrgLineRefusedBeforeItGoes: each address the writer's side can tell will be refused is refused with why, and
// nothing is queued.
func TestOrgLineRefusedBeforeItGoes(t *testing.T) {
	web, office := orgLinesWorld(t, false)

	for _, c := range []struct{ role, to, why string }{
		{"", "office/analyst", `a line to another crew's role goes from a role of this crew placed here, as itself ($ZMINA_ROLE), and "hand" is none`},
		{"dev", "office/dispatcher", "dispatcher is crew office's dispatcher: a line from another crew goes to it by zmina send office"},
		{"dev", "office/nobody", "no role nobody in crew office on alpha"},
		// web is this crew: web/analyst is its own analyst, sent to as by name (here it is down).
		{"dev", "web/analyst", "analyst: not up"},
		{"dev", "other/analyst", "organization acme rev 1 does not list crew other (crews: office, web)"},
		{"dev", "beta/office/analyst", "organization acme rev 1 binds crew office to alpha, not to node beta"},
		{"dev", "a/b/c/d", `"a/b/c/d": another crew's role is <crew>/<role>, or <node>/<crew>/<role>`},
	} {
		_, err := asRole(t, web, c.role, "send", c.to, "q")
		require.ErrorContains(t, err, c.why, c.to)
	}

	assert.Empty(t, crewInbox(t, office, "analyst"))

	// Bound to two nodes: the address names the node, never the first one.
	_, _, err := zm(t, web, "org", "set", "acme", "--member", "office=alpha,beta")
	require.NoError(t, err)

	_, err = asRole(t, web, "dev", "send", "office/analyst", "q")
	require.ErrorContains(t, err, "organization acme rev 2 binds crew office to alpha, beta: name the node, "+
		"alpha/office/analyst or beta/office/analyst")

	// Another node: queued for it over the mesh (this world has no peer beta, so it waits).
	out, err := asRole(t, web, "dev", "send", "beta/office/analyst", "q")
	require.NoError(t, err)
	assert.Contains(t, out, ": a line for office/analyst on beta\n")

	out, err = asRole(t, web, "dev", "send", "alpha/office/analyst", "q")
	require.NoError(t, err)
	assert.Contains(t, out, "handed over: queued for its role ")

	// The answer names the node too: web is bound to one node, so it does not.
	in := crewInbox(t, office, "analyst")
	require.Len(t, in, 1)
	assert.Contains(t, in[0], "answer: zmina send web/dev ")
}

// TestOrgLineNeedsBothSides: an org: without a declaration, or a declaration the other crew's file does not answer,
// opens nothing; nor does a crew outside any organization.
func TestOrgLineNeedsBothSides(t *testing.T) {
	web, office := orgLinesWorld(t, true)

	_, err := asRole(t, web, "dev", "send", "office/analyst", "q")
	require.ErrorContains(t, err, "another crew's role is reached only inside an organization both crews stand in")

	sayOrg(t, web, "acme")

	_, err = asRole(t, web, "dev", "send", "office/analyst", "q")
	require.ErrorContains(t, err, "another crew's role is reached only inside an organization both crews stand in")

	_, _, err = zm(t, web, "org", "set", "acme", "--home", "alpha", "--member", "web=alpha", "--member", "office=alpha")
	require.NoError(t, err)

	_, err = asRole(t, web, "dev", "send", "office/analyst", "q")
	require.ErrorContains(t, err, "office says no org:, so it is in no organization: nothing opens across crews")

	assert.Empty(t, crewInbox(t, office, "analyst"))
}

// TestOrgLineRevokedBeforeDelivery: a line queued while both crews stood in the organization is dropped at delivery
// once web is taken out of it; web gets a rejected receipt and dev is told.
func TestOrgLineRevokedBeforeDelivery(t *testing.T) {
	web, office := orgLinesWorld(t, false)

	out, err := asRole(t, web, "dev", "send", "office/analyst", "q")
	require.NoError(t, err)

	id := requestOf(t, out)
	require.Len(t, crewInbox(t, office, "analyst"), 1)

	_, _, err = zm(t, web, "org", "set", "acme", "--drop", "web")
	require.NoError(t, err)

	b := &app{App: &cli.App{CrewFile: office, Out: io.Discard, Err: io.Discard}}
	require.NoError(t, b.WithState(func(s *shift.Shift) error {
		s.DeliverTo("analyst")

		return nil
	}))

	assert.Empty(t, crewInbox(t, office, "analyst"))

	reconcileCrew(t, office)
	reconcileCrew(t, web)

	out, err = asRole(t, web, "", "message", "show", id)
	require.NoError(t, err)
	assert.Contains(t, out, id+" · line · refused: refused at delivery: ")
	assert.Contains(t, out, "rejected by destination: ")

	in := crewInbox(t, web, "dev")
	require.NotEmpty(t, in)
	assert.Contains(t, in[len(in)-1], "your line "+id+" to office/analyst on alpha was refused there: refused at delivery: ")

	// The record keeps it refused: a later pass does not let it go, and its rejected receipt went once.
	c, err := crew.Load(office)
	require.NoError(t, err)

	all, err := cli.CrewLineStore(c).AllIn()
	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.NotEmpty(t, all[0].Refused)
	assert.False(t, all[0].Done.IsZero())
}

// forgeOrg queues a typed body on alpha from crew from's role to office's role, with its record in from's store, and
// pumps it.
func forgeOrg(t *testing.T, fromFile, from, kind, fromRole, toRole string, payload any) string {
	t.Helper()

	me, err := cli.OpenNode()
	require.NoError(t, err)

	now := time.Now()
	rid, err := mesh.NewRequestID(me.Name, now)
	require.NoError(t, err)

	b, err := mesh.NewCrewBody(kind, rid, fromRole, toRole, "", payload)
	require.NoError(t, err)

	to := mesh.Address{Node: "alpha", Crew: "office"}
	e, err := me.NewCrewEnvelope(from, to, b, now)
	require.NoError(t, err)

	c, err := crew.Load(fromFile)
	require.NoError(t, err)
	require.NoError(t, cli.CrewLineStore(c).SaveOut(message.CrewLineOut{RequestID: rid, Envelope: e.ID,
		From: mesh.Address{Node: "alpha", Crew: from}.String(), FromRole: fromRole, To: to.String(), ToRole: toRole,
		Head: "forged", Sent: now}))
	require.NoError(t, me.Queue(e))

	a := &app{App: &cli.App{CrewFile: fromFile, Out: io.Discard, Err: io.Discard}}
	require.NoError(t, a.pumpLocalReports())

	return rid
}

// TestOrgLineReceiverChecks: the receiving crew checks for itself what a writer's zmina could skip: a role its crew
// does not have, a task request between crews.
func TestOrgLineReceiverChecks(t *testing.T) {
	web, office := orgLinesWorld(t, false)

	id := forgeOrg(t, web, "web", mesh.KindCrewLine, "nobody", "analyst", mesh.CrewLine{Text: "forged", Org: "acme", Rev: 1})
	assert.Empty(t, crewInbox(t, office, "analyst"))

	out, err := asRole(t, web, "", "message", "show", id)
	require.NoError(t, err)
	assert.Contains(t, out, "no role nobody in crew web on alpha, so none wrote it")

	id = forgeOrg(t, web, "web", mesh.KindCrewLine, "dev", "dispatcher", mesh.CrewLine{Text: "forged", Org: "acme", Rev: 1})

	out, err = asRole(t, web, "", "message", "show", id)
	require.NoError(t, err)
	assert.Contains(t, out, "dispatcher is crew office's dispatcher")

	// A task is office's own ledger's: a typed task request from web's role is refused at office.
	me, err := cli.OpenNode()
	require.NoError(t, err)

	rid, err := mesh.NewRequestID(me.Name, time.Now())
	require.NoError(t, err)

	b, err := mesh.NewCrewBody(mesh.KindTaskRequest, rid, "dev", "analyst", "", mesh.TaskRequest{Title: "x", Asked: "do x"})
	require.NoError(t, err)

	e, err := me.NewCrewEnvelope("web", mesh.Address{Node: "alpha", Crew: "office"}, b, time.Now())
	require.NoError(t, err)

	a := &app{App: &cli.App{CrewFile: web, Out: io.Discard, Err: io.Discard}}
	me.CrewLines = a.crewLinesFrom()

	_, err = me.DeliverLocal(e, a.deliverFrom(), time.Now())
	require.ErrorIs(t, err, mesh.ErrRefused)
	assert.ErrorContains(t, err, "a task is its own crew's ledger's; the role is reached by a line: zmina send office/analyst")
	assert.Empty(t, crewInbox(t, office, "analyst"))
}

// queueOrgLine has dev of web write analyst of office, who is down, and returns the record office keeps of it.
func queueOrgLine(t *testing.T, web, office string) message.CrewLineIn {
	t.Helper()

	_, err := asRole(t, web, "dev", "send", "office/analyst", "q")
	require.NoError(t, err)
	require.Len(t, crewInbox(t, office, "analyst"), 1)

	c, err := crew.Load(office)
	require.NoError(t, err)

	all, err := cli.CrewLineStore(c).AllIn()
	require.NoError(t, err)
	require.Len(t, all, 1)

	return all[0]
}

func deliverTo(t *testing.T, crewFile, role string) {
	t.Helper()

	b := &app{App: &cli.App{CrewFile: crewFile, Out: io.Discard, Err: io.Discard}}
	require.NoError(t, b.WithState(func(s *shift.Shift) error {
		s.DeliverTo(role)

		return nil
	}))
}

// TestOrgLineRecordOutlivesItsKeepWhileTheLineWaits: a line still queued past CrewLineKeep keeps its record and marker,
// so its admission is read at delivery all the same: it goes while the organization stands, and not once it is revoked.
func TestOrgLineRecordOutlivesItsKeepWhileTheLineWaits(t *testing.T) {
	web, office := orgLinesWorld(t, false)
	rec := queueOrgLine(t, web, office)

	b := &app{App: &cli.App{CrewFile: office, Out: io.Discard, Err: io.Discard}}
	require.NoError(t, b.WithState(func(s *shift.Shift) error {
		later := s.Now().Add(message.CrewLineKeep + time.Hour)
		s.Now = func() time.Time { return later }

		return b.reconcileMessages(s)
	}))

	st, err := shift.Read(filepath.Dir(office))
	require.NoError(t, err)
	assert.Contains(t, st.MessageIDs, shift.CrewPrefix+rec.Envelope, "the marker stays while its line waits")

	c, err := crew.Load(office)
	require.NoError(t, err)
	_, err = cli.CrewLineStore(c).LoadIn(rec.Envelope)
	require.NoError(t, err, "the record stays while its line waits")

	deliverTo(t, office, "analyst")
	require.Len(t, crewInbox(t, office, "analyst"), 1, "admitted still: it waits for analyst to come up")

	_, _, err = zm(t, web, "org", "set", "acme", "--drop", "web")
	require.NoError(t, err)

	deliverTo(t, office, "analyst")
	assert.Empty(t, crewInbox(t, office, "analyst"))
}

// TestOrgLineWithNoRecordDoesNotGo: where a queued crew line came from is its record; one whose record is gone does not
// go, whatever its organization says now.
func TestOrgLineWithNoRecordDoesNotGo(t *testing.T) {
	web, office := orgLinesWorld(t, false)
	rec := queueOrgLine(t, web, office)

	c, err := crew.Load(office)
	require.NoError(t, err)
	require.NoError(t, cli.CrewLineStore(c).RemoveIn(rec.Envelope))

	deliverTo(t, office, "analyst")
	assert.Empty(t, crewInbox(t, office, "analyst"))
}

// TestOrgLineRefusalSurvivesACrash: the refusal at delivery was recorded on the line's record, but the process died
// before the state that drops the line was saved; the next reconcile drops it with its marker, in one save, and it is
// never delivered.
func TestOrgLineRefusalSurvivesACrash(t *testing.T) {
	web, office := orgLinesWorld(t, false)
	rec := queueOrgLine(t, web, office)

	_, _, err := zm(t, web, "org", "set", "acme", "--drop", "web")
	require.NoError(t, err)

	// The refusal is recorded; the state it was read with is never saved.
	b := &app{App: &cli.App{CrewFile: office, Out: io.Discard, Err: io.Discard}}
	s, err := b.NewShift()
	require.NoError(t, err)
	s.State, err = shift.Read(filepath.Dir(office))
	require.NoError(t, err)
	why, hold := orgLineAdmitted(s, shift.CrewPrefix+rec.Envelope)
	require.False(t, hold)
	require.Contains(t, why, "refused at delivery: ")
	require.Len(t, crewInbox(t, office, "analyst"), 1)

	reconcileCrew(t, office)
	assert.Empty(t, crewInbox(t, office, "analyst"))

	st, err := shift.Read(filepath.Dir(office))
	require.NoError(t, err)
	assert.NotContains(t, st.MessageIDs, shift.CrewPrefix+rec.Envelope)

	deliverTo(t, office, "analyst")
	assert.Empty(t, crewInbox(t, office, "analyst"))

	// The writer hears it once.
	reconcileCrew(t, web)

	out, err := asRole(t, web, "", "message", "show", rec.RequestID)
	require.NoError(t, err)
	assert.Contains(t, out, "refused: refused at delivery: ")
}

// agedOrgLine is queueOrgLine with its record taken past CrewLineKeep: a line that waited longer than records are kept.
func agedOrgLine(t *testing.T, web, office string) message.CrewLineIn {
	t.Helper()

	rec := queueOrgLine(t, web, office)

	c, err := crew.Load(office)
	require.NoError(t, err)

	rec.At = time.Now().Add(-message.CrewLineKeep - time.Hour)
	require.NoError(t, cli.CrewLineStore(c).SaveIn(rec))

	return rec
}

// requireOrgLineToldAndGone: the writer of a refused line hears it, and the receiver kept neither its marker nor, once
// the receipt is queued, its record past CrewLineKeep.
func requireOrgLineToldAndGone(t *testing.T, web, office string, rec message.CrewLineIn) {
	t.Helper()

	st, err := shift.Read(filepath.Dir(office))
	require.NoError(t, err)
	assert.NotContains(t, st.MessageIDs, shift.CrewPrefix+rec.Envelope)

	c, err := crew.Load(office)
	require.NoError(t, err)
	_, err = cli.CrewLineStore(c).LoadIn(rec.Envelope)
	require.ErrorIs(t, err, os.ErrNotExist, "past its keep the record goes once its receipt is queued")

	deliverTo(t, office, "analyst")
	assert.Empty(t, crewInbox(t, office, "analyst"))

	reconcileCrew(t, web)

	out, err := asRole(t, web, "", "message", "show", rec.RequestID)
	require.NoError(t, err)
	assert.Contains(t, out, "rejected by destination:", "its writer hears of the refusal even past retention")
	assert.Contains(t, out, "refused: refused at delivery: ")
}

// TestOrgLineRefusedPastItsKeepTellsItsWriter: a line that waited past CrewLineKeep and is refused at delivery still
// sends its writer the rejected receipt; its record goes only after that.
func TestOrgLineRefusedPastItsKeepTellsItsWriter(t *testing.T) {
	web, office := orgLinesWorld(t, false)
	rec := agedOrgLine(t, web, office)

	_, _, err := zm(t, web, "org", "set", "acme", "--drop", "web")
	require.NoError(t, err)

	deliverTo(t, office, "analyst")
	require.Empty(t, crewInbox(t, office, "analyst"))

	reconcileCrew(t, office)
	requireOrgLineToldAndGone(t, web, office, rec)
}

// TestOrgLineRefusalPastItsKeepSurvivesACrash: TestOrgLineRefusalSurvivesACrash for a line past CrewLineKeep. The
// refusal is on its record, the state that drops the line was never saved; the next reconcile drops the line with its
// marker, tells its writer, and only then lets the record go.
func TestOrgLineRefusalPastItsKeepSurvivesACrash(t *testing.T) {
	web, office := orgLinesWorld(t, false)
	rec := agedOrgLine(t, web, office)

	_, _, err := zm(t, web, "org", "set", "acme", "--drop", "web")
	require.NoError(t, err)

	b := &app{App: &cli.App{CrewFile: office, Out: io.Discard, Err: io.Discard}}
	s, err := b.NewShift()
	require.NoError(t, err)
	s.State, err = shift.Read(filepath.Dir(office))
	require.NoError(t, err)
	why, hold := orgLineAdmitted(s, shift.CrewPrefix+rec.Envelope)
	require.False(t, hold)
	require.Contains(t, why, "refused at delivery: ")
	require.Len(t, crewInbox(t, office, "analyst"), 1)

	reconcileCrew(t, office)
	assert.Empty(t, crewInbox(t, office, "analyst"))
	requireOrgLineToldAndGone(t, web, office, rec)
}
