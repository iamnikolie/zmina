package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/testgit"
)

// A temporary role is added, changed and removed in the store alone: the crew file, its clone and its history never see it. The
// owner's hand makes one, with expires and budget; zmina seat promote writes it into the crew file and commits it.
func TestSeatTempNeverReachesGitUntilPromoted(t *testing.T) {
	crewFile := testCrew(t, "  dev: {}\n")
	withSource(t)

	clone := officeClone(t)
	target := filepath.Join(clone, "crew", "crew.yaml")
	_, _, err := zm(t, crewFile, "crew", "source", target)
	require.NoError(t, err)

	before := string(mustRead(t, crewFile))
	commits := testgit.Run(t, clone, "rev-list", "--count", "HEAD")
	store := crew.Layout{Dir: filepath.Dir(crewFile)}.TempRoles()

	_, _, err = zm(t, crewFile, "seat", "add", "watcher", "--temp", "--expires", "3d")
	require.ErrorContains(t, err, "--budget")

	_, _, err = zm(t, crewFile, "seat", "add", "watcher", "--temp", "--expires", "40d", "--budget", "5")
	require.ErrorContains(t, err, "30 days at most")

	_, _, err = zm(t, crewFile, "seat", "add", "dev", "--temp", "--expires", "3d", "--budget", "5")
	require.ErrorContains(t, err, "already in the crew")

	t.Setenv("ZMINA_ROLE", "dev")
	_, _, err = zm(t, crewFile, "seat", "add", "watcher", "--temp", "--expires", "3d", "--budget", "5")
	require.ErrorContains(t, err, "owner's")
	t.Setenv("ZMINA_ROLE", "")

	out, _, err := zm(t, crewFile, "seat", "add", "watcher", "--temp", "--expires", "3d", "--budget", "5", "--about", "watch the dispatcher")
	require.NoError(t, err)
	assert.Contains(t, out, "temp-roles.yaml")

	_, _, err = zm(t, crewFile, "seat", "set", "watcher", "model=opus")
	require.NoError(t, err)

	_, _, err = zm(t, crewFile, "seat", "set", "watcher", "expires=")
	require.ErrorContains(t, err, "keeps its expires and budget")

	_, _, err = zm(t, crewFile, "seat", "add", "scout", "--temp", "--expires", "12h", "--budget", "2")
	require.NoError(t, err)
	_, _, err = zm(t, crewFile, "seat", "rm", "scout")
	require.NoError(t, err)

	raw, err := os.ReadFile(store)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "model: opus")
	assert.NotContains(t, string(raw), "scout")
	gone, err := os.ReadFile(crew.Layout{Dir: filepath.Dir(crewFile)}.TempGone())
	require.NoError(t, err)
	assert.Contains(t, string(gone), `-scout"`, "its spend stays the crew's")

	assert.Equal(t, before, string(mustRead(t, crewFile)), "the crew file is not touched")
	assert.Equal(t, commits, testgit.Run(t, clone, "rev-list", "--count", "HEAD"), "nothing is committed")
	assert.Empty(t, testgit.Run(t, clone, "status", "--porcelain"))

	out, _, err = zm(t, crewFile, "ls", "--json")
	require.NoError(t, err)
	assert.Contains(t, out, `"temp": true`)

	out, _, err = zm(t, crewFile, "ls", "--all")
	require.NoError(t, err)
	assert.Contains(t, out, "temp, until")

	t.Setenv("ZMINA_ROLE", "dev")
	_, _, err = zm(t, crewFile, "seat", "promote", "watcher")
	require.ErrorContains(t, err, "owner's")
	t.Setenv("ZMINA_ROLE", "")

	_, errOut, err := zm(t, crewFile, "seat", "promote", "watcher")
	require.NoError(t, err)
	assert.Contains(t, errOut, "pushed 2 commits to origin/main", "the promote is pushed at once, with the crew file's first commit")

	body := string(mustRead(t, crewFile))
	assert.Contains(t, body, "watcher:")
	assert.Contains(t, body, "model: opus")
	assert.Contains(t, body, "budget: 5")
	assert.NotContains(t, body, "expires")
	assert.Contains(t, testgit.Run(t, clone, "log", "-1", "--format=%s"), "watcher")
	assert.Empty(t, testgit.Run(t, clone, "status", "--porcelain"))

	raw, err = os.ReadFile(store)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "watcher")

	out, _, err = zm(t, crewFile, "ls", "--json")
	require.NoError(t, err)
	assert.NotContains(t, out, `"temp": true`)
}

