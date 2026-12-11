package shift

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
)

// roamYAML is a crew over three nodes whose analyst roams over alpha and beta; ops has a copy on each of them, qa runs on
// gamma alone.
const roamYAML = `namespace: /ns
claude: claude
home: alpha
nodes:
  alpha: {}
  beta: {}
  gamma: {}
roles:
  dispatcher:
    boot: read d and boot
  analyst:
    place: [alpha, beta]
    roam: true
    keep: always
  ops:
    place: [alpha, beta]
    keep: always
  qa:
    place: gamma
`

// roamReload reads the crew file again for node, as the next command there would.
func roamReload(t *testing.T, f fix, node string) {
	t.Helper()

	c, err := crew.LoadFor(f.s.Crew.Path, node)
	require.NoError(t, err)

	f.s.Crew = c
}

// A flip makes the node the holder with the epoch one above, writes the record and logs it; this node, as loaded, follows
// it at once, and the next load reads it from the file.
func TestFlipHolderMovesTheRoleWithTheNextEpoch(t *testing.T) {
	f, _ := placedFixture(t, roamYAML, "alpha")

	h, ok, err := f.s.Holder("analyst")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, crew.Holder{Node: "alpha"}, h, "before any record: the first node of its place, epoch 0")
	assert.NoFileExists(t, f.s.Crew.Layout().Roam("analyst"), "reading writes nothing")

	next, err := f.s.FlipHolder("analyst", "beta", "hop-1")
	require.NoError(t, err)
	assert.Equal(t, crew.Holder{Node: "beta", Epoch: 1, Hop: "hop-1"}, next)

	raw, err := os.ReadFile(f.s.Crew.Layout().Roam("analyst"))
	require.NoError(t, err)

	var onDisk crew.Holder
	require.NoError(t, json.Unmarshal(raw, &onDisk))
	assert.Equal(t, next, onDisk)

	assert.False(t, f.s.Crew.PlacedHere(f.s.Crew.Roles["analyst"]), "alpha, as loaded, follows the flip")
	assert.Equal(t, 1, eventsOf(f, "roam-holder"))
	assert.Contains(t, eventDetails(f, "roam-holder"), "beta holds it now (epoch 1, hop hop-1; was alpha)")

	back, err := f.s.FlipHolder("analyst", "alpha", "hop-2")
	require.NoError(t, err)
	assert.Equal(t, crew.Holder{Node: "alpha", Epoch: 2, Hop: "hop-2"}, back)

	roamReload(t, f, "beta")
	assert.Equal(t, back, f.s.Crew.HolderOf(f.s.Crew.Roles["analyst"]), "the next load reads the record")
}

// A flip is refused for a role that does not roam, a node the place does not list or the file does not know, a hop id that
// is not a plain word, and the node that holds it already; a refusal writes nothing.
func TestFlipHolderRefusals(t *testing.T) {
	f, _ := placedFixture(t, roamYAML, "alpha")

	for _, c := range []struct{ role, node, hop, want string }{
		{"ops", "beta", "h", "ops does not roam"},
		{"nobody", "beta", "h", "nobody"},
		{"analyst", "gamma", "h", "analyst roams over alpha, beta, not gamma"},
		{"analyst", "delta", "h", "analyst roams over alpha, beta, not delta"},
		{"analyst", "alpha", "h", "analyst is held by alpha already (epoch 0)"},
		{"analyst", "beta", "two words", "not a plain id"},
	} {
		_, err := f.s.FlipHolder(c.role, c.node, c.hop)
		require.Error(t, err, c)
		assert.Contains(t, err.Error(), c.want, c)
	}

	assert.NoFileExists(t, f.s.Crew.Layout().Roam("analyst"))
	assert.Zero(t, eventsOf(f, "roam-holder"))
	assert.Equal(t, "alpha", f.s.Crew.HolderOf(f.s.Crew.Roles["analyst"]).Node)

	_, ok, err := f.s.Holder("ops")
	require.NoError(t, err)
	assert.False(t, ok, "a role that does not roam has no holder")
}

