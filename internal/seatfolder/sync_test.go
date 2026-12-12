package seatfolder

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/org"
	"github.com/iamnikolie/zmina/internal/space"
)

func TestMain(m *testing.M) {
	fsx.NoSync = true

	os.Exit(m.Run())
}

// acme binds crew office to alpha, its home, and to beta: the role analyst is placed on both.
var acme = org.Declaration{V: 1, Name: "acme", Rev: 1, Home: "alpha", Crews: map[string]org.Crew{"office": {Nodes: []string{"alpha", "beta"}}}}

func fixed() (org.Declaration, error) { return acme, nil }

// overMesh is home reached from beta: the caller's node and crew are what a session proves.
type overMesh struct{ home space.Home }

func (r overMesh) Publish(ctx context.Context, e space.Entry, blob func(string) ([]byte, error)) (space.Outcome, error) {
	raw, err := e.Op.Encode()
	if err != nil {
		return space.Outcome{}, err
	}

	return r.home.Publish(ctx, acme, "alpha", space.Caller{Node: "beta", Crew: e.Meta.Crew, Role: e.Meta.Role}, raw, blob)
}

func (r overMesh) Head(ctx context.Context) (space.HeadInfo, error) {
	return r.home.Head(ctx, acme, "alpha", space.Caller{Node: "beta", Crew: "office"}, "")
}

func (r overMesh) Log(ctx context.Context, since string) ([]space.Revision, bool, error) {
	return r.home.Log(ctx, acme, "alpha", space.Caller{Node: "beta", Crew: "office"}, since)
}

func (r overMesh) Read(ctx context.Context, rev string, f space.File) ([]byte, error) {
	b, _, err := r.home.Read(ctx, acme, "alpha", space.Caller{Node: "beta", Crew: "office"}, rev, f.SHA256, 0, space.MaxFile)

	return b, err
}

// node is the role analyst of crew office on one node: the node's copy of the space, its folder and its sync state.
type node struct {
	name   string
	sp     space.Org
	folder string
	state  string
	remote space.Remote
}

type world struct {
	t           *testing.T
	alpha, beta *node
	limit       Limit
	max         int64
	skip        []string
}

// newWorld is a world whose folder each node seeded while it was empty: the beats sync it.
func newWorld(t *testing.T) *world {
	t.Helper()

	w := newBareWorld(t)
	w.seed(w.alpha)
	w.seed(w.beta)

	return w
}

// newBareWorld is a world that has just been given the folder: neither node seeded it.
func newBareWorld(t *testing.T) *world {
	t.Helper()

	mk := func(name string) *node {
		dir := t.TempDir()
		t.Cleanup(func() {
			_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
				if err == nil && d.IsDir() {
					_ = os.Chmod(p, 0o700)
				}

				return nil
			})
		})

		folder := filepath.Join(dir, "work", "analyst")
		require.NoError(t, os.MkdirAll(folder, 0o755))

		return &node{name: name, sp: space.Open(filepath.Join(dir, "orgs"), "acme"), folder: folder,
			state: filepath.Join(dir, "crew", "seat-folder", "analyst.json")}
	}

	w := &world{t: t, alpha: mk("alpha"), beta: mk("beta")}
	w.alpha.remote = space.Local{Home: w.alpha.sp.Home(), Decl: fixed, Here: "alpha", Crew: "office"}
	w.beta.remote = overMesh{home: w.alpha.sp.Home()}

	return w
}

func (w *world) cfg(n *node) Config {
	return Config{Space: n.sp, Author: space.Author{Crew: "office", Node: n.name, Role: "analyst"}, Folder: n.folder, State: n.state,
		Lock: n.state + ".lock", Budget: space.DefaultBudget, Max: w.max, Skip: w.skip, Limit: w.limit}
}

