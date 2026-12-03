package cmd

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/org"
)

// orgWorld is a node alpha holding the owner key, with two crews under ~/.zmina: web and office. It returns their files.
func orgWorld(t *testing.T) (web, office string) {
	t.Helper()

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ZMINA_ROLE", "")
	t.Setenv("CODEX_THREAD_ID", "")

	for _, name := range []string{"web", "office"} {
		path := filepath.Join(home, ".zmina", name, "crew.yaml")
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte("name: "+name+"\nnamespace: "+filepath.Join(home, "ns")+"\ndir: "+home+
			"\nclaude: /usr/bin/true\nremote_control: false\nroles:\n  dispatcher:\n    boot: hello\n  dev: {}\n"), 0o600))
	}

	web = filepath.Join(home, ".zmina", "web", "crew.yaml")
	office = filepath.Join(home, ".zmina", "office", "crew.yaml")

	_, _, err := zm(t, web, "node", "init", "--name", "alpha", "--owner")
	require.NoError(t, err)

	return web, office
}

func sayOrg(t *testing.T, crewFile, name string) {
	t.Helper()

	raw, err := os.ReadFile(crewFile)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(crewFile, []byte("org: "+name+"\n"+string(raw)), 0o600))
}

// zmina org set is the owner's hand on the owner's node: a role is refused before anything is read, a node without the owner key
// after, and nothing is written either way.
func TestOrgSetIsTheOwnersHand(t *testing.T) {
	web, _ := orgWorld(t)

	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err := zm(t, web, "org", "set", "acme", "--home", "alpha", "--member", "web=alpha")
	require.ErrorContains(t, err, "zmina org set is the owner's; a role (dev) does not run it")
	assert.NoFileExists(t, orgStore().Path("acme"))

	t.Setenv("ZMINA_ROLE", "")
	require.NoError(t, os.Remove(filepath.Join(meshDir(), "owner.key")))

	_, _, err = zm(t, web, "org", "set", "acme", "--home", "alpha", "--member", "web=alpha")
	require.ErrorContains(t, err, "owner.key")
	assert.NoFileExists(t, orgStore().Path("acme"))
}

func TestOrgSetShowAndRevoke(t *testing.T) {
	web, office := orgWorld(t)

	_, _, err := zm(t, web, "org", "set", "acme", "--member", "web=alpha")
	require.ErrorContains(t, err, "--home <node>")

	_, _, err = zm(t, web, "org", "set", "acme", "--home", "gamma", "--member", "web=alpha")
	require.ErrorContains(t, err, "home gamma is not a node of any of its crews")

	out, errOut, err := zm(t, web, "org", "set", "acme", "--home", "alpha", "--member", "web=alpha", "--member", "office=alpha,beta")
	require.NoError(t, err)
	assert.Equal(t, "organization acme rev 1: home alpha; office on alpha, beta; web on alpha\n"+
		"office here: nothing opens until its crew file says org: acme\n"+
		"web here: nothing opens until its crew file says org: acme\n", out)
	assert.Contains(t, errOut, "beta is not a node this one has met")

	// What the node holds is the owner's, signed: it loads against his key.
	raw, err := os.ReadFile(orgStore().Path("acme"))
	require.NoError(t, err)

	d, err := org.Decode(raw)
	require.NoError(t, err)
	assert.Equal(t, int64(1), d.Rev)

	// One side only (the declaration) opens nothing; both sides open.
	sayOrg(t, web, "acme")

	out, _, err = zm(t, web, "org", "show")
	require.NoError(t, err)
	assert.Equal(t, "organization acme rev 1: home alpha; office on alpha, beta; web on alpha\n"+
		"  office here: crew office's file says no org:, so it is not in organization acme (rev 1 lists it, but both are needed)\n"+
		"  web here: open\n", out)

	sayOrg(t, office, "acme")

	out, _, err = zm(t, web, "org", "show", "acme")
	require.NoError(t, err)
	assert.Contains(t, out, "  office here: open\n  web here: open\n")

	// A role reads it too; only setting it is the owner's.
	t.Setenv("ZMINA_ROLE", "dev")

	out, _, err = zm(t, web, "org", "show", "--json")
	require.NoError(t, err)

	var shown []orgShown
	require.NoError(t, json.Unmarshal([]byte(out), &shown))
	require.Len(t, shown, 1)
	assert.Equal(t, int64(1), shown[0].Rev)
	assert.Equal(t, []orgShownCrew{{Crew: "office", Says: "acme", Open: true}, {Crew: "web", Says: "acme", Open: true}}, shown[0].Here)

	t.Setenv("ZMINA_ROLE", "")

	_, _, err = zm(t, web, "org", "set", "acme", "--member", "web=alpha")
	require.ErrorContains(t, err, "nothing changes: organization acme rev 1")

	_, _, err = zm(t, web, "org", "set", "acme", "--drop", "sales")
	require.ErrorContains(t, err, "does not list it")

	// Revocation: the next rev drops web, which stops standing in it though its file still says org: acme.
	out, _, err = zm(t, web, "org", "set", "acme", "--drop", "web")
	require.NoError(t, err)
	assert.Equal(t, "organization acme rev 2: home alpha; office on alpha, beta\n"+
		"replaces rev 1 on this node; every node of its crews takes it once it is sent there\n"+
		"office here: open\n"+
		"web here: organization acme rev 2 does not list crew web (crews: office)\n", out)

	// Emptying it revokes the whole organization.
	out, _, err = zm(t, web, "org", "set", "acme", "--drop", "office")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(out, "organization acme rev 3: no crews (revoked); home alpha\n"), out)
}

