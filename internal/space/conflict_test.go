package space

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var officeDev = Author{Crew: "office", Node: "beta", Role: "dev"}

// twoNodes is acme on alpha, its home (crew web), and on beta (crew office), each with a copy of its own.
type twoNodes struct {
	t           *testing.T
	alpha, beta Org
}

func newTwoNodes(t *testing.T) twoNodes {
	t.Helper()

	return twoNodes{t: t, alpha: nodeSpace(t), beta: nodeSpace(t)}
}

func (n twoNodes) home() Home { return n.alpha.Home() }

func (n twoNodes) betaRemote() asNode {
	return asNode{home: n.home(), d: acme, c: Caller{Node: "beta", Crew: "office"}}
}

func (n twoNodes) syncAlpha() Synced {
	n.t.Helper()

	s, err := n.alpha.Sync(context.Background(), Local{Home: n.home(), Decl: fixed(acme), Here: "alpha", Crew: "web"})
	require.NoError(n.t, err)
	require.NoError(n.t, s.SendErr)

	return s
}

func (n twoNodes) syncBeta() Synced {
	n.t.Helper()

	s, err := n.beta.Sync(context.Background(), n.betaRemote())
	require.NoError(n.t, err)
	require.NoError(n.t, s.SendErr)

	return s
}

// on publishes op on o as a and returns it as journaled, its base the copy's revision.
func on(t *testing.T, o Org, a Author, op Operation, blobs map[string][]byte) Operation {
	t.Helper()

	pub, err := o.Publish(a, op, blobs, DefaultBudget)
	require.NoError(t, err)

	return pub.Entry.Op
}

func putText(p, body string) (Operation, map[string][]byte) { return put(p, []byte(body)) }

func rmOp(p string) Operation {
	return Operation{V: Version, OpID: NewOpID(), Org: "acme", Items: []Item{{Action: ActionRm, Path: p}}}
}

func mvOp(from, to string) Operation {
	return Operation{V: Version, OpID: NewOpID(), Org: "acme", Items: []Item{{Action: ActionMv, From: from, Path: to}}}
}

func viewText(t *testing.T, o Org, p string) string {
	t.Helper()

	b, err := os.ReadFile(filepath.Join(o.View(), filepath.FromSlash(p)))
	require.NoError(t, err, p)

	return string(b)
}

func inView(o Org, p string) bool {
	_, err := os.Stat(filepath.Join(o.View(), filepath.FromSlash(p)))

	return err == nil
}

// alphaPuts publishes body at p on alpha, the home, and lands it.
func (n twoNodes) alphaPuts(p, body string) {
	op, blobs := putText(p, body)
	on(n.t, n.alpha, webDev, op, blobs)
	n.syncAlpha()
}

