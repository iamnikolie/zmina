package meshing_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iamnikolie/zmina/internal/cli/meshing"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/org"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
	assert.NoFileExists(t, localnode.OrgStore().Path("acme"))

	t.Setenv("ZMINA_ROLE", "")
	require.NoError(t, os.Remove(filepath.Join(localnode.MeshDir(), "owner.key")))

	_, _, err = zm(t, web, "org", "set", "acme", "--home", "alpha", "--member", "web=alpha")
	require.ErrorContains(t, err, "owner.key")
	assert.NoFileExists(t, localnode.OrgStore().Path("acme"))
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
	raw, err := os.ReadFile(localnode.OrgStore().Path("acme"))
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

	var shown []meshing.OrgShown
	require.NoError(t, json.Unmarshal([]byte(out), &shown))
	require.Len(t, shown, 1)
	assert.Equal(t, int64(1), shown[0].Rev)
	assert.Equal(t, []meshing.OrgShownCrew{{Crew: "office", Says: "acme", Open: true}, {Crew: "web", Says: "acme", Open: true}}, shown[0].Here)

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
	require.NoError(t, os.MkdirAll(filepath.Dir(localnode.OrgStore().Path("acme")), 0o700))
	require.NoError(t, os.WriteFile(localnode.OrgStore().Path("acme"), raw, 0o600))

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
	assert.Contains(t, err.Error(), "a role (dev) does not run it")

	raw, err = os.ReadFile(crewFile)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "org:", "nothing is written")
}

// A Codex session of no seat, in a crew with seats on the shared daemon, is never the owner for org set or a restore that changes org:,
// and stays refused when the crew file or its state does not read (it is not taken for the hand then). The plain shell still mends a
// broken crew file.
func TestOrgOwnerGuardsFailClosedForACodexThread(t *testing.T) {
	for _, broken := range []string{"crew loads", "crew does not load", "state from a newer zmina"} {
		t.Run(broken, func(t *testing.T) {
			file := testCrew(t, codexSeats("dev"))
			seats := newCodexSeatCrew(t, file, map[string]string{"dev": "thread-1"})

			_, _, err := zm(t, file, "node", "init", "--name", "alpha", "--owner")
			require.NoError(t, err)

			// Version 1: the file with org: acme; the file now has none.
			good, err := os.ReadFile(file)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(file, []byte("org: acme\n"+string(good)), 0o600))
			_, _, err = zm(t, file, "crew", "history")
			require.NoError(t, err)

			now := string(good)
			switch broken {
			case "crew does not load":
				now += "stuck_minutes: -1\n"
			case "state from a newer zmina":
				require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(file), "state.json"), []byte(`{"version": 999}`), 0o600))
			}

			require.NoError(t, os.WriteFile(file, []byte(now), 0o600))
			_, _, err = zm(t, file, "crew", "history")
			require.NoError(t, err)

			_, _, err = seats.Zm(t, "", "thread-child", "org", "set", "acme", "--home", "alpha", "--member", "web=alpha")
			require.ErrorContains(t, err, "zmina org set is the owner's")
			assert.NoFileExists(t, localnode.OrgStore().Path("acme"))

			_, _, err = seats.Zm(t, "", "thread-child", "org", "push", "beta", "--org", "acme")
			require.ErrorContains(t, err, "zmina org push is the owner's")

			_, _, err = seats.Zm(t, "", "thread-child", "crew", "history", "--restore", "1")
			require.ErrorContains(t, err, "it adds org: acme")

			raw, err := os.ReadFile(file)
			require.NoError(t, err)
			assert.Equal(t, now, string(raw), "nothing is written")

			// The owner, from a plain terminal, puts it back (a state from a newer zmina stops every write, his too, until it is upgraded).
			if broken == "state from a newer zmina" {
				return
			}

			_, errOut, err := seats.Zm(t, "", "", "crew", "history", "--restore", "1")
			require.NoError(t, err, errOut)

			raw, err = os.ReadFile(file)
			require.NoError(t, err)
			assert.Contains(t, string(raw), "org: acme")
		})
	}
}