// refresh is the space's refresh on the node: what waits goes to home, the copy comes from it.
func (w *world) refresh(n *node) {
	w.t.Helper()

	s, err := n.sp.Sync(context.Background(), n.remote)
	require.NoError(w.t, err)
	require.NoError(w.t, s.SendErr)
}

// sync is the seat folder's sync on the node.
func (w *world) sync(n *node) Report {
	w.t.Helper()

	rep, err := Sync(w.cfg(n))
	require.NoError(w.t, err)

	return rep
}

// seed is zmina seat folder seed on the node.
func (w *world) seed(n *node) Report {
	w.t.Helper()

	cfg := w.cfg(n)
	cfg.Seed, cfg.Limit = true, Limit{}

	rep, err := Sync(cfg)
	require.NoError(w.t, err)

	return rep
}

// beat is a node's beat: the refresh, then the folder's sync.
func (w *world) beat(n *node) Report {
	w.t.Helper()
	w.refresh(n)

	return w.sync(n)
}

// settle runs beats on both nodes until neither has anything to do.
func (w *world) settle() {
	w.t.Helper()

	for range 8 {
		a, b := w.beat(w.alpha), w.beat(w.beta)
		if quiet(a) && quiet(b) {
			return
		}
	}

	w.t.Fatal("the folders did not settle in 8 rounds")
}

func quiet(r Report) bool {
	return len(r.Queued)+len(r.Wrote)+len(r.Deleted)+len(r.Conflicts)+r.Waiting+r.Landed+r.Deferred == 0
}

func write(t *testing.T, n *node, rel, body string) {
	t.Helper()

	p := filepath.Join(n.folder, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
	require.NoError(t, os.WriteFile(p, []byte(body), 0o644))
	// A second write within the clock's tick is another time all the same.
	later := time.Now().Add(time.Duration(len(body)+1) * time.Millisecond)
	require.NoError(t, os.Chtimes(p, later, later))
}

func read(t *testing.T, n *node, rel string) string {
	t.Helper()

	b, err := os.ReadFile(filepath.Join(n.folder, filepath.FromSlash(rel)))
	require.NoError(t, err, rel)

	return string(b)
}

func exists(n *node, rel string) bool {
	_, err := os.Lstat(filepath.Join(n.folder, filepath.FromSlash(rel)))

	return err == nil
}

// files are the names in the folder, relative to it.
func files(t *testing.T, n *node) []string {
	t.Helper()

	var out []string

	require.NoError(t, filepath.WalkDir(n.folder, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}

		rel, _ := filepath.Rel(n.folder, p)
		out = append(out, filepath.ToSlash(rel))

		return nil
	}))

	return out
}

// puts is how many revisions of the space put rel.
func puts(t *testing.T, n *node, rel string) int {
	t.Helper()

	revs, err := n.sp.Log()
	require.NoError(t, err)

	k := 0

	for _, r := range revs {
		for _, it := range r.Items {
			if it.Path == "office/seats/analyst/"+rel && it.Action == space.ActionPut {
				k++
			}
		}
	}

	return k
}

func state(t *testing.T, n *node) State {
	t.Helper()

	st, err := ReadState(n.state)
	require.NoError(t, err)

	return st
}

// A file written in the folder on alpha is in beta's folder after the beats, byte for byte, 0644 as the folder is; both agree
// on it at the same revision.
func TestAFileWrittenOnAlphaReachesBeta(t *testing.T) {
	w := newWorld(t)
	write(t, w.alpha, "notes/plan.md", "# plan\n")

	rep := w.sync(w.alpha)
	assert.Equal(t, []Change{{Path: "notes/plan.md", Action: space.ActionPut, Size: 7}}, rep.Queued)

	w.settle()

	assert.Equal(t, "# plan\n", read(t, w.beta, "notes/plan.md"))

	fi, err := os.Stat(filepath.Join(w.beta.folder, "notes", "plan.md"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o644), fi.Mode().Perm())

	a, b := state(t, w.alpha), state(t, w.beta)
	assert.Equal(t, a.Agreed, b.Agreed)
	assert.Equal(t, space.Sum([]byte("# plan\n")), a.Agreed["notes/plan.md"])
	assert.NotEmpty(t, a.Rev)
	assert.Equal(t, 1, puts(t, w.alpha, "notes/plan.md"))

	// And back: beta's edit reaches alpha.
	write(t, w.beta, "notes/plan.md", "# plan v2\n")
	w.settle()
	assert.Equal(t, "# plan v2\n", read(t, w.alpha, "notes/plan.md"))
}

