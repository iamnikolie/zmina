package meshing_test

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/crewline"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/message"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// linesWorld is two nodes of one crew, acme: alpha runs in this process, beta in a child zmina over its stdio (the
// helper of TestTellReceiptsAcrossNodes), each under a home of its own. alpha's owner key certified both, and alpha
// reaches beta by a command; beta knows alpha only from the sessions alpha opens.
type linesWorld struct {
	t            *testing.T
	homeA, homeB string
	fileA, fileB string
}

// linesCrew is acme's file: nodes and roles as the test gives them.
func linesCrew(name, nodes, roles string) string {
	home := "home: alpha\n"
	if nodes != "" && !strings.Contains(nodes, "alpha:") {
		home = "home: beta\n"
	}

	return fmt.Sprintf("name: %s\nnamespace: ~/ns\ndir: ~\n%s%sroles:\n  dispatcher:\n%s", name, home, nodes, roles)
}

const (
	linesNodes = "nodes:\n  alpha: {}\n  beta: {}\n"
	linesRoles = "  dev: {place: alpha}\n  analyst: {place: beta}\n"
)

func newLinesWorld(t *testing.T, crewA, crewB string) *linesWorld {
	t.Helper()

	return newLinesWorldOf(t, "acme", crewA, "acme", crewB)
}

// newLinesWorldOf is newLinesWorld with crew keyA on alpha and keyB on beta: the same crew on both, or two crews.
func newLinesWorldOf(t *testing.T, keyA, crewA, keyB, crewB string) *linesWorld {
	t.Helper()

	root := t.TempDir()
	w := &linesWorld{t: t, homeA: filepath.Join(root, "a"), homeB: filepath.Join(root, "b")}
	name := fmt.Sprintf("cl%d", time.Now().UnixNano()%1_000_000_000)

	t.Setenv("ZMINA_CREW", "")
	t.Setenv("ZMINA_ROLE", "")
	t.Setenv("CODEX_THREAD_ID", "")

	w.fileA = filepath.Join(w.homeA, ".zmina", keyA, "crew.yaml")
	w.fileB = filepath.Join(w.homeB, ".zmina", keyB, "crew.yaml")

	for _, h := range []struct{ file, body string }{{w.fileA, crewA}, {w.fileB, crewB}} {
		require.NoError(t, os.MkdirAll(filepath.Dir(h.file), 0o700))
		require.NoError(t, os.WriteFile(h.file, []byte(fmt.Sprintf(h.body, name)), 0o600))
	}

	t.Cleanup(func() { tmux.KillServer("zmina-" + name) })

	t.Setenv("HOME", w.homeA)

	_, _, err := zm(t, w.fileA, "node", "init", "--name", "alpha", "--owner")
	require.NoError(t, err)

	r, err := mesh.Init(filepath.Join(w.homeB, ".zmina", "mesh"), "beta")
	require.NoError(t, err)
	g, err := mesh.SignRequest(filepath.Join(w.homeA, ".zmina", "mesh"), r, time.Now())
	require.NoError(t, err)
	require.NoError(t, mesh.Accept(filepath.Join(w.homeB, ".zmina", "mesh"), g))

	script := filepath.Join(t.TempDir(), "beta-zmina")
	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\nHOME='"+w.homeB+"' ZMINA_ROLE= ZMINA_TELL_RECEIPTS_PROCESS=1 exec '"+
		os.Args[0]+"' -test.run='^TestTellReceiptsHelperProcess$' -- \"$@\"\n"), 0o700))
	_, _, err = zm(t, w.fileA, "node", "peer", "add", "beta", "--cmd", script)
	require.NoError(t, err)

	return w
}

// on runs a command line on node ("alpha" or "beta") as role ("" for the owner's hand).
func (w *linesWorld) on(node, role string, args ...string) (string, error) {
	w.t.Helper()

	home, file := w.homeA, w.fileA
	if node == "beta" {
		home, file = w.homeB, w.fileB
	}

	w.t.Setenv("HOME", home)
	w.t.Setenv("ZMINA_ROLE", role)

	out, errOut, err := zm(w.t, file, args...)
	if err != nil {
		err = fmt.Errorf("%w: %s", err, errOut)
	}

	w.t.Setenv("HOME", w.homeA)
	w.t.Setenv("ZMINA_ROLE", "")

	return out, err
}

