package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A crew whose file is in no git repository starts nothing, and says why; zmina crew source moves the file into a clone, commits it
// and links it, and then the crew starts. A seat edit is a commit there; a change not committed stops every start again.
func TestACrewStartsOnlyFromACommittedFile(t *testing.T) {
	crewFile := testCrew(t, "  dev: {}\n")
	withSource(t)

	out, _, err := zm(t, crewFile, "crew", "source")
	require.NoError(t, err)
	assert.Contains(t, out, "crew file: not in git")
	assert.Contains(t, out, "starts: no: the crew file")

	_, _, err = zm(t, crewFile, "up", "dev")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "dev: not started: the crew file")
	assert.Contains(t, err.Error(), "is in no git repository")

	clone := officeClone(t)
	target := filepath.Join(clone, "crew", "crew.yaml")
	before, err := os.ReadFile(crewFile)
	require.NoError(t, err)

	out, _, err = zm(t, crewFile, "crew", "source", target)
	require.NoError(t, err)
	assert.Contains(t, out, "committed")
	assert.Contains(t, out, "is now a link to")

	dest, err := filepath.EvalSymlinks(crewFile)
	require.NoError(t, err)
	real, err := filepath.EvalSymlinks(target)
	require.NoError(t, err)
	assert.Equal(t, real, dest)

	moved, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.Equal(t, string(before), string(moved), "the bytes went as they were")
	assert.Equal(t, "crew/crew.yaml", testgit.Run(t, clone, "show", "--name-only", "--format=", "HEAD"))

	out, _, err = zm(t, crewFile, "crew", "source")
	require.NoError(t, err)
	assert.Contains(t, out, "crew file: crew/crew.yaml in ")
	assert.Contains(t, out, "starts: yes")
	assert.Contains(t, out, "1 commit not pushed")

	// Run again: already done, nothing changes.
	out, _, err = zm(t, crewFile, "crew", "source", target)
	require.NoError(t, err)
	assert.Contains(t, out, "already is a link")

	// A seat edit writes through the link and is committed there.
	_, errOut, err := zm(t, crewFile, "seat", "set", "dev", "model=opus")
	require.NoError(t, err)
	assert.NotContains(t, errOut, "not committed")
	assert.Contains(t, errOut, "pushed 2 commits to origin/main; the other nodes of the crew take it by themselves")
	assert.Equal(t, "crew: dev: model", testgit.Run(t, clone, "log", "-1", "--format=%s"))
	assert.Equal(t, testgit.Run(t, clone, "rev-parse", "HEAD"), testgit.Run(t, clone, "rev-parse", "origin/main"), "pushed")
	assert.Empty(t, testgit.Run(t, clone, "status", "--porcelain"))

	fi, err := os.Lstat(crewFile)
	require.NoError(t, err)
	assert.NotZero(t, fi.Mode()&os.ModeSymlink, "the link stays a link")

	// A hand edit in the clone, not committed: nothing starts until it is.
	raw, err := os.ReadFile(target)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(target, append(raw, []byte("  scribe: {}\n")...), 0o644))

	_, _, err = zm(t, crewFile, "up", "dev")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "has changes not committed")

	out, _, err = zm(t, crewFile, "doctor")
	_ = err
	assert.Contains(t, out, "has changes not committed")
}
