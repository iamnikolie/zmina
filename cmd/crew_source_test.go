package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/testgit"
)

// withSource turns on, for one test, what the package's tests keep off: a crew starts only from a committed crew file, and a seat
// edit is committed.
func withSource(t *testing.T) {
	t.Helper()

	keep, commits := cli.SourceOf, crew.SourceCommits
	cli.SourceOf, crew.SourceCommits = crew.ReadCrewSource, true

	t.Cleanup(func() { cli.SourceOf, crew.SourceCommits = keep, commits })
}

// officeClone is a clone with one commit and a crew/ folder, its remote a bare repository beside it.
func officeClone(t *testing.T) string {
	t.Helper()

	root := t.TempDir()
	testgit.Run(t, root, "init", "-q", "--bare", "-b", "main", "remote.git")
	testgit.Run(t, root, "clone", "-q", filepath.Join(root, "remote.git"), "office")

	clone := filepath.Join(root, "office")
	require.NoError(t, os.MkdirAll(filepath.Join(clone, "crew"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(clone, "README.md"), []byte("office\n"), 0o644))
	testgit.Run(t, clone, "add", "README.md")
	testgit.Run(t, clone, "commit", "-q", "-m", "start")
	testgit.Run(t, clone, "push", "-q", "-u", "origin", "main")

	return clone
}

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
