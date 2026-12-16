package meshing_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/space"
)

// newSpaceLinesWorld is newOrgNodesWorld whose organization acme has a shared space, its home on alpha; beta reaches alpha
// by a command, as alpha reaches beta, so its zmina space refresh brings beta's copy up to home. web's dev published
// web/x.csv on alpha and refreshed alpha's copy: it returns that revision, whole.
func newSpaceLinesWorld(t *testing.T) (*linesWorld, string) {
	t.Helper()

	w := newLinesWorldOf(t, "web", orgNodesCrew("acme"), "office", orgNodesCrew("acme"))

	// The copies are read-only: they go after the test like the rest.
	t.Cleanup(func() {
		unlockTree(filepath.Join(w.homeA, ".zmina", "orgs"))
		unlockTree(filepath.Join(w.homeB, ".zmina", "orgs"))
	})

	w.orgSet("acme", "--home", "alpha", "--member", "web=alpha", "--member", "office=beta", "--space-max", "64M")

	script := filepath.Join(t.TempDir(), "alpha-zmina")
	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\nHOME='"+w.homeA+"' ZMINA_ROLE= ZMINA_TELL_RECEIPTS_PROCESS=1 exec '"+
		os.Args[0]+"' -test.run='^TestTellReceiptsHelperProcess$' -- \"$@\"\n"), 0o700))

	_, err := w.on("beta", "", "node", "peer", "add", "alpha", "--cmd", script)
	require.NoError(t, err)

	_, err = w.on("alpha", "dev", "org", "space", "put", draft(t, "x.csv", "a,b\n1,2\n"), "web/x.csv")
	require.NoError(t, err)

	_, err = w.on("alpha", "dev", "org", "space", "refresh")
	require.NoError(t, err)

	log, err := space.Open(filepath.Join(w.homeA, ".zmina", "orgs"), "acme").Log()
	require.NoError(t, err)
	require.Len(t, log, 1)

	return w, log[0].Rev
}

// deliverWith is one delivery pass of role's queue on beta, its roles up and idle in n's fakes.
func (w *linesWorld) deliverWith(n *nowRoles, role string) {
	w.t.Helper()

	w.as("beta", func(file string) {
		var out, errb bytes.Buffer

		b := n.App(&out, &errb)
		b.CrewFile = file
		require.NoError(w.t, b.WithState(func(s *shift.Shift) error {
			s.DeliverTo(role)

			return nil
		}))
	})
}

// TestOrgLineWaitsForTheRevisionItNames: web's dev on alpha names web/x.csv at a revision by a prefix of it; alpha makes it
// whole, and beta takes the line before its copy of the space has that revision. The line waits in dev's queue on beta,
// held with why in message show, and goes to dev, the revision whole in its text, once a refresh brings it.
func TestOrgLineWaitsForTheRevisionItNames(t *testing.T) {
	w, rev := newSpaceLinesWorld(t)
	whole := "space:acme@" + rev + ":web/x.csv"

	n := &nowRoles{Status: "idle"}
	w.as("beta", func(file string) { n.Up(t, file, time.Now().Add(-30*time.Second)) })

	out, err := w.on("alpha", "dev", "send", "office/dev", "see space:acme@"+rev[:12]+":web/x.csv.")
	require.NoError(t, err)

	id := requestOf(t, out)
	assert.Contains(t, out, "it names "+whole+": on beta it goes to dev once that node's copy of the space has revision "+rev[:12])
	assert.Contains(t, out, "handed over to beta: queued for its role ")

	w.deliverWith(n, "dev")
	assert.Empty(t, n.Posts, "beta's copy does not have the revision yet")

	in := w.inbox("beta", "dev")
	require.Len(t, in, 1, "held, not dropped")
	assert.Contains(t, in[0], "«see "+whole+".»")

	held, err := w.on("beta", "", "message", "show", id)
	require.NoError(t, err)
	assert.Contains(t, held, "names: "+whole+"\n")
	assert.Contains(t, held, "held in dev's queue since ")
	assert.Contains(t, held, "this node's copy of organization acme's space does not have revision "+rev[:12]+" yet")
	assert.NotContains(t, w.showOn(w.fileA, id), "refused")

	sent := w.showOn(w.fileA, id)
	assert.Contains(t, sent, "names: "+whole+"\n")

	_, err = w.on("beta", "dev", "org", "space", "refresh")
	require.NoError(t, err)

	w.deliverWith(n, "dev")
	require.Len(t, n.Posts, 1, "the revision is on beta: the line goes")
	assert.Contains(t, n.Posts[0], "see "+whole+".")
	assert.Empty(t, w.inbox("beta", "dev"))

	got, err := w.on("beta", "", "message", "show", id)
	require.NoError(t, err)
	assert.NotContains(t, got, "held in")
	assert.NotContains(t, got, "refused")
}

