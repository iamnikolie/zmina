package space

import (
	"context"
	"errors"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/org"
)

// acme is a declaration whose home is alpha: crew web runs on alpha, crew office on beta.
var acme = org.Declaration{V: 1, Name: "acme", Rev: 1, Home: "alpha",
	Crews: map[string]org.Crew{"web": {Nodes: []string{"alpha"}}, "office": {Nodes: []string{"beta"}}}}

// nodeSpace is the space of acme on one node, in a folder of its own that goes, read-only views and all, after the test.
func nodeSpace(t *testing.T) Org {
	t.Helper()

	dir := t.TempDir()
	t.Cleanup(func() { _ = removeTree(dir) })

	return Open(dir, "acme")
}

// asNode is home reached from another node: what a mesh session gives home is the caller's node and crew.
type asNode struct {
	home Home
	d    org.Declaration
	c    Caller
}

func (r asNode) Publish(ctx context.Context, e Entry, blob func(string) ([]byte, error)) (Outcome, error) {
	raw, err := e.Op.Encode()
	if err != nil {
		return Outcome{}, err
	}

	c := r.c
	c.Crew, c.Role = e.Meta.Crew, e.Meta.Role

	return r.home.Publish(ctx, r.d, r.d.Home, c, raw, blob)
}

func (r asNode) Head(ctx context.Context) (HeadInfo, error) {
	return r.home.Head(ctx, r.d, r.d.Home, r.c, "")
}

func (r asNode) Log(ctx context.Context, since string) ([]Revision, bool, error) {
	return r.home.Log(ctx, r.d, r.d.Home, r.c, since)
}

func (r asNode) Read(ctx context.Context, rev string, f File) ([]byte, error) {
	b, _, err := r.home.Read(ctx, r.d, r.d.Home, r.c, rev, f.SHA256, 0, MaxFile)

	return b, err
}

func publishOn(t *testing.T, o Org, a Author, op Operation, blobs map[string][]byte) {
	t.Helper()

	_, err := o.Publish(a, op, blobs, DefaultBudget)
	require.NoError(t, err)
}

// A file web's role publishes on alpha, the home, lands in a revision there; one refresh on beta gives it byte for byte, and
// beta's log says who published it (role, node, crew) and when.
func TestPublishedOnHomeIsOnTheOtherNodeAfterARefresh(t *testing.T) {
	ctx := context.Background()
	alpha, beta := nodeSpace(t), nodeSpace(t)
	home := alpha.Home()

	body := []byte("a,b\n1,2\n")
	op, blobs := put("web/analysis/x.csv", body)
	publishOn(t, alpha, Author{Crew: "web", Node: "alpha", Role: "analyst"}, op, blobs)

	s, err := alpha.Sync(ctx, Local{Home: home, Decl: fixed(acme), Here: "alpha", Crew: "web"})
	require.NoError(t, err)
	require.Len(t, s.Landed, 1)
	require.NoError(t, s.SendErr)
	assert.Empty(t, pending(t, alpha), "a publication that landed leaves the journal")

	got, err := os.ReadFile(filepath.Join(alpha.View(), "web", "analysis", "x.csv"))
	require.NoError(t, err)
	assert.Equal(t, body, got, "home's own copy holds it")

	s, err = beta.Sync(ctx, asNode{home: home, d: acme, c: Caller{Node: "beta", Crew: "office"}})
	require.NoError(t, err)
	assert.Empty(t, s.Landed)
	assert.Equal(t, 1, s.Fetched)

	got, err = os.ReadFile(filepath.Join(beta.View(), "web", "analysis", "x.csv"))
	require.NoError(t, err)
	assert.Equal(t, body, got, "beta's copy is byte-equal")

	fi, err := os.Stat(filepath.Join(beta.View(), "web", "analysis", "x.csv"))
	require.NoError(t, err)
	assert.Zero(t, fi.Mode().Perm()&0o222, "the copy is read-only")

	head, err := beta.Head()
	require.NoError(t, err)
	assert.Equal(t, s.Rev, head.Rev)

	log, err := beta.Log()
	require.NoError(t, err)
	require.Len(t, log, 1)
	assert.Equal(t, "analyst", log[0].Role)
	assert.Equal(t, "alpha", log[0].Node)
	assert.Equal(t, "web", log[0].Crew)
	assert.False(t, log[0].At.IsZero())
	assert.True(t, log[0].Touches("web/analysis"))

	files, err := beta.Files()
	require.NoError(t, err)
	assert.Equal(t, map[string]int64{"web/analysis/x.csv": int64(len(body))}, files, "the copy's files are read through its link")

	// A second refresh with nothing new reads nothing.
	s, err = beta.Sync(ctx, asNode{home: home, d: acme, c: Caller{Node: "beta", Crew: "office"}})
	require.NoError(t, err)
	assert.Zero(t, s.Fetched)
	assert.Zero(t, s.Revisions)
}