// A promote cut short after it wrote the crew file leaves the entry in the store: the file wins, and promote run again drops it.
func TestSeatPromoteRepairsACutShortPromote(t *testing.T) {
	crewFile := testCrew(t, "  dev: {}\n  watcher: {about: watch}\n")
	store := crew.Layout{Dir: filepath.Dir(crewFile)}.TempRoles()
	require.NoError(t, os.MkdirAll(filepath.Dir(store), 0o700))
	require.NoError(t, os.WriteFile(store, []byte("roles:\n  watcher: {about: watch, expires: \"2099-01-01\", budget: 5}\n"), 0o600))

	out, _, err := zm(t, crewFile, "ls", "--json")
	require.NoError(t, err)
	assert.NotContains(t, out, `"temp": true`, "the crew file wins at the next load")

	out, _, err = zm(t, crewFile, "seat", "promote", "watcher")
	require.NoError(t, err)
	assert.Contains(t, out, "in the crew file already")

	raw, err := os.ReadFile(store)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "watcher")
}

// A temporary role is made on the crew's home only; one is not merged, placed or moved on another node.
func TestSeatTempOnlyOnHome(t *testing.T) {
	crewFile := testCrew(t, "  dev: {}\n")
	body := strings.Replace(string(mustRead(t, crewFile)), "roles:\n", "home: alpha\nnodes: {alpha: {}, beta: {}}\nroles:\n", 1)
	require.NoError(t, os.WriteFile(crewFile, []byte(body), 0o600))

	node := filepath.Join(os.Getenv("HOME"), ".zmina", "mesh", "node.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(node), 0o700))
	require.NoError(t, os.WriteFile(node, []byte(`{"name": "beta"}`), 0o600))

	_, _, err := zm(t, crewFile, "seat", "add", "watcher", "--temp", "--expires", "3d", "--budget", "5")
	require.ErrorContains(t, err, "made on the crew's home (alpha)")

	require.NoError(t, os.WriteFile(node, []byte(`{"name": "alpha"}`), 0o600))

	_, _, err = zm(t, crewFile, "seat", "add", "watcher", "--temp", "--expires", "3d", "--budget", "5")
	require.NoError(t, err)

	_, _, err = zm(t, crewFile, "seat", "place", "add", "watcher", "beta")
	require.ErrorContains(t, err, "temporary role")
	assert.NotContains(t, string(mustRead(t, crewFile)), "watcher")
}

// A role of the crew file that a temporary role works under is not removed: the temporary one would run as no role.
func TestSeatRmRefusesALeadOfATempRole(t *testing.T) {
	crewFile := testCrew(t, "  dev: {}\n")

	_, _, err := zm(t, crewFile, "seat", "add", "watcher", "--temp", "--expires", "3d", "--budget", "5", "--lead", "dev")
	require.NoError(t, err)

	_, _, err = zm(t, crewFile, "seat", "rm", "dev")
	require.ErrorContains(t, err, "leads the temporary role watcher")
	assert.Contains(t, string(mustRead(t, crewFile)), "dev:")

	_, _, err = zm(t, crewFile, "seat", "set", "watcher", "lead=")
	require.NoError(t, err)
	_, _, err = zm(t, crewFile, "seat", "rm", "dev")
	require.NoError(t, err)
}
