package space

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/org"
)

// acme2 is acme with crew web on two nodes, alpha (the home) and beta: each node keeps a ledger of its own, and their T-n
// counters are their own.
var acme2 = org.Declaration{V: 1, Name: "acme", Rev: 1, Home: "alpha",
	Crews: map[string]org.Crew{"web": {Nodes: []string{"alpha", "beta"}}, "office": {Nodes: []string{"beta"}}}}

// exportOn plans the export of x on o from cards and journals it; it fails the test when there is nothing to export.
func exportOn(t *testing.T, o Org, x Exporter, cards []Card, keep map[string]bool) (Plan, Published) {
	t.Helper()

	plan, err := o.PlanExport(x, cards, keep)
	require.NoError(t, err)
	require.NotNil(t, plan.Op, "an export to make")

	pub, err := o.Export(x, plan, DefaultBudget)
	require.NoError(t, err)

	return plan, pub
}

func card(id, body string) Card { return Card{ID: id, Body: []byte(body)} }

// Two nodes of one crew with the same T-n each export their own card, under their own node's folder; both land at home
// and both are on each node's copy after a refresh. A second export with nothing changed makes none, whatever its time.
func TestExportTwoNodesWithTheSameTaskNumber(t *testing.T) {
	ctx := context.Background()
	alpha, beta := nodeSpace(t), nodeSpace(t)
	home := alpha.Home()
	onAlpha := Local{Home: home, Decl: fixed(acme2), Here: "alpha", Crew: "web"}
	onBeta := asNode{home: home, d: acme2, c: Caller{Node: "beta", Crew: "web"}}

	xa, xb := Exporter{Crew: "web", Node: "alpha"}, Exporter{Crew: "web", Node: "beta"}

	_, pub := exportOn(t, alpha, xa, []Card{card("T-1", "# T-1: alpha's\n")}, nil)
	assert.True(t, pub.Entry.Op.Export)
	assert.Equal(t, ExportRole, pub.Entry.Meta.Role)

	exportOn(t, beta, xb, []Card{card("T-1", "# T-1: beta's\n")}, nil)

	s, err := beta.Sync(ctx, onBeta)
	require.NoError(t, err)
	require.Len(t, s.Landed, 1, "%+v", s)

	s, err = alpha.Sync(ctx, onAlpha)
	require.NoError(t, err)
	require.Len(t, s.Landed, 1, "%+v", s)

	_, err = beta.Sync(ctx, onBeta)
	require.NoError(t, err)

	for _, o := range []Org{alpha, beta} {
		a, err := os.ReadFile(filepath.Join(o.View(), "web", "tasks", "alpha", "T-1.md"))
		require.NoError(t, err)
		assert.Contains(t, string(a), "# T-1: alpha's\n")
		assert.Contains(t, string(a), "source_node: alpha\ncrew: web\n")

		b, err := os.ReadFile(filepath.Join(o.View(), "web", "tasks", "beta", "T-1.md"))
		require.NoError(t, err)
		assert.Contains(t, string(b), "# T-1: beta's\n")
		assert.Contains(t, string(b), "source_node: beta\n")
	}

	log, err := alpha.Log()
	require.NoError(t, err)
	require.Len(t, log, 2)
	assert.Equal(t, ExportRole, log[0].Role)

	// Nothing changed: no export, though the time and the space's revision did.
	plan, err := alpha.PlanExport(xa, []Card{card("T-1", "# T-1: alpha's\n")}, nil)
	require.NoError(t, err)
	assert.Nil(t, plan.Op)

	plan, err = alpha.PlanExport(xa, []Card{card("T-1", "# T-1: alpha's, changed\n")}, nil)
	require.NoError(t, err)
	require.NotNil(t, plan.Op)
	assert.Equal(t, []Item{{Action: ActionPut, Path: "web/tasks/alpha/T-1.md", SHA256: plan.Op.Items[0].SHA256, Size: plan.Op.Items[0].Size}}, plan.Op.Items)
}

// exportPublish hands op to home as caller under declaration d, with its content at hand.
func exportPublish(t *testing.T, home Home, d org.Declaration, c Caller, op Operation, blobs map[string][]byte) Outcome {
	t.Helper()

	raw, err := op.Encode()
	require.NoError(t, err)

	out, err := home.Publish(context.Background(), d, d.Home, c, raw, func(sum string) ([]byte, error) {
		if b, ok := blobs[sum]; ok {
			return b, nil
		}

		return nil, fs.ErrNotExist
	})
	require.NoError(t, err)

	return out
}