// Two publications made on beta against the same old copy, each putting a path alpha changed meanwhile, land as two
// conflict copies, one per operation; the path keeps alpha's content, and the log and the outcome say so. The same
// operation again gets the same outcome back.
func TestRepeatedConflictsOnOneNodeGiveDistinctCopies(t *testing.T) {
	n := newTwoNodes(t)

	n.alphaPuts("common/a.csv", "v1")
	n.syncBeta()
	n.alphaPuts("common/a.csv", "v2")

	op1, b1 := putText("common/a.csv", "b1")
	op2, b2 := putText("common/a.csv", "b2")
	op1 = on(t, n.beta, officeDev, op1, b1)
	op2 = on(t, n.beta, officeDev, op2, b2)

	s := n.syncBeta()
	require.Len(t, s.Landed, 2)
	assert.Empty(t, s.Refused)
	assert.Empty(t, pending(t, n.beta))

	copies := map[string]bool{}

	for i, op := range []Operation{op1, op2} {
		out := s.Landed[i]
		require.Len(t, out.Conflicts, 1, "operation %d", i+1)

		c := out.Conflicts[0]
		assert.Equal(t, KeptCopy, c.Kept)
		assert.Equal(t, "common/a.csv", c.Path)
		assert.Equal(t, "dev@alpha/web", c.By)
		assert.Equal(t, ConflictCopy("common/a.csv", op.OpID), c.Copy)
		assert.Contains(t, c.Describe(), c.Copy)

		copies[c.Copy] = true
	}

	require.Len(t, copies, 2, "each operation's copy is its own")
	assert.Equal(t, "v2", viewText(t, n.beta, "common/a.csv"), "the path keeps what home held")
	assert.Equal(t, "b1", viewText(t, n.beta, ConflictCopy("common/a.csv", op1.OpID)))
	assert.Equal(t, "b2", viewText(t, n.beta, ConflictCopy("common/a.csv", op2.OpID)))

	log, err := n.beta.Log()
	require.NoError(t, err)
	require.Len(t, log, 4)

	for _, r := range log[2:] {
		assert.True(t, r.Touches("common/a.csv"), "a conflict on a path is in that path's log")
		assert.Contains(t, r.Describe(), "conflict: common/a.csv changed at rev")
		require.Len(t, r.Conflicts, 1)
	}

	raw, err := op1.Encode()
	require.NoError(t, err)

	again, err := n.home().Publish(context.Background(), acme, "alpha", Caller{Node: "beta", Crew: "office", Role: "dev"}, raw, nil)
	require.NoError(t, err)
	assert.True(t, again.Replayed)
	assert.Equal(t, s.Landed[0].Rev, again.Rev)
	assert.Equal(t, s.Landed[0].Conflicts, again.Conflicts)
}

// Edit against delete keeps the edit, both ways round: a rm of a path alpha changed since its base is not done and is
// noted; a put of a path alpha removed since its base lands, and the removal is noted.
func TestConflictEditAgainstDeleteKeepsTheEdit(t *testing.T) {
	n := newTwoNodes(t)

	n.alphaPuts("common/edited.txt", "v1")
	n.alphaPuts("common/removed.txt", "old")
	n.syncBeta()

	n.alphaPuts("common/edited.txt", "v2")
	on(t, n.alpha, webDev, rmOp("common/removed.txt"), nil)
	n.syncAlpha()

	rm := on(t, n.beta, officeDev, rmOp("common/edited.txt"), nil)
	op, blobs := putText("common/removed.txt", "new")
	on(t, n.beta, officeDev, op, blobs)

	s := n.syncBeta()
	require.Len(t, s.Landed, 2)

	require.Len(t, s.Landed[0].Conflicts, 1)
	assert.Equal(t, KeptEdit, s.Landed[0].Conflicts[0].Kept)
	assert.Equal(t, ActionRm, s.Landed[0].Conflicts[0].Action)
	assert.Equal(t, "v2", viewText(t, n.beta, "common/edited.txt"), "the edit stays")

	require.Len(t, s.Landed[1].Conflicts, 1)
	assert.Equal(t, KeptPut, s.Landed[1].Conflicts[0].Kept)
	assert.Equal(t, "new", viewText(t, n.beta, "common/removed.txt"), "the put lands over the removal")

	log, err := n.beta.Log()
	require.NoError(t, err)

	var noted Revision

	for _, r := range log {
		if r.OpID == rm.OpID {
			noted = r
		}
	}

	assert.Empty(t, noted.Items, "the rm changed nothing")
	assert.Contains(t, noted.Describe(), "is not done")
	assert.True(t, noted.Touches("common/edited.txt"), "the note is in the path's log")

	// A path both sides removed is simply gone: no conflict.
	n.alphaPuts("common/both.txt", "x")
	n.syncBeta()
	on(t, n.alpha, webDev, rmOp("common/both.txt"), nil)
	n.syncAlpha()
	on(t, n.beta, officeDev, rmOp("common/both.txt"), nil)

	s = n.syncBeta()
	require.Len(t, s.Landed, 1)
	assert.Empty(t, s.Landed[0].Conflicts)
	assert.False(t, inView(n.beta, "common/both.txt"))
}