// A record a peer told is taken only when it is later than this node's and comes from another node of the crew, naming a
// node of the role's place; anything else changes nothing.
func TestAdoptHolderTakesOnlyALaterRecordFromThisCrew(t *testing.T) {
	f, _ := placedFixture(t, roamYAML, "alpha")

	_, err := f.s.FlipHolder("analyst", "beta", "hop-1")
	require.NoError(t, err)

	for _, c := range []struct {
		name, from string
		told       crew.Holder
	}{
		{"an equal epoch", "beta", crew.Holder{Node: "alpha", Epoch: 1, Hop: "hop-x"}},
		{"a lower epoch", "beta", crew.Holder{Node: "alpha", Epoch: 0}},
		{"a peer outside the crew", "outsider", crew.Holder{Node: "alpha", Epoch: 9, Hop: "hop-9"}},
		{"no sender", "", crew.Holder{Node: "alpha", Epoch: 9, Hop: "hop-9"}},
		{"this node itself", "alpha", crew.Holder{Node: "alpha", Epoch: 9, Hop: "hop-9"}},
		{"a holder outside the place", "beta", crew.Holder{Node: "gamma", Epoch: 9, Hop: "hop-9"}},
		{"a holder the file does not know", "beta", crew.Holder{Node: "delta", Epoch: 9, Hop: "hop-9"}},
		{"a hop that is no plain id", "beta", crew.Holder{Node: "alpha", Epoch: 9, Hop: "a b"}},
		{"a negative epoch", "beta", crew.Holder{Node: "alpha", Epoch: -1}},
	} {
		took, err := f.s.AdoptHolder("analyst", c.from, c.told)
		require.NoError(t, err, c.name)
		assert.False(t, took, c.name)
	}

	assert.Equal(t, crew.Holder{Node: "beta", Epoch: 1, Hop: "hop-1"}, f.s.Crew.HolderOf(f.s.Crew.Roles["analyst"]))

	took, err := f.s.AdoptHolder("ops", "beta", crew.Holder{Node: "alpha", Epoch: 9})
	require.NoError(t, err)
	assert.False(t, took, "a role that does not roam takes nothing")

	// A later one, from gamma: any node of the crew file may tell it, not only a node of the place.
	later := crew.Holder{Node: "alpha", Epoch: 3, Hop: "hop-3"}
	took, err = f.s.AdoptHolder("analyst", "gamma", later)
	require.NoError(t, err)
	assert.True(t, took)
	assert.Equal(t, later, f.s.Crew.HolderOf(f.s.Crew.Roles["analyst"]))
	assert.True(t, f.s.Crew.PlacedHere(f.s.Crew.Roles["analyst"]))
	assert.Contains(t, eventDetails(f, "roam-holder"), "alpha holds it now (epoch 3, hop hop-3), as gamma told; was beta (epoch 1)")

	roamReload(t, f, "alpha")
	assert.Equal(t, later, f.s.Crew.HolderOf(f.s.Crew.Roles["analyst"]), "the record was written")
}

// The record is read again under the lock: a later record another process wrote since this crew was loaded is not
// overwritten by an older one told, and a flip counts from the file's epoch, not the loaded one.
func TestRoamRecordIsReadAgainBeforeItIsWritten(t *testing.T) {
	f, _ := placedFixture(t, roamYAML, "alpha")

	require.NoError(t, crew.WriteHolder(f.s.Crew.Layout(), "analyst", crew.Holder{Node: "beta", Epoch: 5, Hop: "hop-5"}))

	took, err := f.s.AdoptHolder("analyst", "beta", crew.Holder{Node: "alpha", Epoch: 4, Hop: "hop-4"})
	require.NoError(t, err)
	assert.False(t, took, "the file says 5 although the crew was loaded at 0")

	next, err := f.s.FlipHolder("analyst", "alpha", "hop-6")
	require.NoError(t, err)
	assert.Equal(t, int64(6), next.Epoch)
}

// Only the holder starts a roaming role: on any other node of its place every way of starting it is refused with a line
// that names the holder, and the ticker leaves it down, while a role placed on both nodes without roam starts on each.
func TestOnlyTheHolderStartsARoamingRole(t *testing.T) {
	alpha, _ := placedFixture(t, roamYAML, "alpha")
	require.NoError(t, crew.WriteHolder(alpha.s.Crew.Layout(), "analyst", crew.Holder{Node: "beta", Epoch: 1, Hop: "hop-1"}))
	roamReload(t, alpha, "alpha")

	for _, start := range []func(string) error{
		alpha.s.Up,
		func(r string) error { return alpha.s.UpWith(r, UpOptions{Fresh: true}) },
		func(r string) error { return alpha.s.UpWith(r, UpOptions{Auto: true}) },
		func(r string) error { return alpha.s.UpHanding(r, UpOptions{}) },
	} {
		err := start("analyst")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "analyst is placed on beta (it roams over alpha, beta), not on this node (alpha)")
		assert.Contains(t, err.Error(), "zmina attach beta analyst")
	}

	alpha.s.Tick()
	assert.NotContains(t, alpha.tm.starts, "analyst")
	assert.Contains(t, alpha.tm.starts, "ops")
	assert.True(t, alpha.s.State.Role("analyst").Started.IsZero())

	beta, _ := placedFixture(t, roamYAML, "beta")
	require.NoError(t, crew.WriteHolder(beta.s.Crew.Layout(), "analyst", crew.Holder{Node: "beta", Epoch: 1, Hop: "hop-1"}))
	roamReload(t, beta, "beta")
	beta.s.Tick()
	assert.Contains(t, beta.tm.starts, "analyst")
	assert.Contains(t, beta.tm.starts, "ops")
}

// The view tells the holder of a roaming role, "-" when no node holds it (the record does not read), and nothing for a role
// that does not roam.
func TestTheViewTellsTheHolder(t *testing.T) {
	f, _ := placedFixture(t, roamYAML, "alpha")

	views := map[string]View{}
	for _, v := range f.s.Views() {
		views[v.Role] = v
	}

	assert.Equal(t, "alpha", views["analyst"].Holder)
	assert.Equal(t, "alpha, beta", views["analyst"].Place)
	assert.False(t, views["analyst"].Away)
	assert.Empty(t, views["ops"].Holder)

	require.NoError(t, os.MkdirAll(f.s.Crew.Layout().Dir+"/roam", 0o700))
	require.NoError(t, os.WriteFile(f.s.Crew.Layout().Roam("analyst"), []byte("{not json"), 0o600))
	roamReload(t, f, "alpha")

	for _, v := range f.s.Views() {
		if v.Role == "analyst" {
			assert.Equal(t, "-", v.Holder)
			assert.True(t, v.Away, "a role no node holds runs nowhere")
		}
	}

	_, err := f.s.FlipHolder("analyst", "beta", "hop-1")
	require.Error(t, err, "a record that does not read is not flipped over blindly")
}