// Only a node's exporter writes its crew's export folder on that node: a role's operation is refused there, and from
// common/ too; an export is refused under another node's or another crew's folder, outside its folder, for a name that is no
// card, and for a move.
func TestHomeRefusesAForgedExport(t *testing.T) {
	home := nodeSpace(t).Home()
	body := []byte("# T-1\n")
	betaWeb := Caller{Node: "beta", Crew: "web", Role: "dev"}
	betaExport := Caller{Node: "beta", Crew: "web", Role: ExportRole}

	for _, p := range []string{"web/tasks/beta/T-1.md", "web/tasks/alpha/T-1.md", "web/Tasks/beta/T-1.md"} {
		op, blobs := put(p, body)

		out := exportPublish(t, home, acme2, betaWeb, op, blobs)
		assert.Equal(t, Refused, out.Status, "a role's write to %s", p)
		assert.Contains(t, out.Reason, "task export", p)
	}

	for _, p := range []string{"web/tasks/alpha/T-1.md", "office/tasks/beta/T-1.md", "web/x.md", "web/tasks/beta/notes.md",
		"web/tasks/beta/sub/T-1.md", "common/T-1.md"} {
		op, blobs := put(p, body)
		op.Export = true

		out := exportPublish(t, home, acme2, betaExport, op, blobs)
		assert.Equal(t, Refused, out.Status, "an export from beta to %s", p)
		assert.Contains(t, out.Reason, "the export of crew web on node beta writes web/tasks/beta/T-<n>.md", p)
	}

	op, blobs := put("web/tasks/beta/T-1.md", body)
	op.Export = true
	out := exportPublish(t, home, acme2, betaExport, op, blobs)
	require.Equal(t, Landed, out.Status, out.Reason)

	// A role cannot take a card away or move one in, from its own shelf or from common/.
	for _, it := range []Item{
		{Action: ActionRm, Path: "web/tasks/beta/T-1.md"},
		{Action: ActionMv, From: "web/tasks/beta/T-1.md", Path: "web/T-1.md"},
	} {
		op := Operation{V: Version, OpID: NewOpID(), Org: "acme", Items: []Item{it}}
		out := exportPublish(t, home, acme2, betaWeb, op, nil)
		assert.Equal(t, Refused, out.Status, "%+v", it)
	}

	op, blobs = put("common/x.md", body)
	require.Equal(t, Landed, exportPublish(t, home, acme2, betaWeb, op, blobs).Status)

	mv := Operation{V: Version, OpID: NewOpID(), Org: "acme", Items: []Item{{Action: ActionMv, From: "common/x.md", Path: "web/tasks/beta/T-2.md"}}}
	out = exportPublish(t, home, acme2, betaWeb, mv, nil)
	assert.Equal(t, Refused, out.Status, "a rename from common/ into the export")

	// An export never moves, not even within its folder; that is refused before home.
	exMv := Operation{V: Version, OpID: NewOpID(), Org: "acme", Export: true,
		Items: []Item{{Action: ActionMv, From: "web/tasks/beta/T-1.md", Path: "web/tasks/beta/T-2.md"}}}
	require.ErrorContains(t, exMv.Check(), "never moves")

	// The export's secret scan runs at home as well: a card sent around the client's scan is refused, naming no value.
	secret := []byte("---\nv: 1\n---\n-----BEGIN " + "OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjE\n")
	op, blobs = put("web/tasks/beta/T-3.md", secret)
	op.Export = true
	out = exportPublish(t, home, acme2, betaExport, op, blobs)
	assert.Equal(t, Refused, out.Status)
	assert.Contains(t, out.Reason, "private key")
	assert.NotContains(t, out.Reason, "b3BlbnNzaC1rZXktdjE")
}

// The client refuses what home would: a role's operation under */tasks/, an export outside its folder.
func TestClientRefusesExportPathsEarly(t *testing.T) {
	o := nodeSpace(t)

	op, blobs := put("web/tasks/alpha/T-1.md", []byte("x\n"))
	_, err := o.Publish(webDev, op, blobs, DefaultBudget)
	require.ErrorContains(t, err, "task export")

	op, blobs = put("web/tasks/beta/T-1.md", []byte("x\n"))
	op.Export = true
	_, err = o.Publish(Author{Crew: "web", Node: "alpha", Role: ExportRole}, op, blobs, DefaultBudget)
	require.ErrorContains(t, err, "writes web/tasks/alpha/T-<n>.md")

	assert.Empty(t, pending(t, o))
}