// A rename onto a path alpha changed since its base is a conflict copy, and the source goes; a rename of a source alpha
// changed since its base moves what its author saw and leaves alpha's edit where it is.
func TestConflictRename(t *testing.T) {
	n := newTwoNodes(t)

	n.alphaPuts("common/a.txt", "a")
	n.alphaPuts("common/s.txt", "s1")
	n.syncBeta()

	n.alphaPuts("common/b.txt", "alpha's b")
	n.alphaPuts("common/s.txt", "s2")

	onto := on(t, n.beta, officeDev, mvOp("common/a.txt", "common/b.txt"), nil)
	on(t, n.beta, officeDev, mvOp("common/s.txt", "common/t.txt"), nil)

	s := n.syncBeta()
	require.Len(t, s.Landed, 2)
	assert.Empty(t, s.Refused)

	require.Len(t, s.Landed[0].Conflicts, 1)
	c := s.Landed[0].Conflicts[0]
	assert.Equal(t, KeptCopy, c.Kept)
	assert.Equal(t, ActionMv, c.Action)
	assert.Equal(t, "alpha's b", viewText(t, n.beta, "common/b.txt"))
	assert.Equal(t, "a", viewText(t, n.beta, ConflictCopy("common/b.txt", onto.OpID)))
	assert.False(t, inView(n.beta, "common/a.txt"), "the source of the move goes")

	require.Len(t, s.Landed[1].Conflicts, 1)
	assert.Equal(t, KeptEdit, s.Landed[1].Conflicts[0].Kept)
	assert.Equal(t, "common/s.txt", s.Landed[1].Conflicts[0].Path)
	assert.Equal(t, "s2", viewText(t, n.beta, "common/s.txt"), "alpha's edit stays")
	assert.Equal(t, "s1", viewText(t, n.beta, "common/t.txt"), "the move carries what its author saw")
}

// A conflict copy is home's: no role puts or moves a file onto one, at its client or sent around it to home; it may be
// removed or moved away. A name too long for the suffix is cut short.
func TestConflictCopiesAreNotWrittenOver(t *testing.T) {
	n := newTwoNodes(t)

	n.alphaPuts("common/a.csv", "v1")
	n.syncBeta()
	n.alphaPuts("common/a.csv", "v2")

	op, blobs := putText("common/a.csv", "b1")
	op = on(t, n.beta, officeDev, op, blobs)
	n.syncBeta()
	n.syncAlpha()

	cp := ConflictCopy("common/a.csv", op.OpID)
	require.True(t, IsConflictCopy(cp))

	over, overBlobs := putText(cp, "over")
	_, err := n.alpha.Publish(webDev, over, overBlobs, DefaultBudget)
	assert.ErrorContains(t, err, "conflict copy")

	_, err = n.alpha.Publish(webDev, mvOp("common/a.csv", "common/x.csv.CONFLICT-"+NewOpID()), nil, DefaultBudget)
	assert.ErrorContains(t, err, "conflict copy", "in any case")

	out, err := homePublish(t, n.home(), Caller{Node: "alpha", Crew: "web", Role: "dev"}, over, overBlobs)
	require.NoError(t, err)
	assert.Equal(t, Refused, out.Status)
	assert.Contains(t, out.Reason, "conflict copy")

	on(t, n.alpha, webDev, mvOp(cp, "common/kept.csv"), nil)
	s := n.syncAlpha()
	require.Len(t, s.Landed, 1)
	assert.Equal(t, "b1", viewText(t, n.alpha, "common/kept.csv"))

	long := "common/" + strings.Repeat("n", MaxSegment)
	id := NewOpID()
	got := ConflictCopy(long, id)
	require.NoError(t, CheckPath(got))
	assert.True(t, strings.HasSuffix(got, ".conflict-"+id))
}

