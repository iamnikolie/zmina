package org

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func key(t *testing.T) ed25519.PrivateKey {
	t.Helper()

	_, k, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)

	return k
}

func pub(k ed25519.PrivateKey) ed25519.PublicKey { return k.Public().(ed25519.PublicKey) }

// acme is the organization of the tests: crew web on alpha, crew office on alpha and beta, home alpha.
func acme(rev int64) Declaration {
	return Declaration{V: Version, Name: "acme", Rev: rev, Home: "alpha", Crews: map[string]Crew{
		"web":    {Nodes: []string{"alpha"}},
		"office": {Nodes: []string{"alpha", "beta"}},
	}}
}

func signed(d Declaration, k ed25519.PrivateKey) Declaration {
	d.Sign(k)

	return d
}

func TestOwnerSignedDeclarationLoads(t *testing.T) {
	owner := key(t)
	s := Store{Dir: t.TempDir()}

	prev, err := s.Put(signed(acme(1), owner), pub(owner))
	require.NoError(t, err)
	assert.Zero(t, prev)

	d, err := s.Load("acme", pub(owner))
	require.NoError(t, err)
	assert.Equal(t, int64(1), d.Rev)
	assert.True(t, d.Binds("office", "beta"))
	assert.False(t, d.Binds("web", "beta"))
	assert.Equal(t, []string{"alpha", "beta"}, d.Nodes())
	assert.Equal(t, "organization acme rev 1: home alpha; office on alpha, beta; web on alpha", d.Describe())

	info, err := os.Stat(s.Path("acme"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	names, err := s.Names()
	require.NoError(t, err)
	assert.Equal(t, []string{"acme"}, names)
}

// A declaration signed by any key but the owner's (a node's, a role's that took one) is refused, put or found on disk.
func TestDeclarationNotSignedByTheOwnerIsRefused(t *testing.T) {
	owner, other := key(t), key(t)
	s := Store{Dir: t.TempDir()}

	_, err := s.Put(signed(acme(1), other), pub(owner))
	require.ErrorContains(t, err, "not signed by this node's owner")
	assert.NoFileExists(t, s.Path("acme"))

	raw, err := signed(acme(1), other).Encode()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(s.Path("acme")), 0o700))
	require.NoError(t, os.WriteFile(s.Path("acme"), raw, 0o600))

	_, err = s.Load("acme", pub(owner))
	require.ErrorContains(t, err, "not signed by this node's owner")

	// The owner's own declaration is not laid over one that does not count: it is looked at first.
	_, err = s.Put(signed(acme(2), owner), pub(owner))
	require.ErrorContains(t, err, "not taken over unread")
}

// Any change of what is signed, a node added to a crew included, breaks the signature.
func TestAlteredDeclarationIsRefused(t *testing.T) {
	owner := key(t)
	d := signed(acme(1), owner)
	d.Crews["web"] = Crew{Nodes: []string{"alpha", "gamma"}}

	require.ErrorContains(t, d.Verify(pub(owner)), "not signed")

	// The order a file lists nodes in is not what is signed.
	e := signed(acme(1), owner)
	e.Crews["office"] = Crew{Nodes: []string{"beta", "alpha"}}
	require.NoError(t, e.Verify(pub(owner)))
}

func TestLowerOrEqualRevIsRefused(t *testing.T) {
	owner := key(t)
	s := Store{Dir: t.TempDir()}

	_, err := s.Put(signed(acme(3), owner), pub(owner))
	require.NoError(t, err)

	for _, rev := range []int64{2, 3} {
		_, err = s.Put(signed(acme(rev), owner), pub(owner))

		var re *RevError
		require.ErrorAs(t, err, &re, "rev %d", rev)
		assert.Equal(t, int64(3), re.Have)
	}

	prev, err := s.Put(signed(acme(4), owner), pub(owner))
	require.NoError(t, err)
	assert.Equal(t, int64(3), prev)
}

func TestUnknownVersionIsRefused(t *testing.T) {
	owner := key(t)

	d := acme(1)
	d.V = 2
	d.Sign(owner)

	raw, err := json.Marshal(d)
	require.NoError(t, err)

	_, err = Decode(raw)
	require.ErrorContains(t, err, "v 2: this zmina reads v 1 only")

	_, err = Decode([]byte(`{"name":"acme","rev":1,"home":"alpha","crews":{},"sig":""}`))
	require.ErrorContains(t, err, "no v")

	s := Store{Dir: t.TempDir()}
	_, err = s.Put(d, pub(owner))
	require.ErrorContains(t, err, "reads v 1 only")
}

