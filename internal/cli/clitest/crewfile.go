package clitest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/stretchr/testify/require"
)

// CrewChanged are the crew-changed events of the crew at crewFile.
func CrewChanged(t *testing.T, crewFile string) []events.Event {
	t.Helper()

	evs, err := (&events.Log{Path: filepath.Join(filepath.Dir(crewFile), "events.jsonl")}).Read(events.Filter{})
	require.NoError(t, err)

	var out []events.Event

	for _, e := range evs {
		if e.Event == "crew-changed" {
			out = append(out, e)
		}
	}

	return out
}

// WithSource turns on, for one test, what the package's tests keep off: a crew starts only from a committed crew file, and a seat
// edit is committed.
func WithSource(t *testing.T) {
	t.Helper()

	keep, commits := cli.SourceOf, crew.SourceCommits
	cli.SourceOf, crew.SourceCommits = crew.ReadCrewSource, true

	t.Cleanup(func() { cli.SourceOf, crew.SourceCommits = keep, commits })
}

// OfficeClone is a clone with one commit and a crew/ folder, its remote a bare repository beside it.
func OfficeClone(t *testing.T) string {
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
