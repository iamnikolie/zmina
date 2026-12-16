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
	"github.com/iamnikolie/zmina/internal/testgit"
)

// zmina seat place add --up on one node is the whole of placing a role's copy on another: the edit is committed and pushed, and the
// other node, once it has the commit (here a hand's pull; its own beat fast-forwards a clean clone the same way), starts its copy
// with a first line on how to get the work from the copy that has it. Nothing old is started, and nothing twice.
func TestPlaceAddUpStartsTheCopyOnTheOtherNode(t *testing.T) {
	fileA := testCrew(t, "  analyst:\n    place: alpha\n    boot: hello\n"+spreadDecl)
	withSource(t)
	asNode(t, "alpha")

	cloneA := officeClone(t)
	_, _, err := zm(t, fileA, "crew", "source", filepath.Join(cloneA, "crew", "crew.yaml"))
	require.NoError(t, err)
	testgit.Run(t, cloneA, "push", "-q")

	cloneB := filepath.Join(t.TempDir(), "office-b")
	testgit.Run(t, cloneA, "clone", "-q", testgit.Run(t, cloneA, "remote", "get-url", "origin"), cloneB)

	fileB := filepath.Join(t.TempDir(), "crew.yaml")
	require.NoError(t, os.Symlink(filepath.Join(cloneB, "crew", "crew.yaml"), fileB))

	beta := &app{App: &cli.App{CrewFile: fileB, Out: io.Discard, Err: io.Discard}}
	now := time.Now()

	asNode(t, "beta")
	assert.Empty(t, beta.upRequestBeat(fileB, now), "the first beat notes where the clone is, and starts nothing")

	asNode(t, "alpha")
	out, errOut, err := zm(t, fileA, "seat", "place", "add", "analyst", "beta", "--up")
	require.NoError(t, err)
	assert.Contains(t, out, "analyst placed on beta too")
	assert.Contains(t, out, "analyst starts on beta as soon as beta has this commit")
	assert.Contains(t, errOut, "pushed 1 commit to origin/main")
	assert.NotContains(t, errOut, "git pull in the clone on every other node")
	assert.Contains(t, testgit.Run(t, cloneA, "log", "-1", "--format=%B"), "Zmina-Up: analyst@beta")
	assert.Equal(t, testgit.Run(t, cloneA, "rev-parse", "HEAD"), testgit.Run(t, cloneA, "rev-parse", "origin/main"))

	testgit.Run(t, cloneB, "pull", "-q", "--ff-only")

	asNode(t, "beta")

	lines := beta.upRequestBeat(fileB, now)
	require.Len(t, lines, 1, "%v", lines)
	assert.Contains(t, lines[0], "analyst started here, as commit")

	st := stateOf(t, fileB)
	require.NotNil(t, st.Roles["analyst"])
	assert.True(t, st.Roles["analyst"].Up, "started")
	require.NotEmpty(t, st.Roles["analyst"].Inbox, "its first line waits for it")
	first := st.Roles["analyst"].Inbox[0]
	assert.Contains(t, first, "new copy of analyst on node beta")
	assert.Contains(t, first, "zmina send analyst@alpha")
	assert.Contains(t, first, "answer with zmina send analyst@beta")

	assert.Empty(t, beta.upRequestBeat(fileB, now), "an ask is done once")
}

// An ask in a commit older than a few days is not done: it was for another day.
func TestUpRequestBeatSkipsAnOldAsk(t *testing.T) {
	file := testCrew(t, "  analyst:\n    place: [alpha, beta]\n    boot: hello\n"+spreadDecl)
	withSource(t)
	asNode(t, "beta")

	clone := officeClone(t)
	_, _, err := zm(t, file, "crew", "source", filepath.Join(clone, "crew", "crew.yaml"))
	require.NoError(t, err)

	a := &app{App: &cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard}}
	require.Empty(t, a.upRequestBeat(file, time.Now()))

	testgit.Run(t, clone, "commit", "-q", "--allow-empty", "-m", "x\n\nZmina-Up: analyst@beta")
	require.NoError(t, os.WriteFile(filepath.Join(clone, "crew", "crew.yaml"), append([]byte(readString(t, file)), []byte("# note\n")...), 0o644))
	testgit.Run(t, clone, "commit", "-q", "-am", "crew: note\n\nZmina-Up: analyst@beta")

	assert.Empty(t, a.upRequestBeat(file, time.Now().Add(4*24*time.Hour)))
	assert.False(t, stateOf(t, file).Roles["analyst"] != nil && stateOf(t, file).Roles["analyst"].Up)
}

