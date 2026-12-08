package space

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/org"
)

// One test per write that adds to the space on a node: the byte that would pass the budget is refused, nothing half
// written stays, and the last byte that fits is taken. A refresh is the one write that is counted and never refused.

// budgetFor is the budget whose usable part is usable bytes.
func budgetFor(t *testing.T, usable int64) int64 {
	t.Helper()

	est := usable * 100 / (100 - ReservePercent)
	for b := est - 64; b <= est+64; b++ {
		if Usable(b) == usable {
			return b
		}
	}

	t.Fatalf("no budget has %d usable bytes", usable)

	return 0
}

// viewWith points o's copy at a view of its own holding files, path to content.
func viewWith(t *testing.T, o Org, name string, files map[string][]byte) {
	t.Helper()

	dir := filepath.Join(o.Dir, viewsDir, name)
	require.NoError(t, os.MkdirAll(dir, 0o700))

	for p, b := range files {
		full := filepath.Join(dir, filepath.FromSlash(p))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o700))
		require.NoError(t, os.WriteFile(full, b, 0o444))
	}

	require.NoError(t, o.point(filepath.Join(viewsDir, name)))
}

// A file of the copy's view a line names is kept as a link to it only once the space has room for it whole: one byte
// short, nothing is linked and the reference waits with why; to the last byte, it is kept.
func TestPinLinkedFromTheViewNeedsRoomForItWhole(t *testing.T) {
	const budget = 100_000

	body := []byte(strings.Repeat("v", 1000))
	size := int64(len(body))
	rev := strings.Repeat("a", 40)
	o := refCopy(t, rev, Revision{Rev: rev, Items: []Item{{Action: ActionPut, Path: "web/x.csv", SHA256: Sum(body), Size: size}}})
	viewWith(t, o, "v1", map[string][]byte{"web/x.csv": body})

	r := Ref{Org: "acme", Rev: rev, Path: "web/x.csv"}

	// The view's file is counted in live, and the pin would count it whole again.
	require.NoError(t, o.writeHead(Head{V: 1, Rev: rev, History: Usable(budget) - 2*size + 1}))

	kept, err := o.Pin(r, budget)
	require.NoError(t, err, "no room is a wait")
	assert.False(t, kept)
	assert.Contains(t, o.Waits(r), "the space has no room to keep it here")

	_, err = os.Stat(filepath.Join(o.Dir, pinnedDir, Sum(body)))
	require.ErrorIs(t, err, fs.ErrNotExist, "nothing linked, no folder left")

	u, err := o.Usage()
	require.NoError(t, err)
	assert.Zero(t, u.Pinned)

	wanted, err := o.Wanted()
	require.NoError(t, err)
	require.Len(t, wanted, 1)
	assert.Equal(t, r.String(), wanted[0].Ref)

	require.NoError(t, o.writeHead(Head{V: 1, Rev: rev, History: Usable(budget) - 2*size}))

	kept, err = o.Pin(r, budget)
	require.NoError(t, err)
	assert.True(t, kept, "to the last byte")

	u, err = o.Usage()
	require.NoError(t, err)
	assert.Equal(t, Usable(budget), u.Total())
	assert.Equal(t, size, u.Shared)
}

// The same content at three revisions, each linked from the view while a refresh had it and let go after: every pin
// asks for its whole size, so the space never passes its usable part, and the one there is no room for waits with why.
func TestLinkedPinsOverRefreshesStayWithinTheBudget(t *testing.T) {
	const size = 1 << 20

	revs := []string{strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40), strings.Repeat("d", 40)}
	bodies := [][]byte{noise(21, size), noise(22, size), noise(23, size)}
	put := func(i int) Item {
		return Item{Action: ActionPut, Path: "web/f.csv", SHA256: Sum(bodies[i]), Size: size}
	}
	o := refCopy(t, revs[3],
		Revision{Rev: revs[0], Items: []Item{put(0)}},
		Revision{Rev: revs[1], Parent: revs[0], Items: []Item{put(1)}},
		Revision{Rev: revs[2], Parent: revs[1], Items: []Item{put(2)}},
		Revision{Rev: revs[3], Parent: revs[2], Items: []Item{{Action: ActionRm, Path: "web/f.csv"}}})
	require.NoError(t, o.writeHead(Head{V: 1, Rev: revs[3], History: 64 << 10}))

	budget := budgetFor(t, 3*size)

	kept := 0

	for i := range 3 {
		viewWith(t, o, "v"+itoa(int64(i)), map[string][]byte{"web/f.csv": bodies[i]})

		if i > 0 {
			require.NoError(t, removeTree(filepath.Join(o.Dir, viewsDir, "v"+itoa(int64(i-1)))))
		}

		r := Ref{Org: "acme", Rev: revs[i], Path: "web/f.csv"}

		ok, err := o.Pin(r, budget)
		require.NoError(t, err)

		if ok {
			kept++
		} else {
			assert.Contains(t, o.Waits(r), "no room to keep it here")
		}

		u, err := o.Usage()
		require.NoError(t, err)
		assert.LessOrEqual(t, u.Total(), Usable(budget), "pin %d", i)
	}

	assert.Equal(t, 1, kept, "the first fits beside its view file; the second would pass the budget")
}

