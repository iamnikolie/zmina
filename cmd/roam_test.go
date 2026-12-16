package cmd

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/usage"
)

// roamLinesRoles: dev is alpha's, analyst roams over alpha and beta.
const roamLinesRoles = "  dev: {place: alpha}\n  analyst: {place: [alpha, beta], roam: true}\n"

// roamHolderOn writes analyst's holder record into a node's crew of the lines world, as a hop there would have.
func (w *linesWorld) roamHolderOn(node string, h crew.Holder) {
	w.t.Helper()

	w.as(node, func(file string) {
		c, err := crew.LoadFile(file)
		require.NoError(w.t, err)
		require.NoError(w.t, crew.WriteHolder(c.Layout(), "analyst", h))
	})
}

// roamHolderSeen is analyst's holder record as a node's file says now.
func (w *linesWorld) roamHolderSeen(node string) crew.Holder {
	w.t.Helper()

	var h crew.Holder

	w.as(node, func(file string) {
		c, err := crew.LoadFile(file)
		require.NoError(w.t, err)

		got, ok, err := crew.ReadHolder(c.Layout(), "analyst")
		require.NoError(w.t, err)

		if ok {
			h = got
		}
	})

	return h
}

// A line for a roaming role goes to its holder, with the writer's record on the body: the holder that had not yet heard of
// the hop takes the later record and the line, and waits for the role there.
func TestALineForARoamingRoleGoesToItsHolderWithItsRecord(t *testing.T) {
	body := linesCrew("%s", linesNodes, roamLinesRoles)
	w := newLinesWorld(t, body, body)

	hop := crew.Holder{Node: "beta", Epoch: 1, Hop: "hop-1"}
	w.roamHolderOn("alpha", hop)

	out, err := w.on("alpha", "dev", "send", "analyst", "q")
	require.NoError(t, err)
	assert.Contains(t, out, "a line for analyst on beta")
	assert.Contains(t, out, "handed over to beta: queued for its role ")

	in := w.inbox("beta", "analyst")
	require.Len(t, in, 1)
	assert.True(t, strings.HasPrefix(in[0], "from dev@alpha: q"), in[0])
	assert.Equal(t, hop, w.roamHolderSeen("beta"), "beta took the later record the body carried")
	assert.Empty(t, w.inbox("alpha", "analyst"), "alpha holds no line for a role it does not hold")
}

// A node that holds a later record than the body's refuses the line, naming the holder it knows: the writer's node takes the
// record from the next hello and sends again there.
func TestALineForARoamingRoleIsRefusedWhereItIsNotHeld(t *testing.T) {
	body := linesCrew("%s", linesNodes, roamLinesRoles)
	w := newLinesWorld(t, body, body)

	w.roamHolderOn("alpha", crew.Holder{Node: "beta", Epoch: 1, Hop: "hop-1"})
	w.roamHolderOn("beta", crew.Holder{Node: "alpha", Epoch: 2, Hop: "hop-2"})

	w.refusedWith("analyst", "analyst is held by alpha (it roams over alpha, beta), not by beta: a line for it is not carried on; "+
		"write it again, and it goes to alpha")
	assert.Equal(t, crew.Holder{Node: "alpha", Epoch: 2, Hop: "hop-2"}, w.roamHolderSeen("beta"), "a lower record told changes nothing")
}

// A roaming role writes from whichever node of its place holds it: alpha, whose record still names itself, takes a line in
// analyst's name from beta.
func TestARoamingRoleWritesFromAnyNodeOfItsPlace(t *testing.T) {
	body := linesCrew("%s", linesNodes, roamLinesRoles)
	w := newLinesWorld(t, body, body)

	w.roamHolderOn("beta", crew.Holder{Node: "beta", Epoch: 1, Hop: "hop-1"})

	out, err := w.on("beta", "analyst", "send", "dev", "a")
	require.NoError(t, err)
	assert.Contains(t, out, "a line for dev on alpha")

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	in := w.inbox("alpha", "dev")
	require.Len(t, in, 1)
	assert.True(t, strings.HasPrefix(in[0], "from analyst@beta: a"), in[0])
}

// A peer's hello tells its holder records; the ticker's roam beat takes a later one, and only a later one.
func TestTheHelloCarriesTheHolderRecordAndTheBeatTakesIt(t *testing.T) {
	body := linesCrew("%s", linesNodes, roamLinesRoles)
	w := newLinesWorld(t, body, body)

	hop := crew.Holder{Node: "beta", Epoch: 1, Hop: "hop-1"}
	w.roamHolderOn("beta", hop)

	_, err := w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	a := &app{App: &cli.App{CrewFile: w.fileA, Out: io.Discard, Err: io.Discard}}
	a.roamBeat()
	assert.Equal(t, hop, w.roamHolderSeen("alpha"))

	out, err := w.on("alpha", "", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "analyst (roams: alpha, beta; held by beta)")

	// A later hop alpha made itself is not undone by beta's older record.
	w.roamHolderOn("alpha", crew.Holder{Node: "alpha", Epoch: 2, Hop: "hop-2"})
	a.roamBeat()
	assert.Equal(t, crew.Holder{Node: "alpha", Epoch: 2, Hop: "hop-2"}, w.roamHolderSeen("alpha"))
}