// state is a node's state of acme.
func (w *linesWorld) state(node string) *shift.State {
	w.t.Helper()

	file := w.fileA
	if node == "beta" {
		file = w.fileB
	}

	st, err := shift.Read(filepath.Dir(file))
	require.NoError(w.t, err)

	return st
}

// inbox is what waits for role in a node's state.
func (w *linesWorld) inbox(node, role string) []string {
	w.t.Helper()

	if rs := w.state(node).Roles[role]; rs != nil {
		return rs.Inbox
	}

	return nil
}

// as runs fn with this process being node: its home, its crew file.
func (w *linesWorld) as(node string, fn func(file string)) {
	w.t.Helper()

	if node == "beta" {
		w.t.Setenv("HOME", w.homeB)
		defer w.t.Setenv("HOME", w.homeA)

		fn(w.fileB)

		return
	}

	fn(w.fileA)
}

// reconcile is the ticker's part on node: the receipts of committed stages go to the outbox.
func (w *linesWorld) reconcile(node string) {
	w.t.Helper()

	w.as(node, func(file string) {
		b := over(&cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard})
		for range 2 {
			require.NoError(w.t, b.WithState(b.ReconcileMessages))
		}
	})
}

var queuedRe = regexp.MustCompile(`(?m)^queued (\S+): a line for (\S+) on (\S+)$`)

func requestOf(t *testing.T, out string) string {
	t.Helper()

	m := queuedRe.FindStringSubmatch(out)
	require.NotNil(t, m, out)

	return m[1]
}

var ackIDRe = regexp.MustCompile(`S-\d+`)

// TestCrewLineAcrossNodesAndItsAnswer: dev on alpha writes analyst on beta; analyst holds the line with an ack id, the
// answer comes back the same way, and alpha's message ls / show follow the line through queued, submitted and read.
func TestCrewLineAcrossNodesAndItsAnswer(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)

	out, err := w.on("alpha", "dev", "send", "analyst", "q")
	require.NoError(t, err)

	id := requestOf(t, out)
	assert.Contains(t, out, "queued "+id+": a line for analyst on beta\nhanded over to beta: queued for its role ", out)
	assert.Contains(t, out, "receipts: zmina lines receipts show "+id)

	// On beta: the line waits for analyst, from dev@alpha, with its ack id.
	in := w.inbox("beta", "analyst")
	require.Len(t, in, 1)
	assert.True(t, strings.HasPrefix(in[0], "from dev@alpha: q"), in[0])
	ack := ackIDRe.FindString(in[0])
	require.NotEmpty(t, ack, in[0])

	// The answer: analyst on beta writes dev, who is placed on alpha; beta knows no way to alpha, so alpha's next
	// sync takes it.
	out, err = w.on("beta", "analyst", "send", "dev", "a")
	require.NoError(t, err)
	answer := requestOf(t, out)
	assert.Contains(t, out, "a line for dev on alpha")

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	in = w.inbox("alpha", "dev")
	require.Len(t, in, 1)
	assert.True(t, strings.HasPrefix(in[0], "from analyst@beta: a"), in[0])

	// On beta: the line is in analyst's conversation, then analyst acks it; each stage goes back once.
	w.as("beta", func(file string) {
		b := over(&cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard})
		require.NoError(t, b.WithState(func(s *shift.Shift) error {
			for marker := range s.State.MessageStages {
				if strings.HasPrefix(marker, shift.CrewPrefix) && s.State.MessageIDs[marker] == ack {
					s.MessageStage(marker, "submitted")
				}
			}

			return nil
		}))
	})
	w.reconcile("beta")

	out, err = w.on("beta", "analyst", "ack", ack)
	require.NoError(t, err)
	assert.Contains(t, out, "acked "+ack)
	w.reconcile("beta")

	// beta's answer to alpha took its receipts on alpha meanwhile; alpha's sync takes beta's three.
	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	out, err = w.on("alpha", "", "message", "ls")
	require.NoError(t, err)
	assert.Regexp(t, `(?m)^`+regexp.QuoteMeta(id)+` · line · read by its role \d\d:\d\d:\d\d · dev@alpha/acme → analyst@beta/acme · sent .* · q$`, out)

	out, err = w.on("alpha", "", "message", "show", id)
	require.NoError(t, err)

	for _, stage := range mesh.DeliveryStages {
		assert.Contains(t, out, stage+" reported by destination: ")
	}

	assert.NotContains(t, out, "pending:")

	// The answer's record is on beta, queued for dev on alpha.
	out, err = w.on("beta", "", "message", "show", answer)
	require.NoError(t, err)
	assert.Contains(t, out, "analyst@beta/acme → dev@alpha/acme")

	// beta's marker is gone once read went back; the record stays so a late copy is not queued again.
	for marker := range w.state("beta").MessageStages {
		assert.False(t, strings.HasPrefix(marker, shift.CrewPrefix), marker)
	}

	w.as("beta", func(file string) {
		c, err := crew.Load(file)
		require.NoError(t, err)

		all, err := crewline.CrewLineStore(c).AllIn()
		require.NoError(t, err)
		require.Len(t, all, 1)
		assert.False(t, all[0].Done.IsZero())
	})
}

