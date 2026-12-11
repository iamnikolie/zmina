package board

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A peer's roles offer no session to start from this page, whatever the peer's own page would offer, and the peer's cached
// snapshot is not changed by it.
func TestAPeersRolesOfferNoSessionHere(t *testing.T) {
	peer := Snapshot{Crews: []CrewView{{Key: "ops", Roles: []Role{
		{Instances: 3, NextCopy: "dev#2"},
		{Instances: 1, CanUp: "ops is already up"},
		{},
	}}}}

	var snap Snapshot

	MergePeer(&snap, peer, "box", false)

	got := snap.Crews[0].Roles
	assert.Equal(t, "box/ops", snap.Crews[0].Key)
	assert.Equal(t, []Role{
		{Instances: 3, CanUp: NotHereYet},
		{Instances: 1, CanUp: NotHereYet},
		{},
	}, got)
	assert.Equal(t, "dev#2", peer.Crews[0].Roles[0].NextCopy, "the cached snapshot is the peer's own")
}