// The crew a command reads is the caller's pick, and org set is the node's: a shared seat of one crew pointing --crew at a crew with no
// shared seat is no owner, for org set and for a restore that changes org:, its own live thread or a child of it; nor is any Codex session
// while another crew of the node does not read. The plain terminal stays the owner's way, and with no shared seat on the node a Codex
// session is the owner's own.
func TestOrgOwnerGuardsAskEveryCrewOfTheNode(t *testing.T) {
	seatFile := testCrew(t, codexSeats("dev"))
	seats := newCodexSeatCrew(t, seatFile, map[string]string{"dev": "thread-1"})

	// testCrew gives each crew a home of its own: the plain crew's is the node's, and the seat crew is one of its crews.
	plain := testCrew(t, "  web: {}\n")
	// The crew's directory is linked in whole: its state and its seats' records are beside its file.
	link := filepath.Join(os.Getenv("HOME"), ".zmina", "seat")
	require.NoError(t, os.MkdirAll(filepath.Dir(link), 0o700))
	require.NoError(t, os.Symlink(filepath.Dir(seatFile), link))

	_, _, err := seats.Zm(t, "", "", "--crew", plain, "node", "init", "--name", "alpha", "--owner")
	require.NoError(t, err)

	// Version 1 of the plain crew: the file with org: acme; the file now has none.
	good, err := os.ReadFile(plain)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(plain, []byte("org: acme\n"+string(good)), 0o600))
	_, _, err = seats.Zm(t, "", "", "--crew", plain, "crew", "history")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(plain, good, 0o600))
	_, _, err = seats.Zm(t, "", "", "--crew", plain, "crew", "history")
	require.NoError(t, err)

	set := []string{"--crew", plain, "org", "set", "acme", "--home", "alpha", "--member", "web=alpha"}
	restore := []string{"--crew", plain, "crew", "history", "--restore", "1"}

	for thread, why := range map[string]string{
		"thread-1":     "a role (dev of crew seat) does not run it",
		"thread-child": "crew seat has seats on the shared Codex daemon",
	} {
		_, _, err = seats.Zm(t, "", thread, set...)
		require.ErrorContains(t, err, "zmina org set is the owner's", thread)
		assert.Contains(t, err.Error(), why, thread)
		assert.NoFileExists(t, localnode.OrgStore().Path("acme"), thread)

		_, _, err = seats.Zm(t, "", thread, restore...)
		require.ErrorContains(t, err, "it adds org: acme", thread)
		assert.Contains(t, err.Error(), why, thread)

		raw, err := os.ReadFile(plain)
		require.NoError(t, err)
		assert.Equal(t, string(good), string(raw), "nothing is written: %s", thread)
	}

	// The owner, from a plain terminal, restores it.
	_, errOut, err := seats.Zm(t, "", "", restore...)
	require.NoError(t, err, errOut)

	raw, err := os.ReadFile(plain)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "org: acme")

	// No shared seat on the node, but a crew that does not read: it may hold one, so a Codex session is still refused.
	require.NoError(t, os.Remove(link))
	require.NoError(t, os.Mkdir(link, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(link, "crew.yaml"), []byte("roles: [\n"), 0o600))

	_, _, err = seats.Zm(t, "", "thread-child", set...)
	require.ErrorContains(t, err, "while crew seat does not read")
	assert.NoFileExists(t, localnode.OrgStore().Path("acme"))

	// With every crew read and none on the shared daemon, the Codex session is the owner's own.
	require.NoError(t, os.RemoveAll(link))

	_, errOut, err = seats.Zm(t, "", "thread-child", set...)
	require.NoError(t, err, errOut)
	assert.FileExists(t, localnode.OrgStore().Path("acme"))
}

// A crew the declaration lists, or whose file names the organization, stays in org show when its crew file does not load: with why.
func TestOrgShowKeepsACrewWhoseFileDoesNotLoad(t *testing.T) {
	web, office := orgWorld(t)

	_, _, err := zm(t, web, "org", "set", "acme", "--home", "alpha", "--member", "web=alpha")
	require.NoError(t, err)

	raw, err := os.ReadFile(web)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(web, append(raw, "stuck_minutes: -1\n"...), 0o600))

	// office names an organization this node holds no declaration of, and does not load either.
	raw, err = os.ReadFile(office)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(office, append([]byte("org: globex\n"), append(raw, "stuck_minutes: -1\n"...)...), 0o600))

	out, _, err := zm(t, web, "org", "show", "--json")
	require.NoError(t, err)

	var shown []meshing.OrgShown
	require.NoError(t, json.Unmarshal([]byte(out), &shown))
	require.Len(t, shown, 2)

	assert.Equal(t, "acme", shown[0].Name)
	require.Len(t, shown[0].Here, 1)
	assert.Equal(t, "web", shown[0].Here[0].Crew)
	assert.False(t, shown[0].Here[0].Open)
	assert.Contains(t, shown[0].Here[0].Why, "its crew file does not load, so nothing opens for it")
	assert.Contains(t, shown[0].Here[0].Why, "stuck_minutes")

	assert.Equal(t, "globex", shown[1].Name)
	require.Len(t, shown[1].Here, 1)
	assert.Equal(t, meshing.OrgShownCrew{Crew: "office", Says: "globex", Why: shown[1].Here[0].Why}, shown[1].Here[0])
	assert.Contains(t, shown[1].Here[0].Why, "does not load")

	out, _, err = zm(t, web, "org", "show", "acme")
	require.NoError(t, err)
	assert.Contains(t, out, "  web here: its crew file does not load, so nothing opens for it: ")
}