// A card the scan blocks is exported as T-n.unavailable naming the rule and the line, never the value; once the card is
// clean again it comes back and the mark goes. A task gone from the ledger takes its card away; one that did not read keeps it.
func TestExportMarksABlockedCardUnavailable(t *testing.T) {
	ctx := context.Background()
	alpha := nodeSpace(t)
	onAlpha := Local{Home: alpha.Home(), Decl: fixed(acme2), Here: "alpha", Crew: "web"}
	x := Exporter{Crew: "web", Node: "alpha"}
	key := "-----BEGIN " + "RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA7\n"

	plan, _ := exportOn(t, alpha, x, []Card{card("T-1", "fine\n"), card("T-2", "notes\n"+key), card("T-3", "three\n")}, nil)
	assert.Equal(t, []string{"T-2"}, plan.Unavailable)

	_, err := alpha.Sync(ctx, onAlpha)
	require.NoError(t, err)

	mark, err := os.ReadFile(filepath.Join(alpha.View(), "web", "tasks", "alpha", "T-2.unavailable"))
	require.NoError(t, err)
	assert.Contains(t, string(mark), "T-2 of crew web on node alpha is not exported: the scan found line 11: private key")
	assert.NotContains(t, string(mark), "MIIEowIBAAKCAQEA7")
	assert.NoFileExists(t, filepath.Join(alpha.View(), "web", "tasks", "alpha", "T-2.md"))

	// T-2 is clean now, T-3 is gone from the ledger, T-1 did not read this time.
	plan, err = alpha.PlanExport(x, []Card{card("T-2", "notes, the key taken out\n")}, map[string]bool{"T-1": true})
	require.NoError(t, err)
	require.NotNil(t, plan.Op)

	var got []string
	for _, it := range plan.Op.Items {
		got = append(got, it.Action+" "+it.Path)
	}

	assert.Equal(t, []string{"put web/tasks/alpha/T-2.md", "rm web/tasks/alpha/T-2.unavailable", "rm web/tasks/alpha/T-3.md"}, got)
}

// One export of a crew on a node waits at a time: the next is planned on a copy that holds it. Home's refusal holds the next
// back for ExportBackoff; the next one takes the refused one's place in the journal.
func TestExportWaitsForTheLastAndBacksOffARefusal(t *testing.T) {
	o := nodeSpace(t)
	x := Exporter{Crew: "web", Node: "alpha"}

	why, err := o.ExportWaits(x)
	require.NoError(t, err)
	assert.Empty(t, why)

	_, pub := exportOn(t, o, x, []Card{card("T-1", "one\n")}, nil)

	why, err = o.ExportWaits(x)
	require.NoError(t, err)
	assert.Contains(t, why, "waits to land")

	other, err := o.ExportWaits(Exporter{Crew: "office", Node: "alpha"})
	require.NoError(t, err)
	assert.Empty(t, other, "another crew's export is its own")

	require.NoError(t, o.Journal().Reject(pub.Entry.Op.OpID, "home said no"))

	why, err = o.ExportWaits(x)
	require.NoError(t, err)
	assert.Contains(t, why, "home said no")

	defer func(prev func() time.Time) { now = prev }(now)
	now = func() time.Time { return time.Now().UTC().Add(ExportBackoff + time.Minute) }

	why, err = o.ExportWaits(x)
	require.NoError(t, err)
	assert.Empty(t, why)

	exportOn(t, o, x, []Card{card("T-1", "one\n")}, nil)

	rejected, err := o.Journal().Rejected()
	require.NoError(t, err)
	assert.Empty(t, rejected, "the new export stands for the refused one")
}

// The hour after a refusal counts from the refusal, not from when the export was made: one that waited long for home and
// was refused just now still holds the next back.
func TestExportBackoffStartsAtTheRefusal(t *testing.T) {
	o := nodeSpace(t)
	x := Exporter{Crew: "web", Node: "alpha"}

	defer func(prev func() time.Time) { now = prev }(now)

	now = func() time.Time { return time.Now().UTC().Add(-2 * ExportBackoff) }
	_, pub := exportOn(t, o, x, []Card{card("T-1", "one\n")}, nil)

	now = func() time.Time { return time.Now().UTC() }
	require.NoError(t, o.Journal().Reject(pub.Entry.Op.OpID, "home said no"))

	why, err := o.ExportWaits(x)
	require.NoError(t, err)
	assert.Contains(t, why, "home said no", "refused just now: the next waits an hour")

	now = func() time.Time { return time.Now().UTC().Add(ExportBackoff + time.Minute) }

	why, err = o.ExportWaits(x)
	require.NoError(t, err)
	assert.Empty(t, why)
}