// A file removed on one node goes from the other once both agreed on it; a file the other changed meanwhile would stay.
func TestARemovalReachesTheOtherNode(t *testing.T) {
	w := newWorld(t)
	write(t, w.alpha, "a.txt", "a\n")
	write(t, w.alpha, "b.txt", "b\n")
	w.settle()
	require.True(t, exists(w.beta, "a.txt"))

	require.NoError(t, os.Remove(filepath.Join(w.alpha.folder, "a.txt")))
	rep := w.sync(w.alpha)
	assert.Equal(t, []Change{{Path: "a.txt", Action: space.ActionRm}}, rep.Queued)

	w.settle()

	assert.False(t, exists(w.beta, "a.txt"))
	assert.True(t, exists(w.beta, "b.txt"))
	assert.NotContains(t, state(t, w.beta).Agreed, "a.txt")
}

// The space removed a file this node changed: the change is kept and published again.
func TestAnEditHereOutlivesARemovalThere(t *testing.T) {
	w := newWorld(t)
	write(t, w.alpha, "a.txt", "a\n")
	w.settle()

	require.NoError(t, os.Remove(filepath.Join(w.alpha.folder, "a.txt")))
	write(t, w.beta, "a.txt", "a, edited on beta\n")

	w.sync(w.alpha)
	w.sync(w.beta)
	w.settle()

	assert.Equal(t, "a, edited on beta\n", read(t, w.alpha, "a.txt"))
	assert.Equal(t, "a, edited on beta\n", read(t, w.beta, "a.txt"))
}

// Both nodes change one file at once: nothing is lost, and no version a node saw land is replaced. Home keeps the second
// publication as its conflict copy; the path keeps alpha's, which landed first, on both nodes; beta, whose publication came second,
// keeps its own beside it as notes.conflict-beta-<time>.md and says so; alpha's file is never touched.
func TestAConcurrentEditKeepsBoth(t *testing.T) {
	w := newWorld(t)
	write(t, w.alpha, "notes.md", "v1\n")
	w.settle()

	write(t, w.alpha, "notes.md", "alpha's v2\n")
	write(t, w.beta, "notes.md", "beta's v2\n")

	// Both queue against the same base; alpha's lands first.
	w.sync(w.alpha)
	w.sync(w.beta)
	w.refresh(w.alpha)
	w.refresh(w.beta)

	view, err := w.beta.sp.Files()
	require.NoError(t, err)

	var homeCopy string

	for p := range view {
		if strings.HasPrefix(p, "office/seats/analyst/notes.md.conflict-") {
			homeCopy = p
		}
	}

	require.NotEmpty(t, homeCopy, "home keeps beta's version as its conflict copy")

	rep := w.sync(w.beta)
	require.Len(t, rep.Conflicts, 1)
	c := rep.Conflicts[0]
	assert.Equal(t, "notes.md", c.Path)
	assert.Equal(t, "beta", c.From)
	assert.Equal(t, "alpha", c.Over)
	assert.Regexp(t, `^notes\.conflict-beta-\d{8}-\d{6}\.md$`, c.Copy)
	assert.Equal(t, "alpha's v2\n", read(t, w.beta, "notes.md"))
	assert.Equal(t, "beta's v2\n", read(t, w.beta, c.Copy))
	assert.Empty(t, rep.Queued, "the copy is never published, nor beta's version over alpha's")

	w.settle()

	assert.Equal(t, "alpha's v2\n", read(t, w.alpha, "notes.md"))
	assert.Equal(t, "alpha's v2\n", read(t, w.beta, "notes.md"))
	assert.Equal(t, "beta's v2\n", read(t, w.beta, c.Copy), "beta's version is kept")
	assert.Equal(t, []string{"notes.md"}, files(t, w.alpha), "alpha, whose edit landed first, keeps it untouched")
	assert.Equal(t, 2, puts(t, w.alpha, "notes.md"), "notes.md was put twice: v1 and alpha's, never beta's over it")

	view, err = w.beta.sp.Files()
	require.NoError(t, err)
	assert.Contains(t, view, homeCopy, "home's copy holds a version no path holds: it stays")

	// The same sync again writes no second copy.
	assert.Empty(t, w.sync(w.beta).Conflicts)
	assert.Len(t, state(t, w.beta).Conflicts, 1)
}

