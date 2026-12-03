package space

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pinRemote is home serving the one content body at any revision, counting its reads.
type pinRemote struct {
	Remote

	body  []byte
	reads *atomic.Int32
}

func (r pinRemote) Read(_ context.Context, _ string, _ File) ([]byte, error) {
	r.reads.Add(1)

	return r.body, nil
}

// pinnedCopy is a copy of acme whose log puts body at web/x.csv, moves it to web/y.csv, leaves it, and removes it; its
// head is the removal, its history as home says history.
func pinnedCopy(t *testing.T, body []byte, history int64) (Org, []string) {
	t.Helper()

	revs := []string{strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40), strings.Repeat("d", 40)}
	o := refCopy(t, revs[3],
		Revision{Rev: revs[0], Items: []Item{{Action: ActionPut, Path: "web/x.csv", SHA256: Sum(body), Size: int64(len(body))}}},
		Revision{Rev: revs[1], Parent: revs[0], Items: []Item{{Action: ActionMv, From: "web/x.csv", Path: "web/y.csv"}}},
		Revision{Rev: revs[2], Parent: revs[1]},
		Revision{Rev: revs[3], Parent: revs[2], Items: []Item{{Action: ActionRm, Path: "web/y.csv"}}})
	require.NoError(t, o.writeHead(Head{V: 1, Rev: revs[3], History: history}))

	return o, revs
}

// The same content named at three revisions, under two paths, is read from home once and kept once, and the space
// counts it: what pinned/ takes on disk is in its usage.
func TestPinKeepsEachContentOnce(t *testing.T) {
	body := []byte(strings.Repeat("x", 1<<20))
	o, revs := pinnedCopy(t, body, int64(len(body)))

	refs := []Ref{
		{Org: "acme", Rev: revs[0], Path: "web/x.csv"},
		{Org: "acme", Rev: revs[1], Path: "web/y.csv"},
		{Org: "acme", Rev: revs[2], Path: "web/y.csv"},
	}

	for _, r := range refs {
		kept, err := o.Pin(r, DefaultBudget)
		require.NoError(t, err)
		require.False(t, kept, "the copy's view never held it")
	}

	var reads atomic.Int32

	n, err := o.PinWanted(context.Background(), pinRemote{body: body, reads: &reads}, DefaultBudget)
	require.NoError(t, err)
	assert.Equal(t, 1, n, "read from home once")
	assert.Equal(t, int32(1), reads.Load())

	var where []string

	for _, r := range refs {
		p, ok := o.Kept(r)
		require.True(t, ok, r)

		got, err := os.ReadFile(p)
		require.NoError(t, err)
		assert.Equal(t, body, got)

		where = append(where, p)
	}

	assert.Equal(t, where[0], where[1])
	assert.Equal(t, where[0], where[2])

	physical, err := dirSize(filepath.Join(o.Dir, pinnedDir))
	require.NoError(t, err)
	assert.Equal(t, int64(len(body)), physical, "one copy")

	u, err := o.Usage()
	require.NoError(t, err)
	assert.Equal(t, int64(len(body)), u.Pinned)
	assert.Equal(t, int64(len(body))+physical, u.Total(), "history and what pinned/ takes")

	// Named again, it is kept already: nothing is wanted, nothing read.
	kept, err := o.Pin(Ref{Org: "acme", Rev: revs[2], Path: "web/y.csv"}, DefaultBudget)
	require.NoError(t, err)
	assert.True(t, kept)

	n, err = o.PinWanted(context.Background(), pinRemote{body: body, reads: &reads}, DefaultBudget)
	require.NoError(t, err)
	assert.Zero(t, n)
	assert.Equal(t, int32(1), reads.Load())
}

// A content the space has no room for is not read and not written: it stays wanted, with why, until the space has room;
// one that fills the space to its last usable byte is kept.
func TestPinWaitsForRoomInTheBudget(t *testing.T) {
	const budget = 100_000

	body := []byte(strings.Repeat("y", 1000))
	r := Ref{Org: "acme", Rev: strings.Repeat("a", 40), Path: "web/x.csv"}

	// One byte over.
	o, revs := pinnedCopy(t, body, Usable(budget)-int64(len(body))+1)
	require.Equal(t, r.Rev, revs[0])

	kept, err := o.Pin(r, DefaultBudget)
	require.NoError(t, err)
	require.False(t, kept)
	assert.Empty(t, o.Waits(r), "not looked at yet")

	var reads atomic.Int32

	n, err := o.PinWanted(context.Background(), pinRemote{body: body, reads: &reads}, budget)
	require.NoError(t, err, "no room is a wait, not a failed refresh")
	assert.Zero(t, n)
	assert.Zero(t, reads.Load(), "nothing is read for content with no room")

	physical, err := dirSize(filepath.Join(o.Dir, pinnedDir))
	require.NoError(t, err)
	assert.Zero(t, physical)

	_, ok := o.Kept(r)
	assert.False(t, ok)
	assert.Contains(t, o.Waits(r), "the space has no room to keep it here: it holds ")
	assert.Contains(t, o.Waits(r), "and the file is 1000 B")

	// Room to the last byte: kept, and the wait is gone.
	require.NoError(t, o.writeHead(Head{V: 1, Rev: revs[3], History: Usable(budget) - int64(len(body))}))

	n, err = o.PinWanted(context.Background(), pinRemote{body: body, reads: &reads}, budget)
	require.NoError(t, err)
	assert.Equal(t, 1, n)

	_, ok = o.Kept(r)
	assert.True(t, ok)
	assert.Empty(t, o.Waits(r))

	u, err := o.Usage()
	require.NoError(t, err)
	assert.Equal(t, Usable(budget), u.Total())
}

