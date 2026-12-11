package crew

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A twin role runs a copy on each node of its place, as a plain list does, and its stream goes from each to the others.
func TestATwinRoleRunsACopyOnEachNodeOfItsPlace(t *testing.T) {
	path := write(t, `name: acme
namespace: /ns
home: alpha
nodes:
  alpha: {}
  beta: {}
  gamma: {}
roles:
  dispatcher: {}
  analyst: {place: [alpha, beta, gamma], twin: true}
  ops: {place: [alpha, beta]}
`)

	alpha, beta := roamAt(t, path, "alpha"), roamAt(t, path, "beta")
	for _, w := range alpha.Warnings {
		assert.NotContains(t, w, "twin")
	}

	assert.Equal(t, []string{"analyst"}, alpha.Twinned())
	assert.True(t, alpha.PlacedHere(alpha.Roles["analyst"]))
	assert.True(t, beta.PlacedHere(beta.Roles["analyst"]))
	assert.Equal(t, []string{"beta", "gamma"}, alpha.TwinPeers(alpha.Roles["analyst"]))
	assert.Equal(t, []string{"alpha", "gamma"}, beta.TwinPeers(beta.Roles["analyst"]))
	assert.False(t, alpha.Twins(alpha.Roles["ops"]))
	assert.Empty(t, alpha.TwinPeers(alpha.Roles["ops"]))

	_, err := os.Stat(filepath.Join(filepath.Dir(path), "twin"))
	assert.ErrorIs(t, err, os.ErrNotExist, "nothing is written by a load")
}

// twin: true is refused, with a load warning, where it cannot be honoured, and the role then runs as its place says without it.
func TestTwinIsRefusedWhereItCannotBeHonoured(t *testing.T) {
	path := write(t, `name: acme
namespace: /ns
home: alpha
nodes:
  alpha: {}
  beta: {}
roles:
  dispatcher: {twin: true}
  pool: {place: [alpha, beta], twin: true, instances: 3}
  coder: {place: [alpha, beta], twin: true, runtime: codex}
  lone: {place: beta, twin: true}
  twice: {place: [beta, beta], twin: true}
  both: {place: [alpha, beta], twin: true, roam: true}
  typed: {place: [alpha, beta], twin: true, delivery: tmux}
`)
	c := roamAt(t, path, "alpha")
	w := strings.Join(c.Warnings, "\n")

	assert.Contains(t, w, "role dispatcher: twin: true is ignored: the dispatcher runs on home")
	assert.Contains(t, w, "role pool: twin: true is ignored: a pool (instances: 3)")
	assert.Contains(t, w, "role coder: twin: true is ignored: runtime codex: only a claude role has a twin")
	assert.Contains(t, w, "role lone: twin: true is ignored: its place lists fewer than two nodes")
	assert.Contains(t, w, "role twice: twin: true is ignored: its place lists fewer than two nodes")
	assert.Contains(t, w, "role both: twin: true is ignored: roam: true runs one copy at a time")
	assert.Contains(t, w, "role typed: twin: true is ignored: its lines are typed")
	assert.Empty(t, c.Twinned())
	assert.Equal(t, []string{"both"}, c.Roaming(), "the roam it sits beside is taken as it would be alone")

	// Refused, the place means what it always did: a copy on each node it lists.
	assert.True(t, c.PlacedHere(c.Roles["pool"]))
	assert.True(t, c.PlacedHere(c.Roles["typed"]))

	plain := roamAt(t, write(t, "name: acme\nnamespace: /ns\nroles:\n  dispatcher: {}\n  dev: {twin: true}\n"), "alpha")
	assert.Contains(t, strings.Join(plain.Warnings, "\n"), "role dev: twin: true is ignored: twin: has no meaning without nodes:")
	assert.Empty(t, plain.Twinned())
}

// A temporary role is refused too: it is this node's alone.
func TestTwinOfATemporaryRoleIsRefused(t *testing.T) {
	c := roamAt(t, write(t, roamFile), "alpha")
	r := &Role{Name: "tmp", Runtime: "claude", Twin: true, temp: true, Place: Places{"alpha", "beta"}}

	assert.Contains(t, c.twinRefusal(r), "a temporary role is this node's alone")
}