// A link that does not hold the content it was made for (a refresh replaced the view between the look and the link)
// takes no name and leaves nothing kept: the reference stays wanted.
func TestPinnedLinkIsCheckedAfterItIsMade(t *testing.T) {
	want, other := []byte("a,b\n1,2\n"), []byte("a,b\n3,4\n")
	rev := strings.Repeat("a", 40)
	f := File{Path: "web/x.csv", Size: int64(len(want)), SHA256: Sum(want)}
	o := refCopy(t, rev, Revision{Rev: rev, Items: []Item{{Action: ActionPut, Path: f.Path, SHA256: f.SHA256, Size: f.Size}}})
	viewWith(t, o, "v1", map[string][]byte{"web/x.csv": other})

	err := o.linkPinned(f, "x.csv", filepath.Join(o.View(), "web", "x.csv"), DefaultBudget)
	require.ErrorIs(t, err, errLinkMoved)

	_, ok := o.kept(f)
	assert.False(t, ok)

	_, err = os.Stat(filepath.Join(o.Dir, pinnedDir, f.SHA256))
	require.ErrorIs(t, err, fs.ErrNotExist)

	r := Ref{Org: "acme", Rev: rev, Path: "web/x.csv"}

	kept, err := o.Pin(r, DefaultBudget)
	require.NoError(t, err)
	assert.False(t, kept, "the view holds other content: wanted, for a refresh to read")

	wanted, err := o.Wanted()
	require.NoError(t, err)
	assert.Len(t, wanted, 1)
}

// A refresh is counted and never refused, though it takes the node past its budget (the files kept here for lines,
// which home does not count, fill it): the copy follows home; then this node publishes nothing and keeps no new file a
// line names, each refused before anything is written, until there is room again.
func TestRefreshPastTheBudgetIsCountedAndRefusesWhatComesAfter(t *testing.T) {
	ctx := context.Background()
	home := nodeSpace(t).Home()
	web := Caller{Node: "alpha", Crew: "web", Role: "dev"}

	body := noise(31, 1<<20)
	op, blobs := put("web/a.bin", body)
	out, err := homePublish(t, home, web, op, blobs)
	require.NoError(t, err)
	require.Equal(t, Landed, out.Status, out.Reason)

	d := acme
	d.SpaceMax = 64 << 20
	budget := Budget(d)

	o := nodeSpace(t)
	filler := filepath.Join(o.Dir, pinnedDir, ".filler.tmp")
	require.NoError(t, os.MkdirAll(filepath.Dir(filler), 0o700))
	fh, err := os.Create(filler)
	require.NoError(t, err)
	require.NoError(t, fh.Truncate(Usable(budget)-1))
	require.NoError(t, fh.Close())

	s, err := o.Sync(ctx, Local{Home: home, Decl: fixed(d), Here: "alpha", Crew: "web"})
	require.NoError(t, err, "a refresh is never refused")
	assert.Equal(t, out.Rev, s.Rev)
	assert.Equal(t, 1, s.Fetched)

	got, err := os.ReadFile(filepath.Join(o.View(), "web", "a.bin"))
	require.NoError(t, err)
	assert.Equal(t, body, got)

	u, err := o.Usage()
	require.NoError(t, err)
	assert.Greater(t, u.Total(), Usable(budget), "counted")
	assert.Equal(t, int64(len(body)), u.Live)
	assert.Positive(t, u.History)

	// A publication: refused, nothing journaled.
	op, blobs = put("web/b.txt", []byte("b\n"))

	_, err = o.Publish(webDev, op, blobs, budget)

	var qe *QuotaError
	require.ErrorAs(t, err, &qe)
	assert.Empty(t, pending(t, o))

	journal, staging, err := o.Journal().Usage()
	require.NoError(t, err)
	assert.Zero(t, journal+staging)

	// A file a line names, in the view: refused, with why, nothing linked.
	r := Ref{Org: "acme", Rev: out.Rev, Path: "web/a.bin"}

	kept, err := o.Pin(r, budget)
	require.NoError(t, err)
	assert.False(t, kept)
	assert.Contains(t, o.Waits(r), "no room to keep it here")

	_, err = os.Stat(filepath.Join(o.Dir, pinnedDir, Sum(body)))
	require.ErrorIs(t, err, fs.ErrNotExist)

	// Room again: kept.
	require.NoError(t, os.Remove(filler))

	kept, err = o.Pin(r, budget)
	require.NoError(t, err)
	assert.True(t, kept)
}