// TestOrgLineNamingNoFileAtARevisionIsNotSent: a line naming a revision alpha's copy does not have, a file absent at the
// revision, or a file of another organization's space is not written at all.
func TestOrgLineNamingNoFileAtARevisionIsNotSent(t *testing.T) {
	w, rev := newSpaceLinesWorld(t)

	for text, why := range map[string]string{
		"see space:acme@abcdef0:web/x.csv":             "revision abcdef0: not a revision this node's copy has",
		"see space:acme@" + rev[:12] + ":web/y.csv":    "there is no file web/y.csv at revision " + rev[:12],
		"see space:other@" + rev[:12] + ":web/x.csv":   "a line names files of its own organization's space only",
		"see space:acme@" + rev[:5] + ":web/x.csv":     "space:acme@" + rev[:5] + ":web/x.csv",
		"see space:acme@" + rev[:12] + ":../x.csv now": "space:acme@" + rev[:12] + ":../x.csv",
	} {
		out, err := w.on("alpha", "dev", "send", "office/dev", text)
		require.Error(t, err, text+": "+out)
		assert.Contains(t, err.Error(), why, text)
	}

	assert.Empty(t, w.inbox("beta", "dev"))

	a, err := mesh.Open(filepath.Join(w.homeA, ".zmina", "mesh"))
	require.NoError(t, err)

	queuedEnv, err := a.Outbox()
	require.NoError(t, err)
	assert.Empty(t, queuedEnv)
}

// TestOrgLineNamingARevisionByAPrefixWaitsAtItsWriter: a line whose writer did not make its revision whole, as zmina send
// does, is not handed over on a guess: it waits in alpha's outbox with why, and beta never sees it.
func TestOrgLineNamingARevisionByAPrefixWaitsAtItsWriter(t *testing.T) {
	w, rev := newSpaceLinesWorld(t)

	id := w.forgeTo("web", mesh.Address{Node: "beta", Crew: "office"}, mesh.KindCrewLine, "dev", "dev",
		mesh.CrewLine{Text: "see space:acme@" + rev[:12] + ":web/x.csv", Org: "acme", Rev: 1})
	require.NotEmpty(t, id)

	assert.Empty(t, w.inbox("beta", "dev"))

	a, err := mesh.Open(filepath.Join(w.homeA, ".zmina", "mesh"))
	require.NoError(t, err)

	queuedEnv, err := a.Outbox()
	require.NoError(t, err)
	require.Len(t, queuedEnv, 1)

	problem, err := a.PendingError(queuedEnv[0].ID)
	require.NoError(t, err)
	assert.Contains(t, problem, "by a prefix of its revision, which its writer's node makes whole")
	assert.True(t, strings.Contains(problem, rev[:12]), problem)
}

// laterOnAlpha is a second revision of web/x.csv that web's dev publishes on alpha and refreshes alpha's copy to: body
// replaces it, none removes it.
func (w *linesWorld) laterOnAlpha(body string) {
	w.t.Helper()

	var err error

	if body == "" {
		_, err = w.on("alpha", "dev", "org", "space", "rm", "web/x.csv")
	} else {
		_, err = w.on("alpha", "dev", "org", "space", "put", draft(w.t, "x.csv", body), "web/x.csv")
	}

	require.NoError(w.t, err)

	_, err = w.on("alpha", "dev", "org", "space", "refresh")
	require.NoError(w.t, err)
}