// A peer that tells another crew file is fetched for at once, and again every couple of minutes while it tells the same one: its
// commit may be pushed after the file was changed, and the file it tells does not change then. Past the window the quarter-hour
// fetch is left to find it; a new file of the peer starts it again.
func TestPeerWithAnotherFileIsFetchedForAgainWhileItLasts(t *testing.T) {
	file := testCrew(t, "  analyst:\n    place: [alpha, beta]\n    boot: hello\n"+spreadDecl)
	withSource(t)
	asNode(t, "alpha")

	clone := officeClone(t)
	_, _, err := zm(t, file, "crew", "source", filepath.Join(clone, "crew", "crew.yaml"))
	require.NoError(t, err)

	a := &app{App: &cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard}}
	key := a.CrewKey()

	_, _, err = zm(t, file, "node", "init", "--name", "alpha", "--owner")
	require.NoError(t, err)

	me, err := mesh.Open(cli.MeshDir())
	require.NoError(t, err)

	tell := func(sum string) {
		require.NoError(t, me.UpdatePeers(func(ps []mesh.Peer) []mesh.Peer {
			return append(ps[:0], mesh.Peer{Name: "beta", Crews: []mesh.CrewHealth{{Crew: key, Sum: sum}}})
		}))
	}

	src := crew.ReadSource(file)
	require.NotEmpty(t, src.Upstream)

	other := strings.Repeat("a", 64)
	tell(other)

	t0 := time.Now()
	assert.True(t, a.peerHoldsOther(file, src, t0), "first heard: fetch")
	assert.False(t, a.peerHoldsOther(file, src, t0.Add(time.Minute)), "not again within the minute")
	assert.True(t, a.peerHoldsOther(file, src, t0.Add(3*time.Minute)), "the same other file a while later: fetch again")
	assert.False(t, a.peerHoldsOther(file, src, t0.Add(31*time.Minute)), "past the window: the quarter-hour fetch finds it")

	tell(strings.Repeat("b", 64))
	assert.True(t, a.peerHoldsOther(file, src, t0.Add(32*time.Minute)), "a new file of the peer: fetch")

	tell(mustCrew(t, file).Sum())
	assert.False(t, a.peerHoldsOther(file, src, t0.Add(40*time.Minute)), "the same file: nothing to fetch")
}

// Work left uncommitted is committed under the node's name in the mesh, never the host's own name, which may carry its owner's.
func TestLeftoverCommitNamesTheNodeNotTheHost(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	withSource(t)

	clone := officeClone(t)
	_, _, err := zm(t, file, "crew", "source", filepath.Join(clone, "crew", "crew.yaml"))
	require.NoError(t, err)

	_, _, err = zm(t, file, "node", "init", "--name", "alpha", "--owner")
	require.NoError(t, err)

	old := time.Now().Add(-2 * time.Hour)
	note := filepath.Join(clone, "notes.md")
	require.NoError(t, os.WriteFile(note, []byte("left here\n"), 0o644))
	require.NoError(t, os.Chtimes(note, old, old))

	a := &app{App: &cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard}}
	lines := a.shareRepos(file, crew.ReadSource(file), time.Now())
	require.NotEmpty(t, lines)

	msg := testgit.Run(t, clone, "log", "-1", "--format=%B")
	assert.Contains(t, msg, "work left uncommitted on alpha, committed by zmina")

	if host, err := os.Hostname(); err == nil && host != "" {
		assert.NotContains(t, msg, host)
	}
}