// A task export is a publication: past the budget it is refused, and nothing is journaled.
func TestExportStopsAtTheBudget(t *testing.T) {
	o := spaceWith(t, nil)
	x := Exporter{Crew: "web", Node: "alpha"}

	plan, err := o.PlanExport(x, []Card{card("T-1", "# T-1\n")}, nil)
	require.NoError(t, err)
	require.NotNil(t, plan.Op)

	const budget = 64 << 20

	require.NoError(t, o.writeHead(Head{V: 1, History: Usable(budget)}))

	_, err = o.Export(x, plan, budget)

	var qe *QuotaError
	require.ErrorAs(t, err, &qe)
	assert.Empty(t, pending(t, o))

	journal, staging, err := o.Journal().Usage()
	require.NoError(t, err)
	assert.Zero(t, journal+staging)
}

// The same publication again adds nothing, so it is answered as it was even once the space is full: on the node, the
// journal's entry; at home, the outcome it kept.
func TestReplayNeedsNoRoom(t *testing.T) {
	o := spaceWith(t, nil)

	op, blobs := put("web/a.txt", []byte("a\n"))

	first, err := o.Publish(webDev, op, blobs, DefaultBudget)
	require.NoError(t, err)

	const budget = 64 << 20

	require.NoError(t, o.writeHead(Head{V: 1, History: Usable(budget)}))

	again, err := o.Publish(webDev, op, blobs, budget)
	require.NoError(t, err)
	assert.True(t, again.Replayed)
	assert.Equal(t, first.Entry.Op.OpID, again.Entry.Op.OpID)
	assert.Len(t, pending(t, o), 1)

	home := nodeSpace(t).Home()
	web := Caller{Node: "alpha", Crew: "web", Role: "dev"}

	raw, err := op.Encode()
	require.NoError(t, err)

	out, err := homePublish(t, home, web, op, blobs)
	require.NoError(t, err)
	require.Equal(t, Landed, out.Status, out.Reason)

	d := acme
	d.SpaceMax = 1

	out, err = home.Publish(context.Background(), d, "alpha", web, raw, nil)
	require.NoError(t, err)
	assert.Equal(t, Landed, out.Status)
	assert.True(t, out.Replayed)
}

// homeWith publishes op at home under d, its content from blobs.
func homeWith(t *testing.T, home Home, d org.Declaration, c Caller, op Operation, blobs map[string][]byte) Outcome {
	t.Helper()

	raw, err := op.Encode()
	require.NoError(t, err)

	out, err := home.Publish(context.Background(), d, "alpha", c, raw, func(sum string) ([]byte, error) {
		if b, ok := blobs[sum]; ok {
			return b, nil
		}

		return nil, fs.ErrNotExist
	})
	require.NoError(t, err)

	return out
}

// homeUsed is what the space takes at home now, as its checks count it.
func homeUsed(t *testing.T, home Home) Usage {
	t.Helper()

	info, err := home.Head(context.Background(), acme, "alpha", Caller{Node: "alpha", Crew: "web"}, "")
	require.NoError(t, err)

	m, err := home.manifest(context.Background(), info.Rev)
	require.NoError(t, err)

	u, err := home.usage("", "", m)
	require.NoError(t, err)

	return u
}

// Home lands a publication whose landing (the live file and its history copy) fills the usable part to the last byte,
// and refuses one byte less of room without writing a thing to the history.
func TestHomeLandsToTheLastByte(t *testing.T) {
	home := nodeSpace(t).Home()
	web := Caller{Node: "alpha", Crew: "web", Role: "dev"}

	op, blobs := put("web/a.txt", []byte("a\n"))
	out := homeWith(t, home, acme, web, op, blobs)
	require.Equal(t, Landed, out.Status, out.Reason)

	before := homeUsed(t, home)
	repo, err := dirSize(home.repo())
	require.NoError(t, err)

	body := noise(41, 1000)
	add := 2 * int64(len(body))

	d := acme
	d.SpaceMax = budgetFor(t, before.Total()+add-1)

	op, blobs = put("web/b.bin", body)
	out = homeWith(t, home, d, web, op, blobs)
	require.Equal(t, Refused, out.Status)
	assert.Contains(t, out.Reason, "is full for this")

	after, err := dirSize(home.repo())
	require.NoError(t, err)
	assert.Equal(t, repo, after, "nothing written to the history")
	assert.Equal(t, before, homeUsed(t, home))

	landing, err := dirSize(filepath.Join(home.Dir, "tmp"))
	require.NoError(t, err)
	assert.Zero(t, landing)

	d.SpaceMax = budgetFor(t, before.Total()+add)

	op, blobs = put("web/b.bin", body)
	out = homeWith(t, home, d, web, op, blobs)
	assert.Equal(t, Landed, out.Status, out.Reason)
}

