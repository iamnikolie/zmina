package crew

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// roamFile is a crew over three nodes whose analyst roams over alpha and beta, and whose ops has a copy on each of them.
const roamFile = `name: acme
namespace: /ns
home: alpha
nodes:
  alpha: {}
  beta: {}
  gamma: {}
roles:
  dispatcher: {}
  analyst: {place: [alpha, beta], roam: true}
  ops: {place: [alpha, beta]}
  qa: {place: gamma}
`

// roamAt loads the file at path for node.
func roamAt(t *testing.T, path, node string) *Crew {
	t.Helper()
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	c, err := LoadFor(path, node)
	require.NoError(t, err)

	return c
}

func roamWarnings(c *Crew) []string {
	var out []string

	for _, w := range c.Warnings {
		if strings.Contains(w, "roam") {
			out = append(out, w)
		}
	}

	return out
}

// A roaming role runs on its holder alone: the first node of its place before any record, the record's node after one. Every
// other node of its place treats it as placed elsewhere, while a role with the same place and no roam has a copy on each.
func TestARoamingRoleRunsOnItsHolderAlone(t *testing.T) {
	path := write(t, roamFile)

	alpha, beta := roamAt(t, path, "alpha"), roamAt(t, path, "beta")
	assert.Empty(t, roamWarnings(alpha))
	assert.Equal(t, []string{"analyst"}, alpha.Roaming())

	an := alpha.Roles["analyst"]
	assert.True(t, alpha.Roams(an))
	assert.Equal(t, Holder{Node: "alpha"}, alpha.HolderOf(an))
	assert.True(t, alpha.PlacedHere(an))
	assert.False(t, beta.PlacedHere(beta.Roles["analyst"]))
	assert.Equal(t, "alpha", beta.PlacementOf(beta.Roles["analyst"]), "a line from beta goes to the holder")
	assert.Equal(t, "alpha (it roams over alpha, beta)", beta.WhereIs(beta.Roles["analyst"]))
	assert.Equal(t, []string{"analyst"}, filterNames(beta.AwayRoles(), "analyst", "ops"), "analyst is away on beta, ops is not")
	assert.True(t, beta.PlacedHere(beta.Roles["ops"]), "ops, with no roam, has its copy on beta")

	// The dispatcher stays on every node of the place: a hop does not start or end one.
	assert.Equal(t, []string{"alpha", "beta", "gamma"}, beta.DispatcherNodes())

	// The record moves it.
	require.NoError(t, WriteHolder(alpha.Layout(), "analyst", Holder{Node: "beta", Epoch: 1, Hop: "h-1"}))

	alpha, beta = roamAt(t, path, "alpha"), roamAt(t, path, "beta")
	assert.False(t, alpha.PlacedHere(alpha.Roles["analyst"]))
	assert.True(t, beta.PlacedHere(beta.Roles["analyst"]))
	assert.Equal(t, "beta", alpha.PlacementOf(alpha.Roles["analyst"]))
	assert.False(t, alpha.PlacedOn(alpha.Roles["analyst"], "alpha"))
	assert.True(t, alpha.MayHold(alpha.Roles["analyst"], "alpha"), "alpha is still in its place: it may hop back")
	assert.False(t, alpha.MayHold(alpha.Roles["analyst"], "gamma"))
	assert.Equal(t, Holder{Node: "beta", Epoch: 1, Hop: "h-1"}, alpha.HolderOf(alpha.Roles["analyst"]))
}

func filterNames(names []string, keep ...string) []string {
	var out []string

	for _, n := range names {
		for _, k := range keep {
			if n == k {
				out = append(out, n)
			}
		}
	}

	return out
}