// Decoding is strict: an unknown or missing field, or anything after the object, is refused.
func TestDecodeIsStrict(t *testing.T) {
	owner := key(t)

	good, err := signed(acme(1), owner).Encode()
	require.NoError(t, err)

	d, err := Decode(good)
	require.NoError(t, err)
	require.NoError(t, d.Verify(pub(owner)))

	var m map[string]any
	require.NoError(t, json.Unmarshal(good, &m))

	extra := map[string]any{"admin": true}
	maps.Copy(extra, m)

	raw, err := json.Marshal(extra)
	require.NoError(t, err)

	_, err = Decode(raw)
	require.ErrorContains(t, err, "unknown field")

	delete(m, "home")
	raw, err = json.Marshal(m)
	require.NoError(t, err)

	_, err = Decode(raw)
	require.ErrorContains(t, err, "no home")

	_, err = Decode(append(good, []byte(`{"v":1}`)...))
	require.ErrorContains(t, err, "after top-level value")
}

func TestCheck(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(d *Declaration)
		want string
	}{
		{"rev 0", func(d *Declaration) { d.Rev = 0 }, "rev starts at 1"},
		{"bad name", func(d *Declaration) { d.Name = "../x" }, "organization name"},
		{"home elsewhere", func(d *Declaration) { d.Home = "gamma" }, "home gamma is not a node of any of its crews"},
		{"crew with no node", func(d *Declaration) { d.Crews["web"] = Crew{} }, "lists no node"},
		{"node twice", func(d *Declaration) { d.Crews["web"] = Crew{Nodes: []string{"alpha", "alpha"}} }, "twice"},
		{"bad node", func(d *Declaration) { d.Crews["web"] = Crew{Nodes: []string{"a/b"}} }, "not a node name"},
		{"bad crew", func(d *Declaration) { d.Crews["a b"] = Crew{Nodes: []string{"alpha"}} }, "crew name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := acme(1)
			tc.edit(&d)
			require.ErrorContains(t, d.Check(), tc.want)
		})
	}

	// An organization revoked whole lists no crews and keeps its home.
	d := acme(2)
	d.Crews = map[string]Crew{}
	require.NoError(t, d.Check())
}

// A declaration names the organization its directory is: one moved under another name opens nothing.
func TestDeclarationUnderAnotherNameIsRefused(t *testing.T) {
	owner := key(t)
	s := Store{Dir: t.TempDir()}

	raw, err := signed(acme(1), owner).Encode()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(s.Dir, "other"), 0o700))
	require.NoError(t, os.WriteFile(s.Path("other"), raw, 0o600))

	_, err = s.Load("other", pub(owner))
	require.ErrorContains(t, err, "declares organization acme, not other")
}

// A revocation is a new rev that no longer lists the crew: it stops standing in the organization, and nothing opens to it.
func TestRevocationRevDropsACrew(t *testing.T) {
	owner := key(t)
	s := Store{Dir: t.TempDir()}

	_, err := s.Put(signed(acme(1), owner), pub(owner))
	require.NoError(t, err)

	web := Side{Crew: "web", Node: "alpha", Says: "acme", Read: true}
	office := Side{Crew: "office", Node: "alpha", Says: "acme", Read: true}

	d, err := s.Load("acme", pub(owner))
	require.NoError(t, Admit("acme", d, err, web, office))

	revoked := acme(2)
	delete(revoked.Crews, "web")
	_, err = s.Put(signed(revoked, owner), pub(owner))
	require.NoError(t, err)

	d, err = s.Load("acme", pub(owner))
	require.ErrorContains(t, Admit("acme", d, err, web, office), "rev 2 does not list crew web")
	require.ErrorContains(t, Admit("acme", d, err, office, web), "rev 2 does not list crew web")

	// Emptying crews revokes the whole organization.
	empty := acme(3)
	empty.Crews = map[string]Crew{}
	_, err = s.Put(signed(empty, owner), pub(owner))
	require.NoError(t, err)

	d, err = s.Load("acme", pub(owner))
	require.NoError(t, err)
	assert.Equal(t, "organization acme rev 3: no crews (revoked); home alpha", d.Describe())
	require.ErrorContains(t, Admit("acme", d, err, office, office), "does not list crew office")

	// The old rev, still signed by the owner, does not come back.
	_, err = s.Put(signed(acme(1), owner), pub(owner))
	require.Error(t, err)
}

