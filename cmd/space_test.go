package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/org"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/space"
)

// spaceWorld is orgWorld with organization acme declared on alpha for web and office, both of whose files say org: acme,
// and a 64 MiB space. Commands run as web's role dev.
func spaceWorld(t *testing.T) (web, office string) {
	t.Helper()

	web, office = orgWorld(t)
	sayOrg(t, web, "acme")
	sayOrg(t, office, "acme")

	_, _, err := zm(t, web, "org", "set", "acme", "--home", "alpha", "--member", "web=alpha", "--member", "office=alpha", "--space-max", "64M")
	require.NoError(t, err)

	t.Setenv("ZMINA_ROLE", "dev")

	return web, office
}

func acmeSpace() space.Org { return space.Open(cli.OrgStore().Dir, "acme") }

func spacePending(t *testing.T) []space.Entry {
	t.Helper()

	l, err := acmeSpace().Journal().List()
	require.NoError(t, err)

	return l
}

func draft(t *testing.T, name, body string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(p, []byte(body), 0o600))

	return p
}

func TestSpacePutQueuesAndStatusShowsIt(t *testing.T) {
	web, _ := spaceWorld(t)

	out, _, err := zm(t, web, "space", "put", draft(t, "a.csv", "a,b\n1,2\n"), "web/analysis/a.csv")
	require.NoError(t, err)
	assert.Regexp(t, `^queued [0-9a-f]{32}: put web/analysis/a.csv \(8 B\); waits for alpha \(the beat hands it over within a minute; zmina org space refresh does now\)\n`, out)

	_, _, err = zm(t, web, "space", "put", draft(t, "n.md", "notes"), "common/n.md")
	require.NoError(t, err)

	_, _, err = zm(t, web, "space", "mv", "web/analysis/a.csv", "web/a.csv")
	require.NoError(t, err)

	_, _, err = zm(t, web, "space", "rm", "common/n.md")
	require.NoError(t, err)

	list := spacePending(t)
	require.Len(t, list, 4)
	assert.Equal(t, "web", list[0].Meta.Crew)
	assert.Equal(t, "alpha", list[0].Meta.Node)
	assert.Equal(t, "dev", list[0].Meta.Role)
	assert.Empty(t, list[0].Op.BaseRev, "no copy yet: no base")

	out, _, err = zm(t, web, "space", "status")
	require.NoError(t, err)
	assert.Contains(t, out, "space acme · home alpha · this node alpha · crew web: open\n")
	assert.Contains(t, out, "copy: none yet")
	assert.Contains(t, out, "pending: 4, waiting for alpha\n")
	assert.Contains(t, out, "put web/analysis/a.csv (8 B) · dev of web")
	assert.Contains(t, out, "mv web/analysis/a.csv web/a.csv · dev of web")
	assert.Contains(t, out, "budget 64 MiB, 5% kept for metadata")

	out, _, err = zm(t, web, "space", "status", "--json")
	require.NoError(t, err)

	var st spaceStatus
	require.NoError(t, json.Unmarshal([]byte(out), &st))
	assert.True(t, st.Open)
	assert.Equal(t, "waiting for alpha", st.Waiting)
	assert.Len(t, st.Pending, 4)
	assert.Equal(t, int64(64<<20), st.Budget)
	assert.Equal(t, space.Usable(64<<20), st.Usable)
	assert.Positive(t, st.Usage.Journal)
}