// TestCrewLineFromTheOwnersHandIsRefused: a line across nodes goes from a role, as itself; the owner's shell is none.
func TestCrewLineFromTheOwnersHandIsRefused(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)

	_, err := w.on("alpha", "", "send", "analyst", "q")
	require.ErrorContains(t, err, `analyst is placed on beta: a line to it goes from a role of this crew placed here`)

	// A role placed on beta cannot write from alpha either.
	_, err = w.on("alpha", "analyst", "send", "dev", "q")
	require.Error(t, err)

	me, err := mesh.Open(filepath.Join(w.homeA, ".zmina", "mesh"))
	require.NoError(t, err)
	outbox, err := me.Outbox()
	require.NoError(t, err)
	assert.Empty(t, outbox)
}

// refusedWith sends a line from dev on alpha to role and checks beta refused it for good: nothing waits there, the
// rejected receipt came back, and alpha's message show says why.
func (w *linesWorld) refusedWith(role, reason string) {
	w.t.Helper()

	out, err := w.on("alpha", "dev", "send", role, "q")
	require.NoError(w.t, err)

	id := requestOf(w.t, out)
	assert.Contains(w.t, out, "handed over to beta: refused: ")

	assert.Empty(w.t, w.inbox("beta", role))

	out, err = w.on("alpha", "", "message", "show", id)
	require.NoError(w.t, err)
	assert.Contains(w.t, out, id+" · line · refused: ")
	assert.Contains(w.t, out, "rejected by destination: ")
	assert.Contains(w.t, out, reason)

	// dev is told, in its own queue.
	in := w.inbox("alpha", "dev")
	require.NotEmpty(w.t, in)
	assert.Contains(w.t, in[len(in)-1], "your line "+id+" to "+role+" on beta was refused there: ")
}

func TestCrewLineRefusedWhenBetaDoesNotListAlpha(t *testing.T) {
	w := newLinesWorld(t, linesCrew("%s", linesNodes, linesRoles),
		linesCrew("%s", "nodes:\n  beta: {}\n  gamma: {}\n", "  dev: {place: gamma}\n  analyst: {place: beta}\n"))

	w.refusedWith("analyst", "alpha is not one of crew acme's nodes: (beta, gamma) on beta")
}

func TestCrewLineRefusedWhenBetasCrewDeclaresNoNodes(t *testing.T) {
	w := newLinesWorld(t, linesCrew("%s", linesNodes, linesRoles), linesCrew("%s", "", "  dev:\n  analyst:\n"))

	w.refusedWith("analyst", "crew acme on beta declares no nodes:, so it does not list alpha")
}

func TestCrewLineRefusedWhenTheRoleIsNotPlacedOnBeta(t *testing.T) {
	w := newLinesWorld(t, linesCrew("%s", linesNodes, linesRoles),
		linesCrew("%s", linesNodes, "  dev: {place: alpha}\n  analyst: {place: alpha}\n"))

	w.refusedWith("analyst", "analyst is placed on alpha, not on beta: a line for it is not carried on")
}