// homePublish hands op to home as caller, with its content at hand.
func homePublish(t *testing.T, home Home, c Caller, op Operation, blobs map[string][]byte) (Outcome, error) {
	t.Helper()

	raw, err := op.Encode()
	require.NoError(t, err)

	return home.Publish(context.Background(), acme, "alpha", c, raw, func(sum string) ([]byte, error) {
		if b, ok := blobs[sum]; ok {
			return b, nil
		}

		return nil, fs.ErrNotExist
	})
}

// Rights are home's, whatever a client checked: office's role publishing under web/ or anywhere under */tasks/ is refused,
// common/ takes it; a node the declaration does not bind to the crew is not served at all.
func TestHomeChecksRightsForEveryWrite(t *testing.T) {
	home := nodeSpace(t).Home()
	office := Caller{Node: "beta", Crew: "office", Role: "clerk"}
	body := []byte("note\n")

	for _, p := range []string{"web/x.txt", "office/tasks/beta/T-1.md", "common/tasks/x.txt", "web/tasks/alpha/T-1.md"} {
		op, blobs := put(p, body)

		out, err := homePublish(t, home, office, op, blobs)
		require.NoError(t, err, p)
		assert.Equal(t, Refused, out.Status, p)
		assert.NotEmpty(t, out.Reason, p)
	}

	op, blobs := put("common/x.txt", body)
	out, err := homePublish(t, home, office, op, blobs)
	require.NoError(t, err)
	assert.Equal(t, Landed, out.Status)

	op, blobs = put("office/y.txt", body)
	out, err = homePublish(t, home, office, op, blobs)
	require.NoError(t, err)
	assert.Equal(t, Landed, out.Status, "the crew's own shelf")

	for _, c := range []Caller{{Node: "gamma", Crew: "office"}, {Node: "alpha", Crew: "office"}, {Node: "beta", Crew: "other"}} {
		op, blobs = put("common/z.txt", body)
		_, err = homePublish(t, home, c, op, blobs)

		var admit *AdmitError
		require.True(t, errors.As(err, &admit), "%+v: %v", c, err)

		_, err = home.Head(context.Background(), acme, "alpha", c, "")
		require.True(t, errors.As(err, &admit), "reads are checked too: %+v", c)
	}

	_, err = home.Head(context.Background(), acme, "beta", office, "")
	require.Error(t, err, "a node that is not the declaration's home serves nothing")
}