// Both change one file and beta sees alpha's before it publishes: the conflict is settled here, with no copy at home; the
// version that landed first keeps the path.
func TestAConflictSeenBeforePublishingIsSettledHere(t *testing.T) {
	w := newWorld(t)
	write(t, w.alpha, "x.csv", "1\n")
	w.settle()

	write(t, w.alpha, "x.csv", "2 alpha\n")
	w.beat(w.alpha)
	w.beat(w.alpha)

	write(t, w.beta, "x.csv", "2 beta\n")
	rep := w.beat(w.beta)
	require.Len(t, rep.Conflicts, 1)
	assert.Empty(t, rep.Queued)

	w.settle()
	assert.Equal(t, "2 alpha\n", read(t, w.alpha, "x.csv"))
	assert.Equal(t, "2 alpha\n", read(t, w.beta, "x.csv"))
	assert.Equal(t, "2 beta\n", read(t, w.beta, rep.Conflicts[0].Copy))
	assert.Equal(t, []string{"x.csv"}, files(t, w.alpha))
}

// A file the scan finds a secret in stays in the folder, unpublished: the sync says so once, keeps it held with the rule, and
// does not try it again until it changes; cleaned, it goes.
func TestARefusedSecretStaysHereAndIsSaidOnce(t *testing.T) {
	w := newWorld(t)
	write(t, w.alpha, "id.txt", "-----BEGIN "+"OPENSSH PRIVATE KEY-----\nb3Blbn\n")
	write(t, w.alpha, "ok.txt", "fine\n")

	rep := w.sync(w.alpha)
	assert.Equal(t, []Change{{Path: "ok.txt", Action: space.ActionPut, Size: 5}}, rep.Queued)
	require.Len(t, rep.Held, 1)
	assert.Equal(t, "id.txt", rep.Held[0].Path)
	assert.Equal(t, KindRefused, rep.Held[0].Kind)
	assert.Contains(t, rep.Held[0].Why, "private key")
	assert.NotContains(t, rep.Held[0].Why, "b3Blbn")

	again := w.beat(w.alpha)
	assert.Empty(t, again.Held, "said once")
	assert.Equal(t, []string{"id.txt"}, state(t, w.alpha).HeldOf(KindRefused))

	w.settle()
	assert.False(t, exists(w.beta, "id.txt"))
	assert.True(t, exists(w.alpha, "id.txt"), "the file stays where it is")

	write(t, w.alpha, "id.txt", "no key here any more\n")
	w.settle()
	assert.Equal(t, "no key here any more\n", read(t, w.beta, "id.txt"))
	assert.Empty(t, state(t, w.alpha).Held)
}