func TestCrewLineRefusedForAnUnknownRole(t *testing.T) {
	w := newLinesWorld(t, linesCrew("%s", linesNodes, linesRoles+"  scout: {place: beta}\n"),
		linesCrew("%s", linesNodes, linesRoles))

	w.refusedWith("scout", "no role scout in crew acme on beta")
}

// forge queues a typed line from alpha as a crew and role alpha's file does not give it, with its record in crew
// key's store on alpha, and hands it to beta.
func (w *linesWorld) forge(key, fromRole, toRole string) string {
	w.t.Helper()

	me, err := mesh.Open(filepath.Join(w.homeA, ".zmina", "mesh"))
	require.NoError(w.t, err)

	now := time.Now()
	rid, err := mesh.NewRequestID(me.Name, now)
	require.NoError(w.t, err)

	b, err := mesh.NewCrewBody(mesh.KindCrewLine, rid, fromRole, toRole, "", mesh.CrewLine{Text: "forged"})
	require.NoError(w.t, err)

	to := mesh.Address{Node: "beta", Crew: "acme"}
	e, err := me.NewCrewEnvelope(key, to, b, now)
	require.NoError(w.t, err)

	file := filepath.Join(w.homeA, ".zmina", key, "crew.yaml")
	c, err := crew.Load(file)
	require.NoError(w.t, err)
	require.NoError(w.t, crewline.CrewLineStore(c).SaveOut(message.CrewLineOut{RequestID: rid, Envelope: e.ID,
		From: mesh.Address{Node: "alpha", Crew: key}.String(), FromRole: fromRole, To: to.String(), ToRole: toRole, Head: "forged", Sent: now}))
	require.NoError(w.t, me.Queue(e))

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(w.t, err)

	return rid
}

// TestCrewLineInTheNameOfARolePlacedElsewhereIsRefused: alpha writes as analyst, which acme places on beta.
func TestCrewLineInTheNameOfARolePlacedElsewhereIsRefused(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles+"  ops: {place: beta}\n")
	w := newLinesWorld(t, body, body)

	id := w.forge("acme", "analyst", "ops")
	assert.Empty(t, w.inbox("beta", "ops"))

	out, err := w.on("alpha", "", "message", "show", id)
	require.NoError(t, err)
	assert.Contains(t, out, "analyst is placed on beta, not on alpha: a line in its name from alpha is refused")

	id = w.forge("acme", "nobody", "analyst")
	assert.Empty(t, w.inbox("beta", "analyst"))

	out, err = w.on("alpha", "", "message", "show", id)
	require.NoError(t, err)
	assert.Contains(t, out, "no role nobody in crew acme on beta, so none wrote it")
}

// TestCrewLineFromAnotherCrewIsRefused: a typed line from alpha's crew other to beta's acme, in no organization; roles
// write only within their crew, and tell stays the way between crews. Written as no zmina writes one, with no
// organization on it, it is held at its writer and never reaches beta (the receiving crew's refusal of a crew in no
// organization: TestOrgLineNeedsBothSides and the nodes world).
func TestCrewLineFromAnotherCrewIsRefused(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)

	other := filepath.Join(w.homeA, ".zmina", "other", "crew.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(other), 0o700))
	require.NoError(t, os.WriteFile(other, []byte(linesCrew(fmt.Sprintf("ot%d", time.Now().UnixNano()%1_000_000), linesNodes,
		linesRoles)), 0o600))

	id := w.forge("other", "dev", "analyst")
	assert.Empty(t, w.inbox("beta", "analyst"))

	t.Setenv("HOME", w.homeA)

	out, _, err := zm(t, other, "message", "show", id)
	require.NoError(t, err)
	assert.Contains(t, out, "it carries no organization and rev of its own")
	assert.Contains(t, out, "it is held; write it again")
}