// A crash after each write of the journal is resumed by the next refresh: a staging an Add left (no publication) goes
// once old; a publication written and never sent lands once; one that landed at home but whose answer never came back
// lands once (home gives the outcome back); a removal cut short and a refusal whose move was cut short are finished.
func TestRefreshResumesAfterACrashAtEachJournalStep(t *testing.T) {
	n := newTwoNodes(t)
	j := n.beta.Journal()

	// An Add cut short: its staging folder, old and young.
	require.NoError(t, os.MkdirAll(filepath.Join(j.Dir, stagingDirPf+NewOpID()+"-1", blobDir), 0o700))
	old := filepath.Join(j.Dir, stagingDirPf+NewOpID()+"-2")
	require.NoError(t, os.MkdirAll(old, 0o700))
	require.NoError(t, os.Chtimes(old, time.Now().Add(-2*StagingAge), time.Now().Add(-2*StagingAge)))
	assert.Empty(t, pending(t, n.beta), "a staging is never a publication")

	// Written, never sent.
	sent, b1 := putText("common/one.txt", "1")
	sent = on(t, n.beta, officeDev, sent, b1)

	// Landed at home, its answer lost on the way back.
	lost, b2 := putText("common/two.txt", "2")
	lost = on(t, n.beta, officeDev, lost, b2)

	first, err := homePublish(t, n.home(), Caller{Node: "beta", Crew: "office", Role: "dev"}, lost, b2)
	require.NoError(t, err)
	require.Equal(t, Landed, first.Status)

	// A refusal written into the entry, its move cut short.
	refused, b3 := putText("common/three.txt", "3")
	refused = on(t, n.beta, officeDev, refused, b3)
	require.NoError(t, os.WriteFile(filepath.Join(j.Dir, refused.OpID, reasonFile), []byte(`{"reason":"refused by a test"}`), 0o600))

	s := n.syncBeta()
	require.Len(t, s.Landed, 2)
	assert.Equal(t, sent.OpID, s.Landed[0].OpID)
	assert.Equal(t, lost.OpID, s.Landed[1].OpID)
	assert.True(t, s.Landed[1].Replayed)
	assert.Equal(t, first.Rev, s.Landed[1].Rev, "home gives back the revision it landed at")
	assert.Empty(t, pending(t, n.beta))

	rejected, err := j.Rejected()
	require.NoError(t, err)
	require.Len(t, rejected, 1)
	assert.Equal(t, "refused by a test", rejected[0].Rejected)
	assert.DirExists(t, filepath.Join(j.Dir, rejectedDir, refused.OpID))
	assert.NoDirExists(t, filepath.Join(j.Dir, refused.OpID))

	revs, _, err := n.home().Log(context.Background(), acme, "alpha", Caller{Node: "beta", Crew: "office"}, "")
	require.NoError(t, err)

	count := map[string]int{}
	for _, r := range revs {
		count[r.OpID]++
	}

	assert.Equal(t, 1, count[sent.OpID], "lands once")
	assert.Equal(t, 1, count[lost.OpID], "lands once")
	assert.Zero(t, count[refused.OpID])

	names, err := os.ReadDir(j.Dir)
	require.NoError(t, err)

	var staging []string

	for _, e := range names {
		if strings.HasPrefix(e.Name(), stagingDirPf) {
			staging = append(staging, e.Name())
		}
	}

	require.Len(t, staging, 1, "the young staging may be an Add still running; the old one goes")
	assert.True(t, strings.HasSuffix(staging[0], "-1"))

	// A removal cut short: the entry took its hidden name and the crash came before it went.
	cut, b4 := putText("common/four.txt", "4")
	cut = on(t, n.beta, officeDev, cut, b4)
	landed, err := homePublish(t, n.home(), Caller{Node: "beta", Crew: "office", Role: "dev"}, cut, b4)
	require.NoError(t, err)
	require.Equal(t, Landed, landed.Status)
	require.NoError(t, os.Rename(filepath.Join(j.Dir, cut.OpID), filepath.Join(j.Dir, removingDirPf+cut.OpID)))
	assert.Empty(t, pending(t, n.beta))
	n.syncBeta()
	assert.NoDirExists(t, filepath.Join(j.Dir, removingDirPf+cut.OpID))
}