// heardRoam hears only the nodes of the file, of this crew, for roles that roam here, above this node's epoch.
func TestHeardRoamHearsOnlyLaterRecordsOfThisCrew(t *testing.T) {
	c := loadSpread(t, "home: alpha\nnodes: {alpha: {}, beta: {}, gamma: {}}\nroles:\n  dispatcher: {}\n"+
		"  analyst: {place: [alpha, beta], roam: true}\n  ops: {place: [alpha, beta]}\n", "alpha")

	roam := func(crewKey string, rs ...mesh.RoamHolder) mesh.CrewHealth {
		return mesh.CrewHealth{Crew: crewKey, Roam: rs}
	}

	got := heardRoam(c, "acme", []mesh.Peer{
		peerWith("beta", roam("acme", mesh.RoamHolder{Role: "analyst", Holder: "beta", Epoch: 1}, mesh.RoamHolder{Role: "ops", Holder: "beta", Epoch: 4})),
		peerWith("gamma", roam("acme", mesh.RoamHolder{Role: "analyst", Holder: "alpha", Epoch: 0})),
		peerWith("gamma", roam("other", mesh.RoamHolder{Role: "analyst", Holder: "beta", Epoch: 7})),
		peerWith("delta", roam("acme", mesh.RoamHolder{Role: "analyst", Holder: "beta", Epoch: 9})),
		peerWith("alpha", roam("acme", mesh.RoamHolder{Role: "analyst", Holder: "beta", Epoch: 9})),
	})

	require.Len(t, got, 1)
	assert.Equal(t, "beta", got[0].from)
	assert.Equal(t, mesh.RoamHolder{Role: "analyst", Holder: "beta", Epoch: 1}, got[0].RoamHolder)
}

// On a node that does not hold it, a roaming role is refused by the owner's hand, naming the holder; ls says where it
// roams and who holds it, its JSON the holder.
func TestARoamingRoleIsAwayWhereItIsNotHeld(t *testing.T) {
	file := testCrew(t, "  analyst: {place: [alpha, beta], roam: true}\n  ops: {place: [alpha, beta]}\n"+spreadDecl)
	asNode(t, "alpha")

	c, err := crew.LoadFile(file)
	require.NoError(t, err)
	require.NoError(t, crew.WriteHolder(c.Layout(), "analyst", crew.Holder{Node: "beta", Epoch: 1, Hop: "hop-1"}))

	_, _, err = zm(t, file, "task", "new", "analyst", "read the threads")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "analyst is placed on beta (it roams over alpha, beta), not on this node (alpha)")
	assert.Zero(t, taskCount(t, file))

	out, _, err := zm(t, file, "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "analyst (roams: alpha, beta; held by beta)")
	assert.NotContains(t, out, "ops (")

	out, _, err = zm(t, file, "ls", "--json")
	require.NoError(t, err)

	var views []map[string]any
	require.NoError(t, json.Unmarshal([]byte(out), &views))

	for _, v := range views {
		switch v["role"] {
		case "analyst":
			assert.Equal(t, "beta", v["holder"])
			assert.Equal(t, true, v["away"])
		case "ops":
			assert.NotContains(t, v, "holder")
			assert.NotContains(t, v, "away")
		}
	}
}