// TestCrewLineFromAnUnregisteredCrewFileIsRefused: the answer and the receipts come back to the crew the address names,
// so a crew file not registered on alpha under that name sends nothing.
func TestCrewLineFromAnUnregisteredCrewFileIsRefused(t *testing.T) {
	body := linesCrew("%s", linesNodes, linesRoles)
	w := newLinesWorld(t, body, body)

	standalone := filepath.Join(t.TempDir(), "acme.yaml")
	require.NoError(t, os.Rename(w.fileA, standalone))
	w.fileA = standalone

	_, err := w.on("alpha", "dev", "send", "analyst", "q")
	require.ErrorContains(t, err, "a line to it goes from a crew registered on this node, and "+standalone+" is not one")
	assert.Empty(t, w.inbox("beta", "analyst"))

	me, err := mesh.Open(filepath.Join(w.homeA, ".zmina", "mesh"))
	require.NoError(t, err)
	outbox, err := me.Outbox()
	require.NoError(t, err)
	assert.Empty(t, outbox)
}

// TestCrewLineToARoleWithTypedLinesIsRefused: a line across nodes is tracked by its reader's ack, and a role whose
// lines are typed into its prompt gives none.
func TestCrewLineToARoleWithTypedLinesIsRefused(t *testing.T) {
	w := newLinesWorld(t, linesCrew("%s", linesNodes, linesRoles),
		linesCrew("%s", linesNodes, "  dev: {place: alpha}\n  analyst: {place: beta, delivery: tmux}\n"))

	w.refusedWith("analyst", "analyst on beta takes no acked lines (they are typed into its prompt)")
}

// TestCrewLineRefusalIsToldOnceTheWritersQueueHasRoom: a refusal that came while its writer's queue was full is told
// by a later reconcile, once.
func TestCrewLineRefusalIsToldOnceTheWritersQueueHasRoom(t *testing.T) {
	w := newLinesWorld(t, linesCrew("%s", linesNodes, linesRoles),
		linesCrew("%s", linesNodes, "  dev: {place: alpha}\n  analyst: {place: alpha}\n"))

	a := over(&cli.App{CrewFile: w.fileA, Out: io.Discard, Err: io.Discard})
	require.NoError(t, a.WithState(func(s *shift.Shift) error {
		for i := range 20 {
			require.NoError(t, s.QueueFrom("dev", fmt.Sprintf("existing %d", i), shift.Facts{}))
		}

		return nil
	}))

	out, err := w.on("alpha", "dev", "send", "analyst", "q")
	require.NoError(t, err)

	id := requestOf(t, out)
	assert.Contains(t, out, "handed over to beta: refused: ")
	require.Len(t, w.inbox("alpha", "dev"), 20, "no room yet")

	require.NoError(t, a.WithState(func(s *shift.Shift) error {
		s.State.Role("dev").Inbox = nil

		return nil
	}))

	w.reconcile("alpha")
	w.reconcile("alpha")
	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	in := w.inbox("alpha", "dev")
	require.Len(t, in, 1, "told once")
	assert.Contains(t, in[0], "your line "+id+" to analyst on beta was refused there: analyst is placed on alpha, not on beta")
}

// A line from a role's own copy on another node wakes the copy it is for when that one is down: a new copy asking for a handover
// gets its answer without a hand starting the old one. A line from another role wakes nobody, as before.
func TestCrewLineFromTheRolesOwnCopyWakesIt(t *testing.T) {
	body := linesCrew("%s", linesNodes, "  dev: {place: alpha}\n  analyst: {place: [alpha, beta]}\n")
	// A copy wake starts a seat. Keep the machine's installed runtime and
	// its asynchronous home-directory writes out of this fixture.
	fake := filepath.Join(t.TempDir(), "claude")
	require.NoError(t, os.WriteFile(fake, []byte(fakeClaude), 0700))
	body += "claude: " + fake + "\n"
	w := newLinesWorld(t, body, body)

	_, err := w.on("alpha", "dev", "send", "analyst@beta", "q")
	require.NoError(t, err)

	out, err := w.on("beta", "", "log")
	require.NoError(t, err)
	assert.NotContains(t, out, "copy-wake", "a line from dev wakes nobody")

	_, err = w.on("alpha", "analyst", "send", "analyst@beta", "handover please")
	require.NoError(t, err)

	in := w.inbox("beta", "analyst")
	require.Len(t, in, 2)
	assert.True(t, strings.HasPrefix(in[1], "from analyst@alpha: handover please"), in[1])

	out, err = w.on("beta", "", "log")
	require.NoError(t, err)
	assert.Regexp(t, `analyst\s+copy-(woke|wake-failed)`, out, "the copy on beta was started for it (or told why not)")
}