// Home's own crash points: one between the move of its head and the record of the publication's outcome is repaired by the
// next call, conflicts and all; manifests other than the head's and the one before it go at each landing.
func TestHomeRepairsItsOutcomeAndKeepsTwoManifests(t *testing.T) {
	n := newTwoNodes(t)

	n.alphaPuts("common/a.csv", "v1")
	n.syncBeta()
	n.alphaPuts("common/a.csv", "v2")

	op, blobs := putText("common/a.csv", "b1")
	op = on(t, n.beta, officeDev, op, blobs)
	s := n.syncBeta()
	require.Len(t, s.Landed, 1)
	require.Len(t, s.Landed[0].Conflicts, 1)

	h := n.home()
	require.NoError(t, os.Remove(h.outcomePath(op.OpID)))

	raw, err := op.Encode()
	require.NoError(t, err)

	again, err := h.Publish(context.Background(), acme, "alpha", Caller{Node: "beta", Crew: "office", Role: "dev"}, raw, nil)
	require.NoError(t, err)
	assert.Equal(t, Landed, again.Status)
	assert.Equal(t, s.Landed[0].Rev, again.Rev)
	assert.Equal(t, s.Landed[0].Conflicts, again.Conflicts)

	revs, _, err := h.Log(context.Background(), acme, "alpha", Caller{Node: "alpha", Crew: "web"}, "")
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(revs), 2)

	prev, head := revs[len(revs)-2].Rev, revs[len(revs)-1].Rev

	// A manifest a crash left beside a head that never moved, and one a read of an old head rebuilt.
	stale := strings.Repeat("e", 40)
	require.NoError(t, os.WriteFile(h.manifestPath(stale), []byte("{}"), 0o600))

	info, err := h.Head(context.Background(), acme, "alpha", Caller{Node: "beta", Crew: "office"}, prev)
	require.NoError(t, err, "the head before the last landing is read from its kept manifest")
	assert.Equal(t, prev, info.Rev)

	n.alphaPuts("common/b.csv", "b")

	revs, _, err = h.Log(context.Background(), acme, "alpha", Caller{Node: "alpha", Crew: "web"}, "")
	require.NoError(t, err)

	newHead := revs[len(revs)-1].Rev

	names, err := os.ReadDir(filepath.Dir(h.manifestPath(newHead)))
	require.NoError(t, err)

	var kept []string
	for _, e := range names {
		kept = append(kept, strings.TrimSuffix(e.Name(), ".json"))
	}

	assert.ElementsMatch(t, []string{head, newHead}, kept)

	// A manifest lost is rebuilt from the history, the same.
	want, err := h.manifest(context.Background(), newHead)
	require.NoError(t, err)
	require.NoError(t, os.Remove(h.manifestPath(newHead)))

	got, err := h.manifest(context.Background(), newHead)
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

// Home down: the publication waits in the journal and the copy stays; once home is back it lands once.
func TestPublicationWaitsWhileHomeIsDown(t *testing.T) {
	n := newTwoNodes(t)

	op, blobs := putText("common/w.txt", "w")
	op = on(t, n.beta, officeDev, op, blobs)

	s, err := n.beta.Sync(context.Background(), downRemote{})
	require.Error(t, err)
	assert.Equal(t, 1, s.Waiting)
	require.Error(t, s.SendErr)
	require.Len(t, pending(t, n.beta), 1)

	s = n.syncBeta()
	require.Len(t, s.Landed, 1)
	assert.Equal(t, op.OpID, s.Landed[0].OpID)
	assert.False(t, s.Landed[0].Replayed)
	assert.Empty(t, pending(t, n.beta))
	assert.Equal(t, "w", viewText(t, n.beta, "common/w.txt"))
}

// downRemote is a home that cannot be reached.
type downRemote struct{}

var errDown = errors.New("home cannot be reached")

func (downRemote) Publish(context.Context, Entry, func(string) ([]byte, error)) (Outcome, error) {
	return Outcome{}, errDown
}

func (downRemote) Head(context.Context) (HeadInfo, error) { return HeadInfo{}, errDown }

func (downRemote) Log(context.Context, string) ([]Revision, bool, error) { return nil, false, errDown }

func (downRemote) Read(context.Context, string, File) ([]byte, error) { return nil, errDown }