// A refused export the next one stands for leaves the operation ids before it is removed: a removal a crash cut short
// leaves a hidden folder no listing reads, which blocks no export and which the refresh's Tidy takes away.
func TestExportForgetCutShortBlocksNothing(t *testing.T) {
	o := nodeSpace(t)
	x := Exporter{Crew: "web", Node: "alpha"}
	j := o.Journal()

	_, pub := exportOn(t, o, x, []Card{card("T-1", "one\n")}, nil)
	require.NoError(t, j.Reject(pub.Entry.Op.OpID, "home said no"))

	// What a crash inside forget can leave: the entry renamed out of the ids, its removal half done.
	rejected, err := j.Rejected()
	require.NoError(t, err)
	require.Len(t, rejected, 1)

	gone := filepath.Join(j.Dir, removingDirPf+pub.Entry.Op.OpID+"-cut")
	require.NoError(t, os.Rename(rejected[0].dir, gone))
	require.NoError(t, os.Remove(filepath.Join(gone, opFile)))

	defer func(prev func() time.Time) { now = prev }(now)
	now = func() time.Time { return time.Now().UTC().Add(ExportBackoff + time.Minute) }

	for range 2 {
		why, err := o.ExportWaits(x)
		require.NoError(t, err)
		assert.Empty(t, why)
	}

	_, pub2 := exportOn(t, o, x, []Card{card("T-1", "one\n")}, nil)
	require.NoError(t, j.Reject(pub2.Entry.Op.OpID, "home said no again"))

	now = func() time.Time { return time.Now().UTC().Add(2*ExportBackoff + time.Minute) }
	exportOn(t, o, x, []Card{card("T-1", "one\n")}, nil)

	rejected, err = j.Rejected()
	require.NoError(t, err)
	assert.Empty(t, rejected)

	removing := func() []string {
		names, err := os.ReadDir(j.Dir)
		require.NoError(t, err)

		var out []string

		for _, n := range names {
			if strings.HasPrefix(n.Name(), removingDirPf) {
				out = append(out, n.Name())
			}
		}

		return out
	}

	assert.Equal(t, []string{filepath.Base(gone)}, removing(), "a whole forget leaves no folder; the cut one is left to Tidy")

	require.NoError(t, j.Tidy(time.Now()))
	assert.Empty(t, removing())
}

// An export of more cards than ExportBatch carries the first of them and says more wait.
func TestExportBatches(t *testing.T) {
	o := nodeSpace(t)

	cards := make([]Card, 0, ExportBatch+5)
	for i := 1; i <= ExportBatch+5; i++ {
		id := "T-" + strconv.Itoa(i)
		cards = append(cards, card(id, id+"\n"))
	}

	plan, err := o.PlanExport(Exporter{Crew: "web", Node: "alpha"}, cards, nil)
	require.NoError(t, err)
	require.NotNil(t, plan.Op)
	assert.True(t, plan.More)
	assert.Len(t, plan.Op.Items, ExportBatch)
	assert.Len(t, plan.Blobs, ExportBatch)
	assert.Equal(t, "web/tasks/alpha/T-1.md", plan.Op.Items[0].Path)
	require.NoError(t, plan.Op.Check())
}

// Roles' publications go to home before the exports, whatever their order in the journal.
func TestSyncHandsExportsOverLast(t *testing.T) {
	ctx := context.Background()
	o := nodeSpace(t)

	exportOn(t, o, Exporter{Crew: "web", Node: "alpha"}, []Card{card("T-1", "one\n")}, nil)

	op, blobs := put("web/a.txt", []byte("a\n"))
	publishOn(t, o, webDev, op, blobs)

	var order []bool

	r := recordOrder{Local: Local{Home: o.Home(), Decl: fixed(acme2), Here: "alpha", Crew: "web"}, order: &order}

	s, err := o.Sync(ctx, r)
	require.NoError(t, err)
	require.Len(t, s.Landed, 2)
	assert.Equal(t, []bool{false, true}, order)
}

type recordOrder struct {
	Local

	order *[]bool
}

func (r recordOrder) Publish(ctx context.Context, e Entry, blob func(string) ([]byte, error)) (Outcome, error) {
	*r.order = append(*r.order, e.Op.Export)

	return r.Local.Publish(ctx, e, blob)
}
