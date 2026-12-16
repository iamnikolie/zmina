package meshing_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli/meshing"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/seatfolder"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seatFolderWorld is crew web of organization acme over alpha (this test's node, the space's home) and beta, its role analyst
// placed on both with the seat folder notes/ under its dir. Commands run as analyst.
func seatFolderWorld(t *testing.T) (web, folder string) {
	t.Helper()

	web, _ = orgWorld(t)
	home := filepath.Dir(filepath.Dir(filepath.Dir(web)))
	t.Cleanup(func() { unlockTree(localnode.OrgStore().Dir) })

	require.NoError(t, os.WriteFile(web, []byte("org: acme\nname: web\nnamespace: "+filepath.Join(home, "ns")+"\ndir: "+home+
		"\nclaude: /usr/bin/true\nremote_control: false\nhome: alpha\nnodes: {alpha: {}, beta: {}}\nroles:\n  dispatcher:\n    boot: hello\n"+
		"  dev: {}\n  analyst: {place: [alpha, beta], folder: notes, folder_skip: [\"data/**\"]}\n"), 0o600))

	_, _, err := zm(t, web, "org", "set", "acme", "--home", "alpha", "--member", "web=alpha,beta", "--space-max", "64M")
	require.NoError(t, err)

	t.Setenv("ZMINA_ROLE", "analyst")

	folder = filepath.Join(home, "notes")
	require.NoError(t, os.MkdirAll(filepath.Join(folder, "data"), 0o755))

	return web, folder
}

// seed --dry-run says what it would publish and what the scan refuses, and writes nothing; seed queues it; once it lands the
// folder and the space agree, and status says so.
func TestSeatFolderSeed(t *testing.T) {
	web, folder := seatFolderWorld(t)
	require.NoError(t, os.WriteFile(filepath.Join(folder, "plan.md"), []byte("# plan\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(folder, "id.txt"), []byte("-----BEGIN "+"OPENSSH PRIVATE KEY-----\nb3Bl\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(folder, "data", "raw.csv"), []byte("1,2\n"), 0o644))

	out, _, err := zm(t, web, "seat", "folder", "seed", "analyst", "--dry-run")
	require.NoError(t, err)
	assert.Contains(t, out, "would publish 1 file (7 B): plan.md\n")
	assert.Contains(t, out, "refused, kept here: id.txt: id.txt: line 1: private key")
	assert.NotContains(t, out, "b3Bl")
	assert.Contains(t, out, "not carried, kept here: data/: skipped by folder_skip data/**")
	assert.Contains(t, out, "dry run: nothing was published or written\n")
	assert.Contains(t, out, "the folder waits for its first seed here: nothing of it syncs on this node until zmina seat folder seed analyst is run\n")
	assert.Empty(t, spacePending(t))
	assert.NoFileExists(t, crew.Layout{Dir: filepath.Dir(web)}.SeatFolderState("analyst"))

	out, _, err = zm(t, web, "seat", "folder", "seed", "analyst")
	require.NoError(t, err)
	assert.Contains(t, out, "queued for the space 1 file (7 B): plan.md\n")
	assert.Contains(t, out, "waits for alpha")
	assert.Contains(t, out, "first seed here: the beat keeps the folder in sync from now on\n")
	require.Len(t, spacePending(t), 1)
	assert.Equal(t, "web/seats/analyst/plan.md", spacePending(t)[0].Op.Items[0].Path)
	assert.Equal(t, "analyst", spacePending(t)[0].Meta.Role)

	out, _, err = zm(t, web, "seat", "folder", "status", "analyst")
	require.NoError(t, err)
	assert.Contains(t, out, "analyst: folder "+folder+", shelf web/seats/analyst/ in the space (at most 64 MiB)")
	assert.Contains(t, out, "waiting to publish: 1")
	assert.Contains(t, out, "refused, kept here: id.txt: ")
	assert.Contains(t, out, "not carried, kept here: data/: skipped by folder_skip data/**")

	_, _, err = zm(t, web, "space", "refresh")
	require.NoError(t, err)

	out, _, err = zm(t, web, "seat", "folder", "seed", "analyst")
	require.NoError(t, err)
	assert.Equal(t, "nothing to do: the folder and the space agree\n", out)

	out, _, err = zm(t, web, "seat", "folder", "status", "--json")
	require.NoError(t, err)
	assert.Contains(t, out, `"agreed": 1`)
	assert.Contains(t, out, `"waiting": []`)

	c, err := crew.Load(web)
	require.NoError(t, err)

	notes := meshing.SeatFolderNotes(c, time.Now())
	text := ""

	for _, n := range notes {
		text += n.Level + " " + n.Text + "\n"
	}

	assert.Contains(t, text, "ok analyst's folder notes is one over alpha, beta, kept on the shelf web/seats/analyst/ of the space: 1 files agreed")
	assert.Contains(t, text, "warn analyst's folder: refused, kept here: id.txt")
	assert.Contains(t, text, "ok analyst's folder does not carry 1 path by design")
}

// Doctor warns of a file that waited past ten minutes to be published.
func TestSeatFolderDoctorWarnsOfAWait(t *testing.T) {
	web, folder := seatFolderWorld(t)
	require.NoError(t, os.WriteFile(filepath.Join(folder, "a.md"), []byte("a\n"), 0o644))

	_, _, err := zm(t, web, "seat", "folder", "seed", "analyst")
	require.NoError(t, err)

	c, err := crew.Load(web)
	require.NoError(t, err)

	var warns []string

	for _, n := range meshing.SeatFolderNotes(c, time.Now().Add(11*time.Minute)) {
		if n.Level == "warn" {
			warns = append(warns, n.Text)
		}
	}

	require.Len(t, warns, 1)
	assert.Contains(t, warns[0], "1 file of analyst's folder wait to be published since")

	for _, n := range meshing.SeatFolderNotes(c, time.Now()) {
		assert.NotEqual(t, "warn", n.Level, n.Text)
	}
}

// A role's own publication under a crew's seats/ is refused at its client: the folders' sync alone writes there.
func TestSpacePutUnderSeatsIsRefused(t *testing.T) {
	web, _ := seatFolderWorld(t)

	_, _, err := zm(t, web, "space", "put", draft(t, "x.md", "x"), "web/seats/analyst/x.md")
	require.ErrorContains(t, err, "web/seats/ holds the crew's seat folders")

	_, _, err = zm(t, web, "space", "rm", "web/seats/analyst/x.md")
	require.ErrorContains(t, err, "seat folders")

	_, _, err = zm(t, web, "space", "mv", "web/a.md", "web/Seats/analyst/a.md")
	require.ErrorContains(t, err, "seat folders")

	_, _, err = zm(t, web, "space", "put", draft(t, "x.md", "x"), "common/seats/x.md")
	require.NoError(t, err, "common/ has no seat folders")
	assert.Len(t, spacePending(t), 1)
}

// A role with no folder, or placed elsewhere, says so; a crew with none says it has none.
func TestSeatFolderStatusSaysWhyNot(t *testing.T) {
	web, _ := seatFolderWorld(t)

	_, _, err := zm(t, web, "seat", "folder", "status", "dev")
	require.ErrorContains(t, err, "role dev has no seat folder: its entry has no folder:")

	_, _, err = zm(t, web, "seat", "folder", "seed", "dev", "--dry-run")
	require.ErrorContains(t, err, "role dev has no seat folder")

	out, _, err := zm(t, web, "seat", "folder", "status")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(out, "analyst: folder "), out)
}