// Two long names that share their first bytes, both changed at alpha and both put again in ONE publication on beta, land
// as two conflict copies: a name cut short keeps a mark of the whole of it, and neither body is lost.
func TestLongConflictCopiesInOneOperationStayTwo(t *testing.T) {
	n := newTwoNodes(t)

	long := "common/" + strings.Repeat("n", 220)
	a, b := long+"a.txt", long+"b.txt"

	n.alphaPuts(a, "v1")
	n.alphaPuts(b, "v1")
	n.syncBeta()
	n.alphaPuts(a, "v2")
	n.alphaPuts(b, "v2")

	ba, bb := []byte("beta-a"), []byte("beta-b")
	op := Operation{V: Version, OpID: NewOpID(), Org: "acme", Items: []Item{
		{Action: ActionPut, Path: a, SHA256: Sum(ba), Size: int64(len(ba))},
		{Action: ActionPut, Path: b, SHA256: Sum(bb), Size: int64(len(bb))},
	}}
	on(t, n.beta, officeDev, op, map[string][]byte{Sum(ba): ba, Sum(bb): bb})

	s := n.syncBeta()
	require.Len(t, s.Landed, 1)
	require.Len(t, s.Landed[0].Conflicts, 2)

	ca, cb := s.Landed[0].Conflicts[0].Copy, s.Landed[0].Conflicts[1].Copy
	assert.NotEqual(t, ca, cb)
	assert.Equal(t, ConflictCopy(a, op.OpID), ca)
	assert.Equal(t, ConflictCopy(b, op.OpID), cb)
	require.NoError(t, CheckPath(ca))
	assert.Equal(t, "beta-a", viewText(t, n.beta, ca))
	assert.Equal(t, "beta-b", viewText(t, n.beta, cb))
	assert.Equal(t, "v2", viewText(t, n.beta, a))
	assert.Equal(t, "v2", viewText(t, n.beta, b))
}

// Offline, beta edits a file and then moves it while alpha edits it too: the move carries beta's edit, the content its
// author saw, not the base's.
func TestMoveAfterOwnQueuedEditMovesTheEdit(t *testing.T) {
	n := newTwoNodes(t)

	n.alphaPuts("common/source.txt", "v1")
	n.syncBeta()
	n.alphaPuts("common/source.txt", "v2")

	edit, blobs := putText("common/source.txt", "beta-new")
	edit = on(t, n.beta, officeDev, edit, blobs)
	mv := on(t, n.beta, officeDev, mvOp("common/source.txt", "common/target.txt"), nil)
	assert.Equal(t, Sum([]byte("beta-new")), mv.Items[0].SHA256, "the move names the content its author moves")

	s := n.syncBeta()
	require.Len(t, s.Landed, 2)
	assert.Empty(t, s.Refused)
	assert.Equal(t, "beta-new", viewText(t, n.beta, "common/target.txt"))
	assert.Equal(t, "v2", viewText(t, n.beta, "common/source.txt"), "alpha's edit stays")
	assert.Equal(t, "beta-new", viewText(t, n.beta, ConflictCopy("common/source.txt", edit.OpID)))
}

// A move that names no content (a client older than this) after its author's own edit of the source, which another
// changed too, is refused: home cannot tell which version it moved, and moves none rather than the wrong one.
func TestMoveNamingNoContentAfterOwnEditIsRefused(t *testing.T) {
	n := newTwoNodes(t)

	n.alphaPuts("common/source.txt", "v1")
	n.syncBeta()
	n.alphaPuts("common/source.txt", "v2")

	head, err := n.beta.Head()
	require.NoError(t, err)

	office := Caller{Node: "beta", Crew: "office", Role: "dev"}

	edit, blobs := putText("common/source.txt", "beta-new")
	edit.BaseRev = head.Rev
	out, err := homePublish(t, n.home(), office, edit, blobs)
	require.NoError(t, err)
	require.Equal(t, Landed, out.Status)

	mv := mvOp("common/source.txt", "common/target.txt")
	mv.BaseRev = head.Rev
	out, err = homePublish(t, n.home(), office, mv, nil)
	require.NoError(t, err)
	assert.Equal(t, Refused, out.Status)
	assert.Contains(t, out.Reason, "cannot tell which version")
}