// doctor and node ls say which node holds a roaming role, and what a peer of the crew told that differs.
func TestPlacementNotesSayWhoHoldsARoamingRole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "crew.yaml")
	require.NoError(t, os.WriteFile(path, []byte("home: alpha\nnodes: {alpha: {}, beta: {}, gamma: {}}\nroles:\n  dispatcher: {}\n"+
		"  analyst: {place: [alpha, beta], roam: true}\n"), 0o600))

	c, err := crew.LoadFor(path, "alpha")
	require.NoError(t, err)
	require.NoError(t, crew.WriteHolder(c.Layout(), "analyst", crew.Holder{Node: "beta", Epoch: 2, Hop: "hop-2"}))

	c, err = crew.LoadFor(path, "alpha")
	require.NoError(t, err)

	told := func(node string, h mesh.RoamHolder) mesh.Peer {
		return peerWith(node, mesh.CrewHealth{Crew: "acme", Roam: []mesh.RoamHolder{h}})
	}

	got := notesText(roamNotes(c, "acme", []mesh.Peer{
		told("beta", mesh.RoamHolder{Role: "analyst", Holder: "alpha", Epoch: 3}),
		told("gamma", mesh.RoamHolder{Role: "analyst", Holder: "alpha", Epoch: 2}),
		told("delta", mesh.RoamHolder{Role: "analyst", Holder: "alpha", Epoch: 9}),
	}))

	assert.Equal(t, []string{
		"ok: analyst roams over alpha, beta: held by beta (epoch 2, hop hop-2)",
		"warn: beta tells analyst is held by alpha at epoch 3, later than this node's: the ticker takes it at its next beat",
		"warn: gamma tells analyst is held by alpha at epoch 2, this node says beta: the next hop settles it",
	}, got)

	require.NoError(t, os.WriteFile(c.Layout().Roam("analyst"), []byte("{"), 0o600))

	c, err = crew.LoadFor(path, "alpha")
	require.NoError(t, err)
	assert.Contains(t, notesText(roamNotes(c, "acme", nil))[0], "warn: analyst roams over alpha, beta, and no node holds it")
}

// A crew whose roles do not say roam: true is the crew it was on main: a role placed on two nodes runs a copy on each, the
// hello and a line's body carry no record, ls says nothing of roaming, and nothing is written under roam/.
func TestACrewWithoutRoamIsAsItWas(t *testing.T) {
	body := linesCrew("%s", linesNodes, "  dev: {place: alpha}\n  analyst: {place: [alpha, beta]}\n")
	w := newLinesWorld(t, body, body)

	c, err := crew.LoadFile(w.fileA)
	require.NoError(t, err)
	assert.Empty(t, c.Roaming())
	assert.Nil(t, cli.RoamOf(c, "analyst"))

	// A copy on each node: the line from dev on alpha waits for alpha's own analyst, and goes nowhere.
	out, err := w.on("alpha", "dev", "send", "--when-idle", "analyst", "q")
	require.NoError(t, err)
	assert.NotContains(t, out, "on beta")
	assert.Len(t, w.inbox("alpha", "analyst"), 1)

	h, ok := cli.HealthOf(usage.Crew{Key: "acme", Path: w.fileA})
	require.True(t, ok)
	assert.Empty(t, h.Roam)

	raw, err := json.Marshal(h)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "roam")

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(t, err)
	(&app{App: &cli.App{CrewFile: w.fileA, Out: io.Discard, Err: io.Discard}}).roamBeat()

	out, err = w.on("alpha", "", "ls")
	require.NoError(t, err)
	assert.NotContains(t, out, "roams")

	for _, file := range []string{w.fileA, w.fileB} {
		assert.NoDirExists(t, filepath.Join(filepath.Dir(file), "roam"))
	}
}

// The one-holder rule wins over what a place list allows a copy on each node: a roaming role up here and on a peer is a
// double run in doctor's notes, and a commit's ask to start it (seat place add --up) on a node that does not hold it
// starts nothing and says where it is.
func TestOneHolderWinsOverAPlaceList(t *testing.T) {
	c := loadSpread(t, "home: alpha\nnodes: {alpha: {}, beta: {}}\nroles:\n  dispatcher: {}\n"+
		"  analyst: {place: [alpha, beta], roam: true}\n  ops: {place: [alpha, beta]}\n", "alpha")

	got := strings.Join(notesText(placementNotes(c, healthOfCrew("acme", "aa", "analyst", "ops"),
		[]mesh.Peer{peerWith("beta", healthOfCrew("acme", "aa", "analyst", "ops"))}, []string{"analyst", "ops"})), "\n")
	assert.Contains(t, got, "warn: analyst is up on this node and on beta: one role on two nodes")
	assert.NotContains(t, got, "ops is up on this node and on beta", "a copy on each node is no double run")

	file := testCrew(t, "  analyst: {place: [alpha, beta], roam: true}\n"+spreadDecl)
	asNode(t, "alpha")

	cr, err := crew.LoadFile(file)
	require.NoError(t, err)
	require.NoError(t, crew.WriteHolder(cr.Layout(), "analyst", crew.Holder{Node: "beta", Epoch: 1, Hop: "hop-1"}))

	a := &app{App: &cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard}}
	line := a.startAsked(crew.UpRequest{Commit: "0123456789abcdef", Role: "analyst", Node: "alpha"})
	assert.Equal(t, "crew file: commit 01234567 asks to start analyst here, and the file does not place it here (it is on beta "+
		"(it roams over alpha, beta))", line)
	assert.Empty(t, inboxOf(t, file, "analyst"), "no first line is queued for a role this node does not hold")
}