// One op_id, one outcome: the same operation again gets it back, replayed; another under its id is refused. Content home
// does not hold is asked for and staged in checked chunks.
func TestHomeReplaysAndStages(t *testing.T) {
	ctx := context.Background()
	home := nodeSpace(t).Home()
	web := Caller{Node: "alpha", Crew: "web", Role: "dev"}
	body := []byte("0123456789")
	op, _ := put("web/a.txt", body)
	raw, err := op.Encode()
	require.NoError(t, err)

	out, err := home.Publish(ctx, acme, "alpha", web, raw, nil)
	require.NoError(t, err)
	require.Equal(t, Need, out.Status)
	require.Len(t, out.Need, 1)

	have, decided, err := home.Stage(acme, "alpha", web, op.OpID, Sum(body), 0, body[:4])
	require.NoError(t, err)
	assert.False(t, decided)
	assert.Equal(t, int64(4), have)

	have, _, err = home.Stage(acme, "alpha", web, op.OpID, Sum(body), 2, body[2:])
	require.NoError(t, err)
	assert.Equal(t, int64(4), have, "a chunk that does not start where home's copy ends is not written")

	have, _, err = home.Stage(acme, "alpha", web, op.OpID, Sum(body), 4, body[4:])
	require.NoError(t, err)
	assert.Equal(t, int64(len(body)), have)

	out, err = home.Publish(ctx, acme, "alpha", web, raw, nil)
	require.NoError(t, err)
	require.Equal(t, Landed, out.Status)

	again, err := home.Publish(ctx, acme, "alpha", web, raw, nil)
	require.NoError(t, err)
	assert.True(t, again.Replayed)
	assert.Equal(t, out.Rev, again.Rev)

	changed := op
	changed.Items = []Item{{Action: ActionPut, Path: "web/b.txt", SHA256: Sum(body), Size: int64(len(body))}}
	rawChanged, err := changed.Encode()
	require.NoError(t, err)

	other, err := home.Publish(ctx, acme, "alpha", web, rawChanged, nil)
	require.NoError(t, err)
	assert.Equal(t, Refused, other.Status)
	assert.Contains(t, other.Reason, op.OpID)

	_, decided, err = home.Stage(acme, "alpha", web, op.OpID, Sum(body), 0, body)
	require.NoError(t, err)
	assert.True(t, decided, "a publication decided needs nothing more")

	revs, more, err := home.Log(ctx, acme, "alpha", web, "")
	require.NoError(t, err)
	assert.False(t, more)
	require.Len(t, revs, 1)
	assert.Equal(t, out.Rev, revs[0].Rev)
	assert.Equal(t, "dev", revs[0].Role)
}

// fixed is a declaration that never changes while home serves.
func fixed(d org.Declaration) func() (org.Declaration, error) {
	return func() (org.Declaration, error) { return d, nil }
}

// Home on this node checks every publication against the declaration it holds when the publication reaches it: one the
// owner changes in the middle of a refresh, dropping a crew, stops that crew's next publication there; it waits.
func TestLocalHomeReadsTheDeclarationForEveryCall(t *testing.T) {
	ctx := context.Background()
	alpha := nodeSpace(t)

	both := org.Declaration{V: 1, Name: "acme", Rev: 1, Home: "alpha",
		Crews: map[string]org.Crew{"web": {Nodes: []string{"alpha"}}, "ops": {Nodes: []string{"alpha"}}}}
	dropped := both
	dropped.Rev = 2
	dropped.Crews = map[string]org.Crew{"web": {Nodes: []string{"alpha"}}}

	op, blobs := put("web/a.txt", []byte("a\n"))
	publishOn(t, alpha, Author{Crew: "web", Node: "alpha", Role: "dev"}, op, blobs)

	op, blobs = put("ops/b.txt", []byte("b\n"))
	publishOn(t, alpha, Author{Crew: "ops", Node: "alpha", Role: "sre"}, op, blobs)

	calls := 0
	decl := func() (org.Declaration, error) {
		calls++
		if calls == 1 {
			return both, nil
		}

		return dropped, nil
	}

	s, err := alpha.Sync(ctx, Local{Home: alpha.Home(), Decl: decl, Here: "alpha", Crew: "web"})
	require.NoError(t, err)
	require.Len(t, s.Landed, 1, "web's publication landed under rev 1")

	var admit *AdmitError
	require.True(t, errors.As(s.SendErr, &admit), "ops' publication meets rev 2, which dropped ops: %v", s.SendErr)
	assert.Equal(t, 1, s.Waiting)
	require.Len(t, pending(t, alpha), 1, "it waits in the journal")

	_, err = os.Stat(filepath.Join(alpha.View(), "ops", "b.txt"))
	assert.ErrorIs(t, err, fs.ErrNotExist, "it did not land")
	assert.Greater(t, calls, 2, "the reads of the refresh read the declaration again too")
}