// Done when 3: traversal, .git, a symbolic link, case and NFC collisions and an archive are refused, and nothing is queued.
func TestSpacePutRefusesPathsAndArchives(t *testing.T) {
	web, _ := spaceWorld(t)

	src := draft(t, "a.csv", "a,b\n")
	_, _, err := zm(t, web, "space", "put", src, "web/Report.csv")
	require.NoError(t, err)

	link := filepath.Join(t.TempDir(), "link.csv")
	require.NoError(t, os.Symlink(src, link))

	for name, c := range map[string]struct{ src, dst, want string }{
		"traversal":            {src, "web/../office/a.csv", "'..'"},
		"absolute":             {src, "/etc/passwd", "absolute"},
		".git":                 {src, "web/.git/config", ".git is the history's"},
		".git in another case": {src, "web/x/.Git", ".git is the history's"},
		"a symbolic link":      {link, "web/b.csv", "symbolic link"},
		"a folder":             {filepath.Dir(src), "web/b.csv", "folder"},
		"a case collision":     {src, "web/report.csv", "the same letters in another case"},
		"NFC":                  {src, "web/café.csv", "NFC or NFD"},
		"NFD":                  {src, "web/café.csv", "NFC or NFD"},
		"an archive by name":   {src, "web/a.zip", "archive (zip)"},
		"an archive by bytes":  {draft(t, "data", "\x1f\x8b\x08\x00rest"), "web/data.bin", "archive (gzip)"},
		"a tar by bytes":       {draft(t, "t", strings.Repeat("\x00", 257)+"ustar\x0000"), "web/t.dat", "archive (tar)"},
		"another crew's shelf": {src, "office/a.csv", "shelf office/ is crew office's"},
		"the task export":      {src, "web/tasks/alpha/T-1.md", "task export"},
		"export via common":    {src, "common/tasks/T-1.md", "task export"},
	} {
		_, _, err := zm(t, web, "space", "put", c.src, c.dst)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), c.want, name)
	}

	_, _, err = zm(t, web, "space", "mv", "web/Report.csv", "web/report.tar")
	require.ErrorContains(t, err, "archive (tar)")

	_, _, err = zm(t, web, "space", "rm", "web/none.csv")
	require.ErrorContains(t, err, "not in the space")

	assert.Len(t, spacePending(t), 1, "nothing refused was queued")
}

// Done when 5, client side: a private key header is refused at the client and the message names no value.
func TestSpacePutRefusesASecretWithoutItsValue(t *testing.T) {
	web, _ := spaceWorld(t)

	body := "config\n-----BEGIN " + "OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAA\n"
	src := draft(t, "id", body)

	_, _, err := zm(t, web, "space", "put", src, "web/id")
	require.ErrorContains(t, err, "web/id: line 2: private key: nothing is published")
	assert.NotContains(t, err.Error(), "b3BlbnNzaC1rZXktdjEA")
	assert.Empty(t, spacePending(t))

	raw, err := os.ReadFile(src)
	require.NoError(t, err)
	assert.Equal(t, body, string(raw), "the author's file is untouched")

	// A passphrase in quotes, spaces and all.
	phrase := "this is a synthetic " + "passphrase"

	_, _, err = zm(t, web, "space", "put", draft(t, "app.env", "user = alex\npassword = \""+phrase+"\"\n"), "web/app.env")
	require.ErrorContains(t, err, "web/app.env: line 2: password, secret or token assignment: nothing is published")
	assert.NotContains(t, err.Error(), phrase)
	assert.Empty(t, spacePending(t))
}

// Done when 5, client side: the dispatcher is told once when the space passes 80%, and the publication that would pass
// the budget is refused.
func TestSpaceQuotaNoticeOnceAndRefusal(t *testing.T) {
	web, _ := spaceWorld(t)

	usable := space.Usable(64 << 20)

	// History home keeps counts: the copy's head says how much. Just under 80%.
	history := usable*space.NoticePercent/100 - 100
	require.NoError(t, os.WriteFile(filepath.Join(acmeSpace().Dir, "head.json"),
		[]byte(`{"v":1,"history":`+strconv.FormatInt(history, 10)+`}`), 0o600))

	out, _, err := zm(t, web, "space", "put", draft(t, "a", strings.Repeat("a", 2000)), "web/a")
	require.NoError(t, err)
	assert.Contains(t, out, "the space is 80% full: the dispatcher is told\n")

	signals := func() []string {
		st, err := shift.Read(filepath.Dir(web))
		require.NoError(t, err)

		return bodies(st.Signals)
	}

	require.Len(t, signals(), 1)
	assert.Contains(t, signals()[0], "space: shared space acme is 80% full")

	out, _, err = zm(t, web, "space", "put", draft(t, "b", "b"), "web/b")
	require.NoError(t, err)
	assert.NotContains(t, out, "dispatcher is told")
	assert.Len(t, signals(), 1, "told once")

	// Up to the edge: what is left fits exactly; one byte more is refused.
	u, err := acmeSpace().Usage()
	require.NoError(t, err)

	left := usable - u.Total()
	require.NoError(t, os.WriteFile(filepath.Join(acmeSpace().Dir, "head.json"),
		[]byte(`{"v":1,"history":`+strconv.FormatInt(history+left-10, 10)+`}`), 0o600))

	_, _, err = zm(t, web, "space", "put", draft(t, "c", strings.Repeat("c", 11)), "web/c")
	require.ErrorContains(t, err, "space acme is full for this")
	assert.Len(t, spacePending(t), 2)

	out, _, err = zm(t, web, "space", "status")
	require.NoError(t, err)
	assert.Contains(t, out, "the dispatcher was told the space passed 80%")
}