// A folder just given to a role waits for its first seed on this node: the beat syncs nothing of it, status and doctor say so and
// name the seed. Once seeded, the beat syncs it after the space's refresh: a file written there is queued, and lands at the next
// refresh.
func TestTheBeatSyncsTheSeatFolder(t *testing.T) {
	web, folder := seatFolderWorld(t)
	require.NoError(t, os.WriteFile(filepath.Join(folder, "plan.md"), []byte("# plan\n"), 0o644))

	out, _, err := zm(t, web, "tick")
	require.NoError(t, err)
	assert.NotContains(t, out, "seat folder analyst")
	assert.Empty(t, spacePending(t))
	assert.NoFileExists(t, crew.Layout{Dir: filepath.Dir(web)}.SeatFolderState("analyst"))

	out, _, err = zm(t, web, "seat", "folder", "status", "analyst")
	require.NoError(t, err)
	assert.Contains(t, out, "  waits for its first seed here: nothing of it syncs on this node until it is seeded: zmina seat folder seed "+
		"analyst --dry-run lists what the first sync would publish, write and keep, zmina seat folder seed analyst does it\n")

	out, _, err = zm(t, web, "seat", "folder", "status", "--json")
	require.NoError(t, err)
	assert.Contains(t, out, `"seed_first": true`)

	c, err := crew.Load(web)
	require.NoError(t, err)

	var warns []string

	for _, n := range meshing.SeatFolderNotes(c, time.Now()) {
		if n.Level == "warn" {
			warns = append(warns, n.Text)
		}
	}

	require.Len(t, warns, 1)
	assert.Contains(t, warns[0], "analyst's folder notes waits for its first seed on this node: ")
	assert.Contains(t, warns[0], "zmina seat folder seed analyst --dry-run")

	_, _, err = zm(t, web, "seat", "folder", "seed", "analyst", "--dry-run")
	require.NoError(t, err)

	out, _, err = zm(t, web, "tick")
	require.NoError(t, err)
	assert.NotContains(t, out, "seat folder analyst", "a dry seed releases nothing")

	out, _, err = zm(t, web, "seat", "folder", "seed", "analyst")
	require.NoError(t, err)
	assert.Contains(t, out, "queued for the space 1 file (7 B): plan.md")

	require.NoError(t, os.WriteFile(filepath.Join(folder, "next.md"), []byte("# next\n"), 0o644))

	out, _, err = zm(t, web, "tick")
	require.NoError(t, err)
	assert.Contains(t, out, "space acme: seat folder analyst: queued for the space 1 file (7 B): next.md")

	_, _, err = zm(t, web, "space", "refresh")
	require.NoError(t, err)

	out, _, err = zm(t, web, "tick")
	require.NoError(t, err)
	assert.NotContains(t, out, "seat folder analyst")

	out, _, err = zm(t, web, "seat", "folder", "status", "analyst")
	require.NoError(t, err)
	assert.Contains(t, out, "agreed: 2 files at rev ")
	assert.Contains(t, out, "waiting to publish: none")
}

// A sync's lines say whose version took the path and where this node's went, and removals held back, once.
func TestSeatFolderLinesSayConflictsAndHeldRemovals(t *testing.T) {
	lines := meshing.SeatFolderLines(seatfolder.Report{
		Conflicts: []seatfolder.ConflictCopy{{Path: "n.md", Copy: "n.conflict-beta-20261212-140501.md", From: "beta", Over: "alpha"}},
		Guard:     "4 of the 5 files agreed are gone",
	}, false)
	assert.Equal(t, []string{
		"conflict: n.md changed here and on alpha at once: alpha's landed first and takes the path, this node's is kept beside it as n.conflict-beta-20261212-140501.md",
		"held: 4 of the 5 files agreed are gone",
	}, lines)

	again := meshing.SeatFolderLines(seatfolder.Report{Guard: "same", PrevGuard: "same"}, false)
	assert.Empty(t, again, "said once")
}