// TestOrgLineWaitsForTheFileAsItWasAtTheRevision: the line names web/x.csv at its first revision, and the file is removed
// at the next before beta's copy has either. One refresh brings beta's copy past the revision named, with no such file in
// its view: the line goes only once beta keeps the file as it was at that revision, read from home, and message show says
// where.
func TestOrgLineWaitsForTheFileAsItWasAtTheRevision(t *testing.T) {
	w, rev := newSpaceLinesWorld(t)
	whole := "space:acme@" + rev + ":web/x.csv"

	n := &nowRoles{Status: "idle"}
	w.as("beta", func(file string) { n.Up(t, file, time.Now().Add(-30*time.Second)) })

	out, err := w.on("alpha", "dev", "send", "office/dev", "see "+whole)
	require.NoError(t, err)

	id := requestOf(t, out)

	w.deliverWith(n, "dev")
	assert.Empty(t, n.Posts)

	w.laterOnAlpha("")

	out, err = w.on("beta", "dev", "org", "space", "refresh")
	require.NoError(t, err)
	assert.Contains(t, out, "1 files lines name read from home at their revisions")

	betaSpace := space.Open(filepath.Join(w.homeB, ".zmina", "orgs"), "acme")
	_, err = os.Stat(filepath.Join(betaSpace.View(), "web", "x.csv"))
	require.ErrorIs(t, err, os.ErrNotExist, "beta's copy is past the revision named")

	kept, err := os.ReadFile(keptAtRev(t, betaSpace, rev))
	require.NoError(t, err)
	assert.Equal(t, "a,b\n1,2\n", string(kept))

	w.deliverWith(n, "dev")
	require.Len(t, n.Posts, 1)
	assert.Contains(t, n.Posts[0], "see "+whole)

	shown, err := w.on("beta", "", "message", "show", id)
	require.NoError(t, err)
	assert.Contains(t, shown, "names: "+whole+" (kept here: "+keptAtRev(t, betaSpace, rev)+")")
}

// TestOrgLineWaitsForTheFileAfterItWasReplaced: beta's copy is refreshed past the revision a line names, where web/x.csv
// was replaced, before the line arrives: the copy has the revision and its view other content, so the line is held with
// why until a refresh reads the file as it was at that revision; the view keeps the newer content.
func TestOrgLineWaitsForTheFileAfterItWasReplaced(t *testing.T) {
	w, rev := newSpaceLinesWorld(t)
	whole := "space:acme@" + rev + ":web/x.csv"

	n := &nowRoles{Status: "idle"}
	w.as("beta", func(file string) { n.Up(t, file, time.Now().Add(-30*time.Second)) })

	w.laterOnAlpha("a,b\n3,4\n")

	_, err := w.on("beta", "dev", "org", "space", "refresh")
	require.NoError(t, err)

	out, err := w.on("alpha", "dev", "send", "office/dev", "see "+whole)
	require.NoError(t, err)

	id := requestOf(t, out)

	w.deliverWith(n, "dev")
	assert.Empty(t, n.Posts, "beta's view holds the newer content only")

	held, err := w.on("beta", "", "message", "show", id)
	require.NoError(t, err)
	assert.Contains(t, held, "has revision "+rev[:12]+", and not yet web/x.csv as it was at it")
	require.Len(t, w.inbox("beta", "dev"), 1)

	_, err = w.on("beta", "dev", "org", "space", "refresh")
	require.NoError(t, err)

	w.deliverWith(n, "dev")
	require.Len(t, n.Posts, 1)

	betaSpace := space.Open(filepath.Join(w.homeB, ".zmina", "orgs"), "acme")

	kept, err := os.ReadFile(keptAtRev(t, betaSpace, rev))
	require.NoError(t, err)
	assert.Equal(t, "a,b\n1,2\n", string(kept))

	now, err := os.ReadFile(filepath.Join(betaSpace.View(), "web", "x.csv"))
	require.NoError(t, err)
	assert.Equal(t, "a,b\n3,4\n", string(now))
}

// keptAtRev is where sp keeps web/x.csv as it was at rev; the test fails when it does not.
func keptAtRev(t *testing.T, sp space.Org, rev string) string {
	t.Helper()

	p, ok := sp.Kept(space.Ref{Org: "acme", Rev: rev, Path: "web/x.csv"})
	require.True(t, ok, "kept as it was at %s", rev)

	return p
}

