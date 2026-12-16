package crewing

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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