// roam: true is refused, with a load warning, where it cannot be honoured, and the role then runs as its place says without
// it: the dispatcher, a pool, a role that is not claude, a place of fewer than two nodes, a crew with no nodes.
func TestRoamIsRefusedWhereItCannotBeHonoured(t *testing.T) {
	path := write(t, `name: acme
namespace: /ns
home: alpha
nodes:
  alpha: {}
  beta: {}
roles:
  dispatcher: {roam: true}
  pool: {place: [alpha, beta], roam: true, instances: 3}
  coder: {place: [alpha, beta], roam: true, runtime: codex}
  lone: {place: beta, roam: true}
  twice: {place: [beta, beta], roam: true}
watch:
  ci: {kind: gitlab-mr, every: 5m, gl_config: work, roam: true}
`)
	c := roamAt(t, path, "alpha")
	w := strings.Join(c.Warnings, "\n")

	assert.Contains(t, w, "role dispatcher: roam: true is ignored: the dispatcher runs on home")
	assert.Contains(t, w, "role pool: roam: true is ignored: a pool (instances: 3)")
	assert.Contains(t, w, "role coder: roam: true is ignored: runtime codex: only a claude role roams")
	assert.Contains(t, w, "role lone: roam: true is ignored: its place lists fewer than two nodes")
	assert.Contains(t, w, "role twice: roam: true is ignored: its place lists fewer than two nodes")
	assert.Contains(t, w, `unknown key "roam"`, "a watch has no roam: the key is warned of and ignored")
	assert.Empty(t, c.Roaming())

	// Refused, the place means what it always did: a copy on each node it lists.
	assert.True(t, c.PlacedHere(c.Roles["pool"]))
	assert.True(t, c.PlacedHere(c.Roles["coder"]))

	_, err := os.Stat(filepath.Join(filepath.Dir(path), "roam"))
	assert.ErrorIs(t, err, os.ErrNotExist, "nothing is written by a load")

	plain := roamAt(t, write(t, "name: acme\nnamespace: /ns\nroles:\n  dispatcher: {}\n  dev: {roam: true}\n"), "alpha")
	assert.Contains(t, strings.Join(plain.Warnings, "\n"), "role dev: roam: true is ignored: roam: has no meaning without nodes:")
	assert.True(t, plain.PlacedHere(plain.Roles["dev"]))
}

// A holder record that does not read, or that names a node the role's place does not list, fails closed: the role runs on
// no node, and the load says why. Guessing could start it on two.
func TestAHolderRecordThatCannotBeTrustedRunsTheRoleNowhere(t *testing.T) {
	path := write(t, roamFile)
	l := Layout{Dir: filepath.Dir(path)}

	require.NoError(t, os.MkdirAll(filepath.Dir(l.Roam("analyst")), 0o700))
	require.NoError(t, os.WriteFile(l.Roam("analyst"), []byte("{not json"), 0o600))

	for _, node := range []string{"alpha", "beta"} {
		c := roamAt(t, path, node)
		assert.False(t, c.PlacedHere(c.Roles["analyst"]), node)
		assert.Contains(t, strings.Join(c.Warnings, "\n"), "role analyst roams, but its holder record does not read")
		assert.Equal(t, "no node (it roams over alpha, beta)", c.WhereIs(c.Roles["analyst"]))
	}

	require.NoError(t, WriteHolder(l, "analyst", Holder{Node: "gamma", Epoch: 4}))

	c := roamAt(t, path, "alpha")
	assert.False(t, c.PlacedHere(c.Roles["analyst"]))
	assert.Equal(t, int64(4), c.HolderOf(c.Roles["analyst"]).Epoch, "the epoch is kept: the next flip is above it")
	assert.Contains(t, strings.Join(c.Warnings, "\n"), "its holder record names gamma, which its place (alpha, beta) does not list")

	assert.Error(t, WriteHolder(l, "analyst", Holder{Node: "../x", Epoch: 1}), "a record is checked before it is written")
	assert.Error(t, WriteHolder(l, "analyst", Holder{Node: "beta", Epoch: -1}))
	assert.Error(t, WriteHolder(l, "analyst", Holder{Node: "beta", Epoch: 1, Hop: "a b"}))
}

// A crew with no roam: true places its roles exactly as before: a list is a copy on each node, the bare name is this node's
// copy, nothing is read from or written to roam/, and no warning names roam.
func TestACrewWithoutRoamPlacesAsBefore(t *testing.T) {
	body := strings.Replace(roamFile, "analyst: {place: [alpha, beta], roam: true}", "analyst: {place: [alpha, beta]}", 1)
	path := write(t, body)

	// A stray record is not read for a role that does not roam.
	require.NoError(t, WriteHolder(Layout{Dir: filepath.Dir(path)}, "analyst", Holder{Node: "gamma", Epoch: 9}))

	for _, node := range []string{"alpha", "beta"} {
		c := roamAt(t, path, node)
		an := c.Roles["analyst"]

		assert.Empty(t, roamWarnings(c), node)
		assert.Empty(t, c.Roaming())
		assert.False(t, c.Roams(an))
		assert.Equal(t, Holder{}, c.HolderOf(an))
		assert.True(t, c.PlacedHere(an), node)
		assert.True(t, c.PlacedOn(an, "alpha") && c.PlacedOn(an, "beta"))
		assert.Equal(t, node, c.PlacementOf(an))
		assert.Equal(t, "alpha, beta", c.WhereIs(an))
		assert.False(t, c.MayHold(an, node), "only a roaming role may hold")
	}

	g := roamAt(t, path, "gamma")
	assert.Equal(t, "alpha", g.PlacementOf(g.Roles["analyst"]), "from a node it is not on: the first of its list")
	assert.Equal(t, []string{"alpha", "beta", "gamma"}, g.DispatcherNodes())
}