// A sync cut short after the file waited in the state but before the journal took it finds the publication nowhere and makes
// it again; one cut short after it landed, before the state said so, finds it landed. Either way the file is put once.
func TestASyncCutShortPublishesOnce(t *testing.T) {
	t.Run("before the journal took it", func(t *testing.T) {
		w := newWorld(t)
		write(t, w.alpha, "a.txt", "a\n")
		w.sync(w.alpha)

		pending, err := w.alpha.sp.Journal().List()
		require.NoError(t, err)
		require.Len(t, pending, 1)
		// The journal never took it.
		require.NoError(t, w.alpha.sp.Journal().Remove(pending[0].Op.OpID))

		w.settle()
		assert.Equal(t, "a\n", read(t, w.beta, "a.txt"))
		assert.Equal(t, 1, puts(t, w.alpha, "a.txt"))
	})

	t.Run("after it landed", func(t *testing.T) {
		w := newWorld(t)
		write(t, w.alpha, "a.txt", "a\n")
		w.sync(w.alpha)

		queued, err := os.ReadFile(w.alpha.state)
		require.NoError(t, err)

		w.beat(w.alpha) // lands it, and the sync says so in its state
		// The state as it was before the sync that saw it land.
		require.NoError(t, os.WriteFile(w.alpha.state, queued, 0o600))

		rep := w.sync(w.alpha)
		assert.Equal(t, 1, rep.Landed)
		assert.Empty(t, rep.Queued)

		w.settle()
		assert.Equal(t, 1, puts(t, w.alpha, "a.txt"))
		assert.Equal(t, "a\n", read(t, w.beta, "a.txt"))
	})

	t.Run("with the state lost", func(t *testing.T) {
		w := newWorld(t)
		write(t, w.alpha, "a.txt", "a\n")
		w.settle()
		require.NoError(t, os.Remove(w.alpha.state))
		require.NoError(t, os.Remove(w.beta.state))

		// A node that lost its state waits for a seed, as one never seeded does.
		_, err := Sync(w.cfg(w.alpha))
		require.ErrorIs(t, err, ErrSeedFirst)

		w.seed(w.alpha)
		w.seed(w.beta)
		w.settle()
		assert.Equal(t, 1, puts(t, w.alpha, "a.txt"))
		assert.Equal(t, state(t, w.alpha).Agreed, state(t, w.beta).Agreed)
	})

	t.Run("after a pull, before the state", func(t *testing.T) {
		w := newWorld(t)
		write(t, w.alpha, "a.txt", "a\n")
		w.beat(w.alpha)
		w.beat(w.alpha)
		w.refresh(w.beta)

		before, err := os.ReadFile(w.beta.state)
		if err != nil {
			before = nil
		}

		w.sync(w.beta) // writes a.txt here

		if before == nil {
			require.NoError(t, os.Remove(w.beta.state))
		} else {
			require.NoError(t, os.WriteFile(w.beta.state, before, 0o600))
		}

		rep := w.sync(w.beta)
		assert.Empty(t, rep.Wrote)
		assert.Empty(t, rep.Queued)
		assert.Empty(t, rep.Conflicts)
		assert.Equal(t, []string{"a.txt"}, files(t, w.beta))
	})
}

// Dotfiles, dot folders, conflict copies and links (to a file or a folder, inside or out) are never carried, nor followed.
func TestDotfilesAndLinksAreSkipped(t *testing.T) {
	w := newWorld(t)
	outside := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("out\n"), 0o644))

	write(t, w.alpha, ".env", "X=1\n")
	write(t, w.alpha, ".git/config", "[core]\n")
	write(t, w.alpha, "a.conflict-beta-20260101-000000.txt", "old\n")
	write(t, w.alpha, "real.txt", "real\n")
	require.NoError(t, os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(w.alpha.folder, "link.txt")))
	require.NoError(t, os.Symlink(outside, filepath.Join(w.alpha.folder, "linked")))

	rep := w.sync(w.alpha)
	assert.Equal(t, []Change{{Path: "real.txt", Action: space.ActionPut, Size: 5}}, rep.Queued)
	assert.Empty(t, rep.Held)

	w.settle()
	assert.Equal(t, []string{"real.txt"}, files(t, w.beta))
}