// One-sided evidence opens nothing: org: in the crew file with no declaration held, or a declaration listing a crew whose file
// does not say org:.
func TestOneSidedMembershipOpensNothing(t *testing.T) {
	owner := key(t)
	s := Store{Dir: t.TempDir()}

	web := Side{Crew: "web", Node: "alpha", Says: "acme", Read: true}
	office := Side{Crew: "office", Node: "alpha", Says: "acme", Read: true}

	d, err := s.Load("acme", pub(owner))
	require.ErrorContains(t, Admit("acme", d, err, web, office), "holds no declaration of organization acme")

	_, err = s.Standing(pub(owner), "web", "alpha", "acme")
	require.ErrorContains(t, err, "holds no declaration")

	_, err = s.Put(signed(acme(1), owner), pub(owner))
	require.NoError(t, err)

	d, err = s.Load("acme", pub(owner))
	require.NoError(t, err)

	silent := Side{Crew: "office", Node: "alpha", Read: true}
	require.ErrorContains(t, Admit("acme", d, nil, web, silent), "crew office's file says no org:")
	require.ErrorContains(t, Admit("acme", d, nil, silent, web), "crew office's file says no org:")
	require.ErrorContains(t, Admit("", d, nil, web, silent), "in no organization")

	_, err = s.Standing(pub(owner), "office", "alpha", "")
	require.Error(t, err)

	_, err = s.Standing(pub(owner), "web", "alpha", "acme")
	require.NoError(t, err)
}

// A node the owner certified, but that the declaration does not bind to a crew, does not speak for it.
func TestUnboundNodeClaimingACrewIsRejected(t *testing.T) {
	owner := key(t)
	d := signed(acme(1), owner)

	// office received on beta; a sender on another node is taken on the envelope's node and crew.
	office := Side{Crew: "office", Node: "beta", Says: "acme", Read: true}

	require.NoError(t, Admit("acme", d, nil, Side{Crew: "web", Node: "alpha"}, office))
	require.ErrorContains(t, Admit("acme", d, nil, Side{Crew: "web", Node: "gamma"}, office),
		"binds crew web to alpha, not to node gamma")
	require.ErrorContains(t, Admit("acme", d, nil, Side{Crew: "office", Node: "gamma"}, office), "not to node gamma")
}

// Admit runs where the line is received: the receiving crew's file must have been read there, and a sender's on the same node too.
// Missing evidence opens nothing, even when the declaration lists both crews.
func TestUnreadEvidenceOpensNothing(t *testing.T) {
	d := signed(acme(1), key(t))

	web := Side{Crew: "web", Node: "alpha", Says: "acme", Read: true}
	office := Side{Crew: "office", Node: "alpha", Says: "acme", Read: true}

	require.NoError(t, Admit("acme", d, nil, web, office))

	require.ErrorContains(t, Admit("acme", d, nil, web, Side{Crew: "office", Node: "alpha"}), "crew office's file was not read on this node")
	require.ErrorContains(t, Admit("acme", d, nil, web, Side{Crew: "office", Node: "alpha", Says: "acme"}), "was not read")

	require.ErrorContains(t, Admit("acme", d, nil, Side{Crew: "web", Node: "alpha", Says: "acme"}, office),
		"crew web is on this node (alpha) and its file was not read")

	// A sender on another node has no file here: the declaration's binding of its node is its evidence.
	require.NoError(t, Admit("acme", d, nil, Side{Crew: "office", Node: "beta"}, web))
}