func TestSpaceNeedsTheCrewToStandInTheOrganization(t *testing.T) {
	web, office := orgWorld(t)

	_, _, err := zm(t, web, "space", "status")
	require.ErrorContains(t, err, "crew web's file says no org:, so it is in no organization and has no shared space")

	sayOrg(t, web, "acme")

	out, _, err := zm(t, web, "space", "status")
	require.NoError(t, err)
	assert.Contains(t, out, "crew web: not open: web says org: acme, but this node holds no declaration of it")

	_, _, err = zm(t, web, "space", "put", draft(t, "a", "a"), "web/a")
	require.ErrorContains(t, err, "nothing is published: web says org: acme")

	// Declared for office only: web is not listed, so it publishes nothing.
	sayOrg(t, office, "acme")

	_, _, err = zm(t, web, "org", "set", "acme", "--home", "alpha", "--member", "office=alpha")
	require.NoError(t, err)

	_, _, err = zm(t, web, "space", "put", draft(t, "a", "a"), "web/a")
	require.ErrorContains(t, err, "does not list crew web")
	assert.Empty(t, spacePending(t))
}

func TestOrgSetSpaceMax(t *testing.T) {
	web, _ := orgWorld(t)

	_, _, err := zm(t, web, "org", "set", "acme", "--home", "alpha", "--member", "web=alpha", "--space-max", "1M")
	require.ErrorContains(t, err, "at least 64 MiB")

	out, _, err := zm(t, web, "org", "set", "acme", "--home", "alpha", "--member", "web=alpha", "--space-max", "5G")
	require.NoError(t, err)
	assert.Contains(t, out, "organization acme rev 1: home alpha; web on alpha; shared space 5120 MiB\n")

	// It stays with the next rev unless it is given again; default takes it out.
	out, _, err = zm(t, web, "org", "set", "acme", "--member", "web=alpha,beta")
	require.NoError(t, err)
	assert.Contains(t, out, "shared space 5120 MiB")

	_, _, err = zm(t, web, "org", "set", "acme", "--space-max", "5G")
	require.ErrorContains(t, err, "nothing changes")

	out, _, err = zm(t, web, "org", "set", "acme", "--space-max", "default")
	require.NoError(t, err)
	assert.NotContains(t, out, "shared space")

	raw, err := os.ReadFile(cli.OrgStore().Path("acme"))
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "space_max", "a declaration with the default holds no space_max")

	// A budget is signed: raised by hand, the declaration is not the owner's any more.
	_, _, err = zm(t, web, "org", "set", "acme", "--space-max", "1G")
	require.NoError(t, err)

	raw, err = os.ReadFile(cli.OrgStore().Path("acme"))
	require.NoError(t, err)

	d, err := org.Decode(raw)
	require.NoError(t, err)

	d.SpaceMax = 100 << 30
	forged, err := d.Encode()
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(cli.OrgStore().Path("acme"), forged, 0o600))

	out, _, err = zm(t, web, "org", "show", "acme")
	require.NoError(t, err)
	assert.Contains(t, out, "is not signed by this node's owner")
}