// noise is n bytes that do not compress, the same each run.
func noise(seed uint64, n int) []byte {
	b := make([]byte, n)
	r := rand.NewChaCha8([32]byte{byte(seed)})
	_, _ = r.Read(b)

	return b
}

// Home admits a publication by the space as it would be after it lands: a new content is kept twice, in the live tree
// and in the history, so with 64 MiB a 20 MiB file lands (40 MiB after), a 15 MiB one more is refused (70 MiB would pass
// the usable 60.8 MiB), the space after stays within its usable part, and a rm, which grows nothing, is still taken.
func TestHomeQuotaCountsTheHistoryALandingAdds(t *testing.T) {
	ctx := context.Background()
	home := nodeSpace(t).Home()
	web := Caller{Node: "alpha", Crew: "web", Role: "dev"}

	d := acme
	d.SpaceMax = 64 << 20

	publish := func(op Operation, blobs map[string][]byte) Outcome {
		t.Helper()

		raw, err := op.Encode()
		require.NoError(t, err)

		out, err := home.Publish(ctx, d, "alpha", web, raw, func(sum string) ([]byte, error) { return blobs[sum], nil })
		require.NoError(t, err)

		return out
	}

	used := func() int64 {
		t.Helper()

		info, err := home.Head(ctx, d, "alpha", web, "")
		require.NoError(t, err)

		m, err := home.manifest(ctx, info.Rev)
		require.NoError(t, err)

		u, err := home.usage("", "alpha", m)
		require.NoError(t, err)

		return u.Total()
	}

	out := publish(put("web/big.bin", noise(1, 20<<20)))
	require.Equal(t, Landed, out.Status, out.Reason)
	assert.Greater(t, used(), int64(39<<20), "the live file and its history copy")

	out = publish(put("web/more.bin", noise(2, 15<<20)))
	require.Equal(t, Refused, out.Status)
	assert.Contains(t, out.Reason, "full")
	assert.LessOrEqual(t, used(), Usable(d.SpaceMax), "the space stays within its usable part")

	out = publish(Operation{V: Version, OpID: NewOpID(), Org: "acme", Items: []Item{{Action: ActionRm, Path: "web/big.bin"}}}, nil)
	assert.Equal(t, Landed, out.Status, "a rm grows nothing: %s", out.Reason)
}

// Home holds room for a publication's whole upload when it tells it Need, so publications told Need together, whose
// uploads then interleave chunk by chunk, never stage past the usable part of the budget: those that would are refused
// before they upload anything, saying so, and the uploads of the others all go in.
func TestHomeHoldsRoomForTheUploadsItWaitsFor(t *testing.T) {
	ctx := context.Background()
	home := nodeSpace(t).Home()
	office := Caller{Node: "beta", Crew: "office", Role: "analyst"}

	d := acme
	d.SpaceMax = 64 << 20

	type upload struct {
		op   Operation
		raw  []byte
		body []byte
		have int64
	}

	var told []*upload

	refused := 0

	for i := range 7 {
		body := noise(uint64(10+i), 10<<20)
		op, _ := put("office/f"+itoa(int64(i))+".bin", body)
		raw, err := op.Encode()
		require.NoError(t, err)

		out, err := home.Publish(ctx, d, "alpha", office, raw, nil)
		require.NoError(t, err)

		if out.Status == Refused {
			refused++

			assert.Contains(t, out.Reason, "space acme")
			_, err := os.Stat(home.incoming(office.Node, op.OpID))
			assert.ErrorIs(t, err, fs.ErrNotExist, "a publication refused holds nothing in staging")

			continue
		}

		require.Equal(t, Need, out.Status, out.Reason)

		told = append(told, &upload{op: op, raw: raw, body: body})
	}

	require.GreaterOrEqual(t, len(told), 2, "several publications wait for their content at once")
	require.Positive(t, refused, "seven of 10 MiB (each 20 MiB once landed) do not fit 64 MiB")

	staged := func() int64 {
		t.Helper()

		n, err := dirSize(filepath.Join(home.Dir, "incoming"))
		require.NoError(t, err)

		return n
	}

	for left := len(told); left > 0; {
		left = 0

		for _, u := range told {
			if u.have == int64(len(u.body)) {
				continue
			}

			end := min(int64(len(u.body)), u.have+StageMax)

			have, decided, err := home.Stage(d, "alpha", office, u.op.OpID, Sum(u.body), u.have, u.body[u.have:end])
			require.NoError(t, err)
			require.False(t, decided)
			require.Equal(t, end, have)

			u.have = have
			if have < int64(len(u.body)) {
				left++
			}

			require.LessOrEqual(t, staged(), Usable(d.SpaceMax), "uploads waiting never pass the usable part of the budget")
		}
	}

	out, err := home.Publish(ctx, d, "alpha", office, told[0].raw, nil)
	require.NoError(t, err)
	assert.Equal(t, Landed, out.Status, out.Reason)
}