// A folder that is a link is not synced: the sync follows no link.
func TestAFolderThatIsALinkIsRefused(t *testing.T) {
	w := newWorld(t)
	require.NoError(t, os.Remove(w.alpha.folder))
	require.NoError(t, os.Symlink(t.TempDir(), w.alpha.folder))

	_, err := Sync(w.cfg(w.alpha))
	require.ErrorContains(t, err, "symbolic link")
	assert.Contains(t, state(t, w.alpha).Err, "symbolic link")
}

// One sync does at most its bound; the rest goes at the next ones, none twice.
func TestASyncIsBounded(t *testing.T) {
	w := newWorld(t)
	w.limit = Limit{Files: 2, Bytes: 1 << 20}

	for _, n := range []string{"a", "b", "c", "d", "e"} {
		write(t, w.alpha, n+".txt", n+"\n")
	}

	rep := w.sync(w.alpha)
	assert.Len(t, rep.Queued, 2)
	assert.Equal(t, 3, rep.Deferred)
	assert.Equal(t, 3, state(t, w.alpha).Deferred)

	w.settle()
	assert.Len(t, files(t, w.beta), 5)

	for _, n := range []string{"a", "b", "c", "d", "e"} {
		assert.Equal(t, 1, puts(t, w.alpha, n+".txt"))
	}

	// Bytes bound the reading too: a file read past them waits.
	w.limit = Limit{Files: 100, Bytes: 4}
	write(t, w.alpha, "big.txt", "more than four\n")
	rep = w.sync(w.alpha)
	assert.Empty(t, rep.Queued)
	assert.Equal(t, 1, rep.Deferred)
}

// What the folder does not carry by design — folder_skip, a file over the space's limit, an archive — stays here, listed once,
// never an error; the shelf's cap holds a file that would pass it, said once.
func TestWhatTheFolderDoesNotCarryStaysHere(t *testing.T) {
	w := newWorld(t)
	w.skip = []string{"products/*/data/**", "*.tmp"}

	write(t, w.alpha, "products/p1/data/raw.csv", "1,2\n")
	write(t, w.alpha, "products/p1/report.md", "# r\n")
	write(t, w.alpha, "scratch.tmp", "x\n")
	write(t, w.alpha, "bundle.zip", "not really a zip\n")
	write(t, w.alpha, "blob.bin", "PK\x03\x04 zipped\n")

	big, err := os.Create(filepath.Join(w.alpha.folder, "big.csv"))
	require.NoError(t, err)
	require.NoError(t, big.Truncate(space.MaxFile+1))
	require.NoError(t, big.Close())

	rep := w.sync(w.alpha)
	assert.Equal(t, []Change{{Path: "products/p1/report.md", Action: space.ActionPut, Size: 4}}, rep.Queued)
	assert.Empty(t, rep.Err)

	st := state(t, w.alpha)
	assert.Equal(t, []string{"big.csv", "blob.bin", "bundle.zip", "products/p1/data/", "scratch.tmp"}, st.HeldOf(KindNotCarried))
	assert.Empty(t, st.HeldOf(KindRefused))
	assert.Contains(t, st.Held["big.csv"].Why, "too big")
	assert.Contains(t, st.Held["bundle.zip"].Why, "archive")
	assert.Contains(t, st.Held["products/p1/data/"].Why, "folder_skip products/*/data/**")

	said := map[string]bool{}
	for _, h := range rep.Held {
		said[h.Path] = true
	}

	assert.Equal(t, map[string]bool{"big.csv": true, "blob.bin": true, "bundle.zip": true}, said, "folder_skip is the owner's: not said")
	assert.Empty(t, w.beat(w.alpha).Held, "said once")

	w.settle()
	assert.Equal(t, []string{"products/p1/report.md"}, files(t, w.beta))
}