// Crews in two separate declarations cannot reach each other, whichever declaration is asked: a crew is in the
// organization its file names, and only one declaration lists both.
func TestCrewsInTwoDeclarationsCannotReachEachOther(t *testing.T) {
	owner := key(t)
	s := Store{Dir: t.TempDir()}

	_, err := s.Put(signed(acme(1), owner), pub(owner))
	require.NoError(t, err)

	other := Declaration{V: Version, Name: "globex", Rev: 1, Home: "alpha", Crews: map[string]Crew{
		"web":   {Nodes: []string{"alpha"}}, // a crew listed by both still stands in only the one its file names
		"sales": {Nodes: []string{"alpha"}},
	}}
	_, err = s.Put(signed(other, owner), pub(owner))
	require.NoError(t, err)

	acmeD, err := s.Load("acme", pub(owner))
	require.NoError(t, err)

	globexD, err := s.Load("globex", pub(owner))
	require.NoError(t, err)

	office := Side{Crew: "office", Node: "alpha", Says: "acme", Read: true}
	sales := Side{Crew: "sales", Node: "alpha", Says: "globex", Read: true}
	web := Side{Crew: "web", Node: "alpha", Says: "acme", Read: true}

	require.ErrorContains(t, Admit("acme", acmeD, nil, office, sales), "crew sales's file says org: globex, not acme")
	require.ErrorContains(t, Admit("acme", acmeD, nil, office, Side{Crew: "sales", Node: "alpha", Says: "acme", Read: true}), "does not list crew sales")
	require.ErrorContains(t, Admit("acme", acmeD, nil, sales, office), "crew sales's file says org: globex, not acme")
	require.ErrorContains(t, Admit("globex", globexD, nil, sales, office), "crew office's file says org: acme, not globex")

	// web is in both lists but names acme: it reaches office, not sales.
	require.NoError(t, Admit("acme", acmeD, nil, web, office))
	require.ErrorContains(t, Admit("globex", globexD, nil, web, sales), "crew web's file says org: acme, not globex")

	// A declaration handed in for another organization than the one asked about opens nothing.
	require.ErrorContains(t, Admit("acme", globexD, nil, web, office), "of organization globex, not acme")
}

// A declaration without space_max is the bytes it was signed as before the field existed; with it, the budget is signed.
func TestSpaceMaxIsSignedOnlyWhenSet(t *testing.T) {
	d := Declaration{V: Version, Name: "acme", Rev: 1, Home: "alpha", Crews: map[string]Crew{"web": {Nodes: []string{"alpha"}}}}
	before := d.Message()

	assert.NotContains(t, string(before), "space_max")

	d.SpaceMax = 1 << 30
	assert.NotEqual(t, before, d.Message())
	assert.NoError(t, d.Check())

	d.SpaceMax = MinSpace - 1
	assert.ErrorContains(t, d.Check(), "at least 64 MiB")

	d.SpaceMax = -1
	assert.Error(t, d.Check())
}

// Reaches is the sender's side: its own file must have been read here, a receiver on the same node too; a receiver on another
// node is taken on the declaration's binding of its node. One-sided, unbound or foreign evidence opens nothing.
func TestReachesFromTheSendingNode(t *testing.T) {
	owner := key(t)
	d := signed(acme(1), owner)

	web := Side{Crew: "web", Node: "alpha", Says: "acme", Read: true}
	office := Side{Crew: "office", Node: "alpha", Says: "acme", Read: true}

	require.NoError(t, Reaches("acme", d, nil, web, office))
	require.NoError(t, Reaches("acme", d, nil, web, Side{Crew: "office", Node: "beta"}))

	require.ErrorContains(t, Reaches("acme", d, nil, Side{Crew: "web", Node: "alpha", Says: "acme"}, office),
		"crew web's file was not read on this node")
	require.ErrorContains(t, Reaches("acme", d, nil, web, Side{Crew: "office", Node: "alpha", Says: "acme"}),
		"crew office is on this node (alpha) and its file was not read")

	require.ErrorContains(t, Reaches("", d, nil, Side{Crew: "web", Node: "alpha", Read: true}, office), "web says no org:")
	require.ErrorContains(t, Reaches("acme", d, nil, web, Side{Crew: "office", Node: "alpha", Read: true}),
		"crew office's file says no org:")
	require.ErrorContains(t, Reaches("acme", d, nil, web, Side{Crew: "office", Node: "gamma"}), "not to node gamma")
	require.ErrorContains(t, Reaches("acme", d, nil, web, Side{Crew: "sales", Node: "beta"}), "does not list crew sales")

	_, err := Store{Dir: t.TempDir()}.Load("acme", pub(owner))
	require.ErrorContains(t, Reaches("acme", Declaration{}, err, web, office), "holds no declaration of organization acme")
}