// Home holds room for an upload whole when it asks for it: one that would pass by a byte is refused before anything
// is staged; one that fills the room to the last byte is asked for, and a chunk past the content's size is not written.
func TestHomeStagesToTheLastByte(t *testing.T) {
	home := nodeSpace(t).Home()
	web := Caller{Node: "alpha", Crew: "web", Role: "dev"}

	big := noise(51, 1<<20)
	op, blobs := put("web/a.bin", big)
	out := homeWith(t, home, acme, web, op, blobs)
	require.Equal(t, Landed, out.Status, out.Reason)

	used := homeUsed(t, home).Total()

	// The same content over the same path from its head grows nothing once landed: its upload may take the whole budget.
	again := func() (Operation, []byte) {
		op, _ := put("web/a.bin", big)
		op.BaseRev = out.Rev

		raw, err := op.Encode()
		require.NoError(t, err)

		return op, raw
	}

	d := acme

	op, raw := again()
	d.SpaceMax = used + reserve(op, raw) - 1

	got := homeWith(t, home, d, web, op, nil)
	require.Equal(t, Refused, got.Status)
	assert.Contains(t, got.Reason, "no room to take")

	_, err := os.Stat(home.incoming(web.Node, op.OpID))
	require.ErrorIs(t, err, fs.ErrNotExist, "nothing staged")

	op, raw = again()
	d.SpaceMax = used + reserve(op, raw)

	got = homeWith(t, home, d, web, op, nil)
	require.Equal(t, Need, got.Status, got.Reason)

	sum := Sum(big)

	have, decided, err := home.Stage(d, "alpha", web, op.OpID, sum, 0, append(big[:len(big):len(big)], 'x'))
	require.NoError(t, err)
	assert.False(t, decided)
	assert.Zero(t, have, "a chunk past the content's size is not written")
	assert.Zero(t, home.staged(web.Node, op.OpID, sum))

	for have < int64(len(big)) {
		end := min(int64(len(big)), have+StageMax)

		have, _, err = home.Stage(d, "alpha", web, op.OpID, sum, have, big[have:end])
		require.NoError(t, err)
	}

	assert.Equal(t, int64(len(big)), home.staged(web.Node, op.OpID, sum), "the content whole, within the room held for it")
}

// On the space's home the node's one accounting counts what home holds there: the repository for the history and the
// uploads it waits for, whole.
func TestHomeNodeCountsItsHistoryAndUploads(t *testing.T) {
	o := nodeSpace(t)
	home := o.Home()
	office := Caller{Node: "beta", Crew: "office", Role: "analyst"}

	op, blobs := put("office/a.txt", []byte("a\n"))
	out := homeWith(t, home, acme, office, op, blobs)
	require.Equal(t, Landed, out.Status, out.Reason)

	body := noise(61, 1<<20)
	op, _ = put("office/b.bin", body)
	out = homeWith(t, home, acme, office, op, nil)
	require.Equal(t, Need, out.Status, out.Reason)

	repo, err := dirSize(home.repo())
	require.NoError(t, err)

	u, err := o.Usage()
	require.NoError(t, err)
	assert.Equal(t, repo, u.History, "the repository, not what the copy was last told")
	assert.GreaterOrEqual(t, u.Staging, int64(len(body)), "the upload asked for, whole before any of it arrived")
}

// On the space's home the node's accounting reads home's repository and its landing's scratch under home's lock: a
// landing writes its content to tmp, then into the repository, then removes tmp, and a count read across that would
// find it in neither. It waits for the landing, then counts what it left.
func TestHomeNodeCountsAfterTheLandingUnderWay(t *testing.T) {
	o := nodeSpace(t)
	home := o.Home()
	office := Caller{Node: "beta", Crew: "office", Role: "analyst"}

	op, blobs := put("office/a.txt", []byte("a\n"))
	require.Equal(t, Landed, homeWith(t, home, acme, office, op, blobs).Status)

	held := make(chan struct{})
	release := make(chan struct{})
	landed := make(chan error, 1)

	go func() {
		landed <- home.lock(func() error {
			close(held)
			<-release

			return os.WriteFile(filepath.Join(home.repo(), "landed"), make([]byte, 4096), 0o600)
		})
	}()

	<-held

	counted := make(chan Usage, 1)

	go func() {
		u, err := o.Usage()
		assert.NoError(t, err)
		counted <- u
	}()

	select {
	case <-counted:
		t.Fatal("counted while a landing held home")
	case <-time.After(300 * time.Millisecond):
	}

	close(release)
	require.NoError(t, <-landed)

	repo, err := dirSize(home.repo())
	require.NoError(t, err)
	assert.Equal(t, repo, (<-counted).History, "what the landing left")
}