// A file that would take the shelf past folder_max is not published; it stays here, said once, and goes once there is room.
func TestTheShelfCapHoldsAFile(t *testing.T) {
	w := newWorld(t)
	w.max = 10

	write(t, w.alpha, "a.txt", "123456\n")
	write(t, w.alpha, "b.txt", "abcdef\n")

	rep := w.sync(w.alpha)
	assert.Len(t, rep.Queued, 1)
	require.Len(t, rep.Held, 1)
	assert.Equal(t, KindFull, rep.Held[0].Kind)
	assert.Contains(t, rep.Held[0].Why, "folder_max")

	assert.Empty(t, w.beat(w.alpha).Held, "said once")

	require.NoError(t, os.Remove(filepath.Join(w.alpha.folder, "a.txt")))
	w.settle()
	assert.Equal(t, []string{"b.txt"}, files(t, w.beta))
	assert.Empty(t, state(t, w.alpha).Held)
}

// A dry sync says what it would publish and what the scan would refuse, and writes nothing: no journal, no state, no file.
func TestADrySyncWritesNothing(t *testing.T) {
	w := newBareWorld(t)
	write(t, w.alpha, "a.txt", "a\n")
	write(t, w.alpha, "id.txt", "-----BEGIN "+"RSA PRIVATE KEY-----\nMIIE\n")

	cfg := w.cfg(w.alpha)
	cfg.Dry, cfg.Seed = true, true

	rep, err := Sync(cfg)
	require.NoError(t, err)
	assert.Equal(t, []Change{{Path: "a.txt", Action: space.ActionPut, Size: 2}}, rep.Queued)
	require.Len(t, rep.Held, 1)
	assert.Equal(t, "id.txt", rep.Held[0].Path)

	pending, err := w.alpha.sp.Journal().List()
	require.NoError(t, err)
	assert.Empty(t, pending)

	_, err = os.Stat(w.alpha.state)
	assert.True(t, os.IsNotExist(err))
}

// A second node with files of its own: it takes what it lacks, publishes what the space lacks, and a path both hold with other
// content keeps the first node's, the second's own beside it there.
func TestTheSecondNodeMergesWithTheFirst(t *testing.T) {
	w := newWorld(t)
	write(t, w.alpha, "a.txt", "alpha a\n")
	write(t, w.alpha, "same.txt", "same\n")
	write(t, w.alpha, "both.txt", "alpha's\n")
	w.beat(w.alpha)
	w.beat(w.alpha)

	write(t, w.beta, "b.txt", "beta b\n")
	write(t, w.beta, "same.txt", "same\n")
	write(t, w.beta, "both.txt", "beta's\n")

	w.settle()

	for _, n := range []*node{w.alpha, w.beta} {
		assert.Equal(t, "alpha a\n", read(t, n, "a.txt"))
		assert.Equal(t, "beta b\n", read(t, n, "b.txt"))
		assert.Equal(t, "same\n", read(t, n, "same.txt"))
		assert.Equal(t, "alpha's\n", read(t, n, "both.txt"))
	}

	conflicts := state(t, w.beta).Conflicts
	require.Len(t, conflicts, 1)
	assert.Equal(t, "beta's\n", read(t, w.beta, conflicts[0].Copy))
	assert.Equal(t, 1, puts(t, w.alpha, "same.txt"))
}

func TestMatch(t *testing.T) {
	for _, c := range []struct {
		g, p string
		ok   bool
	}{
		{"products/*/data/**", "products/p1/data/x.csv", true},
		{"products/*/data/**", "products/p1/data", true},
		{"products/*/data/**", "products/p1/data/a/b/c", true},
		{"products/*/data/**", "products/data/x", false},
		{"**/*.csv", "x.csv", true},
		{"**/*.csv", "a/b/x.csv", true},
		{"*.csv", "a/x.csv", false},
		{"data", "data", true},
	} {
		assert.Equal(t, c.ok, Match(c.g, c.p), "%s ~ %s", c.g, c.p)
	}
}