// Two writes at once with room for one: the check and the write are one step, so the second finds the room taken. The
// same content twice is kept once, and the second takes no room.
func TestPinnedCopiesShareTheBudget(t *testing.T) {
	const budget = 100_000

	a, b := []byte(strings.Repeat("a", 1000)), []byte(strings.Repeat("b", 1000))
	o, _ := pinnedCopy(t, a, Usable(budget)-1500)

	files := []File{
		{Path: "web/a.csv", Size: int64(len(a)), SHA256: Sum(a)},
		{Path: "web/b.csv", Size: int64(len(b)), SHA256: Sum(b)},
	}
	bodies := [][]byte{a, b}

	errs := make([]error, 2)

	var wg sync.WaitGroup

	for i := range files {
		wg.Go(func() { errs[i] = o.keepCopy(files[i], filepath.Base(files[i].Path), bodies[i], budget) })
	}

	wg.Wait()

	var full *QuotaError

	kept := 0

	for _, err := range errs {
		switch {
		case err == nil:
			kept++
		case errors.As(err, &full):
		default:
			require.NoError(t, err)
		}
	}

	assert.Equal(t, 1, kept, "room for one")

	u, err := o.Usage()
	require.NoError(t, err)
	assert.Equal(t, int64(1000), u.Pinned)
	assert.LessOrEqual(t, u.Total(), Usable(budget))

	// The content kept, written again: no room needed, nothing new.
	for i, f := range files {
		if _, ok := o.kept(f); ok {
			require.NoError(t, o.keepCopy(f, "other.csv", bodies[i], budget))
		}
	}

	u, err = o.Usage()
	require.NoError(t, err)
	assert.Equal(t, int64(1000), u.Pinned)
}

// A file the copy's view holds is kept as a link to it, and counts whole from the start: in pinned, and as shared while
// the view holds the same file (counted in live too); once the view lets it go, in pinned alone.
func TestPinnedLinkCountsWholeFromTheStart(t *testing.T) {
	body := []byte("a,b\n1,2\n")
	rev := strings.Repeat("a", 40)
	o := refCopy(t, rev, Revision{Rev: rev, Items: []Item{{Action: ActionPut, Path: "web/x.csv", SHA256: Sum(body), Size: int64(len(body))}}})

	view := filepath.Join(o.Dir, viewsDir, "v1")
	require.NoError(t, os.MkdirAll(filepath.Join(view, "web"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(view, "web", "x.csv"), body, 0o444))
	require.NoError(t, o.point(filepath.Join(viewsDir, "v1")))

	r := Ref{Org: "acme", Rev: rev, Path: "web/x.csv"}

	kept, err := o.Pin(r, DefaultBudget)
	require.NoError(t, err)
	require.True(t, kept, "from the view, at once")

	u, err := o.Usage()
	require.NoError(t, err)
	assert.Equal(t, int64(len(body)), u.Live)
	assert.Equal(t, int64(len(body)), u.Pinned, "whole, though it is the view's own file")
	assert.Equal(t, int64(len(body)), u.Shared, "and said to be counted twice")
	assert.Equal(t, 2*int64(len(body)), u.Total())

	require.NoError(t, os.MkdirAll(filepath.Join(o.Dir, viewsDir, "v2"), 0o700))
	require.NoError(t, o.point(filepath.Join(viewsDir, "v2")))
	require.NoError(t, removeTree(view))

	u, err = o.Usage()
	require.NoError(t, err)
	assert.Zero(t, u.Live)
	assert.Equal(t, int64(len(body)), u.Pinned)
	assert.Zero(t, u.Shared)

	p, ok := o.Kept(r)
	require.True(t, ok)

	got, err := os.ReadFile(p)
	require.NoError(t, err)
	assert.Equal(t, body, got)
}
