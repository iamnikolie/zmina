package orgops

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
)

// What each node told of the organization, against the rev this node holds.
func TestOrgDriftNotes(t *testing.T) {
	d := org.Declaration{V: org.Version, Name: "acme", Rev: 3, Home: "alpha",
		Crews: map[string]org.Crew{"web": {Nodes: []string{"alpha", "beta", "gamma"}}, "office": {Nodes: []string{"delta", "eps", "zeta"}}}}

	cert := &mesh.Cert{}
	now := time.Now()
	peer := func(name string, v1 bool, rev int64) mesh.Peer {
		p := mesh.Peer{Name: name, Cert: cert, OK: now, OrgV1: v1}
		if rev > 0 {
			p.Orgs = []mesh.OrgRev{{Name: "acme", Rev: rev}}
		}

		return p
	}

	peers := []mesh.Peer{peer("beta", true, 3), peer("gamma", true, 2), peer("delta", true, 4), peer("eps", false, 0),
		peer("zeta", true, 0), peer("old", true, 1), peer("other", true, 0)}

	var lines []string
	for _, n := range DriftNotes("acme", "alpha", &d, nil, peers, nil) {
		lines = append(lines, n.Level+" "+n.Text)
	}

	assert.Equal(t, []string{
		"warn delta holds acme rev 4, above rev 3 here: this node is behind; zmina org push alpha --org acme on the owner's node",
		"warn eps does not say org_v1: a zmina from before org push, which holds no declaration; update it, then zmina org push eps --org acme",
		"warn zeta holds no declaration of acme, and nothing of it opens there: zmina org push zeta --org acme on the owner's node",
		"ok rev 3, in sync with beta",
		"warn rev 3 here; behind: gamma (rev 2), old (rev 1, runs none of its crews now): zmina org push --org acme on the owner's node sends it to each",
	}, lines)

	// A node of the declaration this one never met.
	notes := DriftNotes("acme", "alpha", &d, nil, nil, nil)
	assert.Contains(t, notes[0].Text, "no word from beta")

	// No declaration here, a peer that holds one: this node is the one behind.
	notes = DriftNotes("acme", "alpha", nil, os.ErrNotExist, peers, nil)
	require.Len(t, notes, 1)
	assert.Equal(t, "this node holds no declaration of it, and nothing of it opens here; beta rev 3, gamma rev 2, delta rev 4, old rev 1: "+
		"zmina org push alpha --org acme on the owner's node", notes[0].Text)

	// No declaration here and no peer that tells one: still said, a crew here names it and nothing opens.
	notes = DriftNotes("acme", "alpha", nil, os.ErrNotExist, nil, nil)
	require.Len(t, notes, 1)
	assert.Equal(t, "warn", notes[0].Level)
	assert.Equal(t, "this node holds no declaration of it, and nothing of it opens here: zmina org set acme on the owner's node declares it, "+
		"zmina org push alpha --org acme there sends it here", notes[0].Text)

	// One that does not count says why, peers or none.
	notes = DriftNotes("acme", "alpha", nil, errors.New("org.json: bad signature"), nil, nil)
	require.Len(t, notes, 1)
	assert.Contains(t, notes[0].Text, "the declaration here does not count, and nothing of it opens here: org.json: bad signature")

	// A push's signed answer newer than the peer's last hello is what the node holds; a node pushed to that runs none of its crews and
	// gave no answer may still hold an older rev.
	sent := map[string]org.Sent{"zeta": {Rev: 3, At: now.Add(time.Minute)}, "gamma": {Rev: 1, At: now.Add(-time.Hour)}, "far": {Sending: 2, At: now}}
	lines = nil
	for _, n := range DriftNotes("acme", "alpha", &d, nil, peers, sent) {
		lines = append(lines, n.Level+" "+n.Text)
	}

	assert.Contains(t, lines, "ok rev 3, in sync with beta, zeta")
	assert.Contains(t, lines, "warn rev 3 here; behind: gamma (rev 2), far (sent rev 2, no answer; runs none of its crews now), "+
		"old (rev 1, runs none of its crews now): zmina org push --org acme on the owner's node sends it to each")
}