// A publication that grows nothing once landed may still stage its upload into the part kept for metadata, but no
// further: one whose upload would pass the whole budget beside the uploads waiting is refused before it uploads.
func TestHomeHoldsAnUploadThatGrowsNothingToTheBudget(t *testing.T) {
	ctx := context.Background()
	home := nodeSpace(t).Home()
	web := Caller{Node: "alpha", Crew: "web", Role: "dev"}
	office := Caller{Node: "beta", Crew: "office", Role: "analyst"}

	d := acme
	d.SpaceMax = 64 << 20

	publish := func(c Caller, op Operation, blobs map[string][]byte) Outcome {
		t.Helper()

		raw, err := op.Encode()
		require.NoError(t, err)

		out, err := home.Publish(ctx, d, "alpha", c, raw, func(sum string) ([]byte, error) {
			if b, ok := blobs[sum]; ok {
				return b, nil
			}

			return nil, fs.ErrNotExist
		})
		require.NoError(t, err)

		return out
	}

	big := noise(1, 20<<20)
	first, blobs := put("web/a.bin", big)
	out := publish(web, first, blobs)
	require.Equal(t, Landed, out.Status, out.Reason)

	op, _ := put("office/x.bin", noise(2, 8<<20))
	out = publish(office, op, nil)
	require.Equal(t, Need, out.Status, out.Reason)

	// The same content again over the same path: landing it grows nothing, but its 20 MiB upload does not fit beside
	// the space (about 40 MiB) and the 8 MiB upload waiting, even in the whole 64 MiB.
	same, _ := put("web/a.bin", big)
	out = publish(web, same, nil)
	require.Equal(t, Refused, out.Status)
	assert.Contains(t, out.Reason, "no room to take")
	assert.Contains(t, out.Reason, "uploads waiting")
}

// A head named by its revision is that one, whatever landed since: a client reading a head in pages reads one head. A
// revision the history does not hold on the way to the head is not served.
func TestHomeHeadByRevision(t *testing.T) {
	ctx := context.Background()
	home := nodeSpace(t).Home()
	web := Caller{Node: "alpha", Crew: "web", Role: "dev"}

	op, blobs := put("web/a.txt", []byte("a\n"))
	out, err := homePublish(t, home, web, op, blobs)
	require.NoError(t, err)
	require.Equal(t, Landed, out.Status)

	first := out.Rev

	op, blobs = put("web/b.txt", []byte("b\n"))
	out, err = homePublish(t, home, web, op, blobs)
	require.NoError(t, err)
	require.Equal(t, Landed, out.Status)

	now, err := home.Head(ctx, acme, "alpha", web, "")
	require.NoError(t, err)
	assert.Equal(t, out.Rev, now.Rev)
	assert.Len(t, now.Files, 2)

	then, err := home.Head(ctx, acme, "alpha", web, first)
	require.NoError(t, err)
	assert.Equal(t, first, then.Rev)
	require.Len(t, then.Files, 1)
	assert.Equal(t, "web/a.txt", then.Files[0].Path)

	_, err = home.Head(ctx, acme, "alpha", web, strings.Repeat("0", 40))
	require.Error(t, err, "a revision the history does not hold")

	_, err = home.Head(ctx, acme, "alpha", web, "HEAD~1")
	require.Error(t, err, "nothing but a revision is passed on")
}