// TestOrgLineWaitsForRoomToKeepTheFile: beta's copy is past the revision a line names and the space has no room on beta
// for the file as it was at it: the refresh reads nothing, the line is held with why, and goes once there is room.
func TestOrgLineWaitsForRoomToKeepTheFile(t *testing.T) {
	w, rev := newSpaceLinesWorld(t)
	whole := "space:acme@" + rev + ":web/x.csv"

	n := &nowRoles{Status: "idle"}
	w.as("beta", func(file string) { n.Up(t, file, time.Now().Add(-30*time.Second)) })

	w.laterOnAlpha("")

	_, err := w.on("beta", "dev", "org", "space", "refresh")
	require.NoError(t, err)

	// A write cut short left a temporary file in pinned/ that fills the space (sparse: its size, not its blocks).
	betaSpace := space.Open(filepath.Join(w.homeB, ".zmina", "orgs"), "acme")
	filler := filepath.Join(betaSpace.Dir, "pinned", ".filler.tmp")
	require.NoError(t, os.MkdirAll(filepath.Dir(filler), 0o700))
	f, err := os.Create(filler)
	require.NoError(t, err)
	require.NoError(t, f.Truncate(space.Usable(64<<20)))
	require.NoError(t, f.Close())

	out, err := w.on("alpha", "dev", "send", "office/dev", "see "+whole)
	require.NoError(t, err)

	id := requestOf(t, out)

	w.deliverWith(n, "dev")
	assert.Empty(t, n.Posts)

	out, err = w.on("beta", "dev", "org", "space", "refresh")
	require.NoError(t, err)
	assert.NotContains(t, out, "read from home at their revisions")

	w.deliverWith(n, "dev")
	assert.Empty(t, n.Posts, "no room to keep it")

	held, err := w.on("beta", "", "message", "show", id)
	require.NoError(t, err)
	assert.Contains(t, held, "has revision "+rev[:12]+", and does not keep web/x.csv as it was at it: the space has no room "+
		"to keep it here")

	status, err := w.on("beta", "dev", "org", "space", "status")
	require.NoError(t, err)
	assert.Contains(t, status, "pinned 60.8 MiB")

	require.NoError(t, os.Remove(filler))

	out, err = w.on("beta", "dev", "org", "space", "refresh")
	require.NoError(t, err)
	assert.Contains(t, out, "1 files lines name read from home at their revisions")

	w.deliverWith(n, "dev")
	require.Len(t, n.Posts, 1)
	assert.Contains(t, n.Posts[0], "see "+whole)
}

// TestOrgLineWaitsForRoomToLinkTheFileFromTheCopy: beta's copy holds the file as the line names it, and the space has no
// room on beta to keep it whole: no link is made, the line is held with why in message show, space status says the space
// is over and lists the file the line waits for, and the line goes once there is room, the file kept from the copy.
func TestOrgLineWaitsForRoomToLinkTheFileFromTheCopy(t *testing.T) {
	w, rev := newSpaceLinesWorld(t)
	whole := "space:acme@" + rev + ":web/x.csv"

	n := &nowRoles{Status: "idle"}
	w.as("beta", func(file string) { n.Up(t, file, time.Now().Add(-30*time.Second)) })

	_, err := w.on("beta", "dev", "org", "space", "refresh")
	require.NoError(t, err)

	// A write cut short left a temporary file in pinned/ that fills the space (sparse: its size, not its blocks).
	betaSpace := space.Open(filepath.Join(w.homeB, ".zmina", "orgs"), "acme")
	filler := filepath.Join(betaSpace.Dir, "pinned", ".filler.tmp")
	require.NoError(t, os.MkdirAll(filepath.Dir(filler), 0o700))
	f, err := os.Create(filler)
	require.NoError(t, err)
	require.NoError(t, f.Truncate(space.Usable(64<<20)))
	require.NoError(t, f.Close())

	out, err := w.on("alpha", "dev", "send", "office/dev", "see "+whole)
	require.NoError(t, err)

	id := requestOf(t, out)

	w.deliverWith(n, "dev")
	assert.Empty(t, n.Posts, "no room to keep it")
	require.Len(t, w.inbox("beta", "dev"), 1, "held, not dropped")

	kept, err := os.ReadDir(filepath.Join(betaSpace.Dir, "pinned"))
	require.NoError(t, err)
	require.Len(t, kept, 1, "nothing kept but the filler")

	held, err := w.on("beta", "", "message", "show", id)
	require.NoError(t, err)
	assert.Contains(t, held, "has revision "+rev[:12]+", and does not keep web/x.csv as it was at it: the space has no room "+
		"to keep it here")

	status, err := w.on("beta", "dev", "org", "space", "status")
	require.NoError(t, err)
	assert.Contains(t, status, "over: over its usable part here")
	assert.Contains(t, status, "files lines name, not kept here yet: 1\n  "+whole+": the space has no room to keep it here")

	require.NoError(t, os.Remove(filler))

	w.deliverWith(n, "dev")
	require.Len(t, n.Posts, 1, "room again: kept from the copy, the line goes")
	assert.Contains(t, n.Posts[0], "see "+whole)
	assert.Empty(t, w.inbox("beta", "dev"))

	status, err = w.on("beta", "dev", "org", "space", "status")
	require.NoError(t, err)
	assert.NotContains(t, status, "over:")
	assert.NotContains(t, status, "not kept here yet")
	assert.Contains(t, status, "of it the same files as the copy's, counted in live too")
}
