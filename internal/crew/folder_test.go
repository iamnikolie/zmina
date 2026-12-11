package crew

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func folderWarnings(c *Crew) []string {
	var out []string

	for _, w := range c.Warnings {
		if strings.Contains(w, "folder") {
			out = append(out, w)
		}
	}

	return out
}

// folder: on a role placed on two nodes of a crew in an organization is one path under the role's dir on each node, with its
// skip globs and its shelf's cap.
func TestASeatFolderIsAPathUnderTheRolesDir(t *testing.T) {
	path := write(t, `org: acme
name: acme
namespace: /ns
dir: /srv/acme
home: alpha
nodes:
  alpha: {}
  beta: {dir: /data/acme}
roles:
  dispatcher: {}
  analyst: {place: [alpha, beta], twin: true, folder: notes/, folder_skip: ["data/**"]}
  roamer: {place: [alpha, beta], roam: true, folder: ./work/x, folder_max: 1G}
  ops: {place: [alpha, beta]}
`)

	alpha, beta := roamAt(t, path, "alpha"), roamAt(t, path, "beta")
	assert.Empty(t, folderWarnings(alpha))
	assert.Equal(t, []string{"analyst", "roamer"}, alpha.Foldered())

	f, ok := alpha.Folder(alpha.Roles["analyst"])
	assert.True(t, ok)
	assert.Equal(t, SeatFolder{Rel: "notes", Skip: []string{"data/**"}, Max: DefaultFolderMax}, f)
	assert.Equal(t, filepath.FromSlash("/srv/acme/notes"), alpha.FolderPath(alpha.Roles["analyst"]))
	assert.Equal(t, filepath.FromSlash("/data/acme/notes"), beta.FolderPath(beta.Roles["analyst"]))

	r, _ := alpha.Folder(alpha.Roles["roamer"])
	assert.Equal(t, "work/x", r.Rel)
	assert.Equal(t, int64(1<<30), r.Max)

	_, ok = alpha.Folder(alpha.Roles["ops"])
	assert.False(t, ok)
	assert.Empty(t, alpha.FolderPath(alpha.Roles["ops"]))
	assert.Equal(t, filepath.FromSlash("/srv/acme/x/seat-folder/analyst.json"), Layout{Dir: filepath.FromSlash("/srv/acme/x")}.SeatFolderState("analyst"))
}

// folder: is refused, with a load warning, where it cannot hold; the role runs as it would without it.
func TestASeatFolderIsRefusedWhereItCannotHold(t *testing.T) {
	path := write(t, `org: acme
name: acme
namespace: /ns
home: alpha
nodes:
  alpha: {}
  beta: {}
roles:
  dispatcher: {folder: d}
  abs: {place: [alpha, beta], folder: /srv/x}
  tilde: {place: [alpha, beta], folder: ~/x}
  up: {place: [alpha, beta], folder: a/../../x}
  self: {place: [alpha, beta], folder: ./}
  lone: {place: beta, folder: x}
  pool: {place: [alpha, beta], instances: 3, folder: x}
  glob: {place: [alpha, beta], folder: x, folder_skip: ["[a"]}
  max: {place: [alpha, beta], folder: x, folder_max: lots}
  stray: {place: [alpha, beta], folder_skip: ["*.csv"]}
`)

	c := roamAt(t, path, "alpha")
	assert.Empty(t, c.Foldered())

	w := strings.Join(folderWarnings(c), "\n")
	for _, want := range []string{
		"role dispatcher: folder: is ignored: the dispatcher has no seat folder",
		`role abs: folder: is ignored: "/srv/x" is absolute`,
		`role tilde: folder: is ignored: "~/x" is absolute`,
		`role up: folder: is ignored: "a/../../x" has '..'`,
		"role self: folder: is ignored: it names the role's dir itself",
		"role lone: folder: is ignored: its place lists fewer than two nodes",
		"role pool: folder: is ignored: a pool (instances: 3)",
		`role glob: folder: is ignored: folder_skip "[a"`,
		`role max: folder: is ignored: folder_max "lots"`,
		"role stray: folder_skip and folder_max mean nothing without folder:, ignored",
	} {
		assert.Contains(t, w, want)
	}

	noOrg := write(t, `name: acme
namespace: /ns
home: alpha
nodes: {alpha: {}, beta: {}}
roles:
  dispatcher: {}
  analyst: {place: [alpha, beta], folder: x}
`)
	c = roamAt(t, noOrg, "alpha")
	assert.Empty(t, c.Foldered())
	assert.Contains(t, strings.Join(folderWarnings(c), "\n"), "role analyst: folder: is ignored: the crew's file says no org:")
}