// A crew file naming an organization this node holds no declaration of is shown with why nothing opens.
func TestOrgShowWithoutADeclaration(t *testing.T) {
	web, _ := orgWorld(t)

	out, _, err := zm(t, web, "org", "show")
	require.NoError(t, err)
	assert.Equal(t, "no organization here: zmina org set on the owner's node declares one\n", out)

	sayOrg(t, web, "acme")

	out, _, err = zm(t, web, "org", "show")
	require.NoError(t, err)
	assert.Equal(t, "organization acme: this node holds no declaration of it: nothing opens\n"+
		"  web here: web says org: acme, but this node holds no declaration of it: nothing opens\n", out)

	_, _, err = zm(t, web, "org", "show", "globex")
	require.ErrorContains(t, err, "no declaration of organization globex")
}

// A declaration on disk that is not the owner's is shown as refused, and org set does not write over it unread.
func TestOrgShowRefusesAForgedDeclaration(t *testing.T) {
	web, _ := orgWorld(t)
	sayOrg(t, web, "acme")

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)

	d := org.Declaration{V: org.Version, Name: "acme", Rev: 9, Home: "alpha", Crews: map[string]org.Crew{"web": {Nodes: []string{"alpha"}}}}
	d.Sign(priv)

	raw, err := d.Encode()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(orgStore().Path("acme")), 0o700))
	require.NoError(t, os.WriteFile(orgStore().Path("acme"), raw, 0o600))

	out, _, err := zm(t, web, "org", "show")
	require.NoError(t, err)
	assert.Contains(t, out, "not signed by this node's owner")
	assert.NotContains(t, out, "web here: open")

	_, _, err = zm(t, web, "org", "set", "acme", "--home", "alpha", "--member", "web=alpha")
	require.ErrorContains(t, err, "set nothing over it until it is looked at")
}

// A restore that adds, changes or takes away org: is the owner's hand alone; any other restore stays a role's.
func TestCrewHistoryRestoreOfOrgIsTheOwnersHand(t *testing.T) {
	crewFile := testCrew(t, "  dev: {}\n")
	t.Setenv("CODEX_THREAD_ID", "")

	_, _, err := zm(t, crewFile, "ls")
	require.NoError(t, err)

	// The owner joins the crew to acme, then a role edits a seat: version 1 is the join, version 2 the file before it.
	sayOrg(t, crewFile, "acme")
	_, _, err = zm(t, crewFile, "seat", "set", "dev", "model=sonnet")
	require.NoError(t, err)

	t.Setenv("ZMINA_ROLE", "dev")

	// Back to before the join: it takes org: away.
	_, _, err = zm(t, crewFile, "crew", "history", "--restore", "2")
	require.ErrorContains(t, err, "version 2 is not restored: it takes org: acme away")

	// Back to before the seat edit keeps org: acme: a role's restore as before.
	out, _, err := zm(t, crewFile, "crew", "history", "--restore", "1")
	require.NoError(t, err)
	assert.Contains(t, out, "restored version 1")

	// Now version 3 is the file as first seen, with no org:; the owner leaves acme, and a role puts it back: refused.
	t.Setenv("ZMINA_ROLE", "")

	_, _, err = zm(t, crewFile, "crew", "history", "--restore", "3")
	require.NoError(t, err)

	raw, err := os.ReadFile(crewFile)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "org:")

	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err = zm(t, crewFile, "crew", "history", "--restore", "1")
	require.ErrorContains(t, err, "it adds org: acme")
	assert.Contains(t, err.Error(), "a role (dev) does not restore it")

	raw, err = os.ReadFile(crewFile)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "org:", "nothing is written")
}
