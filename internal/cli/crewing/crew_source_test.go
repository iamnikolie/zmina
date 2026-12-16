package crewing

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/testgit"
)

// zmina crew source never takes one of two different files for the other: the owner makes them one first.
func TestCrewSourceRefusesAnotherFileThere(t *testing.T) {
	crewFile := testCrew(t, "  dev: {}\n")
	withSource(t)

	clone := officeClone(t)
	target := filepath.Join(clone, "crew", "crew.yaml")
	require.NoError(t, os.WriteFile(target, []byte("roles: {dispatcher: {}}\n"), 0o644))

	out, _, err := zm(t, crewFile, "crew", "source", target)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "holds another crew file")
	assert.Contains(t, out, "-roles: {dispatcher: {}}")

	fi, err := os.Lstat(crewFile)
	require.NoError(t, err)
	assert.Zero(t, fi.Mode()&os.ModeSymlink, "the crew's file stays where it was")

	// A folder in no repository is refused too.
	_, _, err = zm(t, crewFile, "crew", "source", filepath.Join(t.TempDir(), "crew.yaml"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "in no git repository")

	// And a role does not run it.
	t.Setenv("ZMINA_ROLE", "dev")
	_, _, err = zm(t, crewFile, "crew", "source", target)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "is the owner's")
}

// --use-clone: the clone holds the crew's next file, and the crew takes it once it is committed there; the file it had stays in the
// history, so a restore brings it back.
func TestCrewSourceUseClone(t *testing.T) {
	crewFile := testCrew(t, "  dev: {}\n")
	withSource(t)

	before, err := os.ReadFile(crewFile)
	require.NoError(t, err)

	clone := officeClone(t)
	target := filepath.Join(clone, "crew", "crew.yaml")
	next := strings.Replace(string(before), "  dev: {}\n", "  dev: {model: opus}\n", 1)
	require.NoError(t, os.WriteFile(target, []byte(next), 0o644))

	_, _, err = zm(t, crewFile, "crew", "source", target, "--use-clone")
	require.Error(t, err, "not committed in the clone")
	assert.Contains(t, err.Error(), "not committed")

	testgit.Run(t, clone, "add", "crew/crew.yaml")
	testgit.Run(t, clone, "commit", "-q", "-m", "crew")

	out, _, err := zm(t, crewFile, "crew", "source", target, "--use-clone")
	require.NoError(t, err)
	assert.Contains(t, out, "+  dev: {model: opus}")
	assert.Contains(t, out, "is now a link to")

	now, err := os.ReadFile(crewFile)
	require.NoError(t, err)
	assert.Equal(t, next, string(now))

	out, _, err = zm(t, crewFile, "crew", "history")
	require.NoError(t, err)
	assert.Contains(t, out, "zmina crew source --use-clone")

	_, _, err = zm(t, crewFile, "crew", "source", "--use-clone")
	require.Error(t, err)
}
