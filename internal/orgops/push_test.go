package orgops

import (
	"crypto/ed25519"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
)

// What a node keeps of a push: the owner's declaration of the organization named, above the rev held. Anything else is refused or
// answered, and nothing is written.
func TestKeepOrgOnTheTargetNode(t *testing.T) {
	owner, key, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)

	store := org.Store{Dir: t.TempDir()}

	decl := func(rev int64, sign ed25519.PrivateKey, crews map[string]org.Crew) []byte {
		d := org.Declaration{V: org.Version, Name: "acme", Rev: rev, Home: "alpha", Crews: crews}
		d.Sign(sign)
		raw, err := d.Encode()
		require.NoError(t, err)

		return raw
	}

	two := map[string]org.Crew{"web": {Nodes: []string{"alpha"}}, "office": {Nodes: []string{"beta"}}}

	res, _, err := KeepOrg(store, owner, "acme", decl(2, key, two))
	require.NoError(t, err)
	assert.Equal(t, mesh.OrgPutResult{Status: mesh.OrgPutDone, Rev: 2, Line: "declaration kept"}, res)

	res, _, err = KeepOrg(store, owner, "acme", decl(2, key, two))
	require.NoError(t, err)
	assert.Equal(t, mesh.OrgPutSame, res.Status)

	// A lower rev, or the same rev saying something else: the node keeps what it holds.
	for _, raw := range [][]byte{decl(1, key, two), decl(2, key, map[string]org.Crew{"web": {Nodes: []string{"alpha"}}})} {
		res, _, err = KeepOrg(store, owner, "acme", raw)
		require.NoError(t, err)
		assert.Equal(t, mesh.OrgPutHeld, res.Status)
		assert.Equal(t, int64(2), res.Rev)
	}

	_, other, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)

	_, _, err = KeepOrg(store, owner, "acme", decl(3, other, two))
	require.ErrorContains(t, err, "not signed by this node's owner")

	_, _, err = KeepOrg(store, owner, "other", decl(3, key, two))
	require.ErrorContains(t, err, "of organization acme, not other")

	_, _, err = KeepOrg(store, owner, "acme", []byte(`{"v": 2, "name": "acme"}`))
	require.ErrorContains(t, err, "v 2")

	// The revocation rev: a crew dropped is out on this node.
	res, d, err := KeepOrg(store, owner, "acme", decl(3, key, map[string]org.Crew{"web": {Nodes: []string{"alpha"}}}))
	require.NoError(t, err)
	assert.Equal(t, int64(2), res.Was)
	assert.Error(t, org.Member(d, org.Side{Crew: "office", Node: "beta", Says: "acme", Read: true}))

	held, err := store.Load("acme", owner)
	require.NoError(t, err)
	assert.Equal(t, int64(3), held.Rev)
}
