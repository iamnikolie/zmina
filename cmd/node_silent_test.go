package cmd

import (
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// silentWorld is the push world (alpha, the owner's node, with the crews default and ops; beta a peer), and beta's address-book entry saying how its crews stood when last met: ops beat 2 min before, site 3h
// before, old stopped.
func silentWorld(t *testing.T, met time.Duration) string {
	t.Helper()

	w := newPushWorld(t)
	file := crewPathOf(t, "default")

	me, err := mesh.Open(localnode.MeshDir())
	require.NoError(t, err)

	cert := w.cert
	at := time.Now().Add(-met)

	require.NoError(t, me.UpdatePeers(func(ps []mesh.Peer) []mesh.Peer {
		return append(ps[:0], mesh.Peer{Name: "beta", Cert: &cert, CrewsAt: at, Crews: []mesh.CrewHealth{
			{Crew: "ops", TickAge: 120}, {Crew: "site", TickAge: 3 * 3600}, {Crew: "old", TickAge: 9 * 3600, Stopped: 9 * 3600}}})
	}))

	return file
}

// A crew of a peer whose ticker has not beaten for over 10 min is warned of by node ls and doctor; one that beats, or is stopped,
// is not. The time since the peer was last met counts: a node out of reach tells nothing newer.
func TestSilentPeerCrewIsWarnedOfInNodeLsAndDoctor(t *testing.T) {
	file := silentWorld(t, time.Minute)

	out, _, err := zm(t, file, "node", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "site [warn: no ticker beat for 3h]")
	assert.Contains(t, out, "old [stopped 9h ago]", "a stopped crew is not silent")
	assert.NotContains(t, out, "ops [", "a crew that beats has nothing said")

	out, _, _ = zm(t, file, "doctor")
	assert.Contains(t, out, "beta/site: no ticker beat for 3h (a ticker that died, or a node out of reach; zmina node ls)")
	assert.NotContains(t, out, "beta/ops: no ticker beat")
	assert.NotContains(t, out, "beta/old: no ticker beat")

	// beta not met for 20 min: ops's 2 min old beat is 22 min old by now.
	file = silentWorld(t, 20*time.Minute)

	out, _, err = zm(t, file, "node", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "ops [warn: no ticker beat for 22m]")
}
