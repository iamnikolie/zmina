package shifting

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/roleops"
	"github.com/iamnikolie/zmina/internal/roleproc"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A resumed claude that exits at once (it found no such conversation) is reported as ended, never as up; a resume
// whose conversation is not under the namespace is refused before anything starts.
func TestUpResumeThatEndsAtOnce(t *testing.T) {
	settleSlowly(t)
	file := testCrew(t, "  dev: {}\n")
	roleproc.HasTranscript = realHasTranscript
	dir := filepath.Dir(file)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\necho 'No conversation found with session ID: abc-1'\nexit 1\n"), 0o700))

	_, _, err := zm(t, file, "up", "dev", "--resume=abc-1")
	require.ErrorContains(t, err, "no conversation abc-1 under")
	require.ErrorContains(t, err, "zmina up dev --fresh")

	require.NoError(t, os.MkdirAll(filepath.Join(dir, "ns", "projects", "p"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ns", "projects", "p", "abc-1.jsonl"), nil, 0o600))

	out, _, err := zm(t, file, "up", "dev", "--resume=abc-1")
	require.ErrorContains(t, err, "dev ended right after its start: No conversation found")
	assert.NotContains(t, out, "dev up as")
}

// settleSlowly gives a resumed start longer to end than up gives a real claude: on a machine where several suites run at
// once the fake claude may not have run in 1.5s, and the role would read as up.
func settleSlowly(t *testing.T) {
	old := roleops.UpSettle
	roleops.UpSettle = 6 * time.Second

	t.Cleanup(func() { roleops.UpSettle = old })
}

// realHasTranscript is the check as zmina runs it, kept before any test swaps it.
var realHasTranscript = roleproc.HasTranscript

// A namespace with no projects yet holds no conversation: one recorded elsewhere is not there.
func TestHasTranscriptOfAFreshNamespace(t *testing.T) {
	ns := t.TempDir()
	assert.False(t, realHasTranscript(ns, "abc-1"))
	require.NoError(t, os.MkdirAll(filepath.Join(ns, "projects", "p"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(ns, "projects", "p", "abc-1.jsonl"), nil, 0o600))
	assert.True(t, realHasTranscript(ns, "abc-1"))
	assert.False(t, realHasTranscript(ns, "../p/abc-1"))
}

// A plain up that resumes by the role's policy is checked the same way: a claude that ends at once is never «up».
func TestPlainUpThatResumesAndEndsAtOnce(t *testing.T) {
	settleSlowly(t)
	file := testCrew(t, "  dev:\n    resume: always\n")
	dir := filepath.Dir(file)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\necho 'No conversation found with session ID: abc-1'\nexit 1\n"), 0o700))
	a := over(&cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard})
	require.NoError(t, a.WithState(func(s *shift.Shift) error {
		s.State.Role("dev").LastSession, s.State.Role("dev").LastRuntime = "abc-1", "claude"
		return nil
	}))

	out, _, err := zm(t, file, "up", "dev")
	require.ErrorContains(t, err, "dev ended right after its start")
	assert.NotContains(t, out, "dev up as")
}

// A namespace whose path reads as a glob is taken literally.
func TestHasTranscriptInAGlobLikeNamespace(t *testing.T) {
	ns := filepath.Join(t.TempDir(), "profile[dev]")
	require.NoError(t, os.MkdirAll(filepath.Join(ns, "projects", "p"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(ns, "projects", "p", "abc-1.jsonl"), nil, 0o600))
	assert.True(t, realHasTranscript(ns, "abc-1"))
}

// Spaces in the namespace and a namespace reached through a symlink find their transcript too.
func TestHasTranscriptWithSpacesAndASymlink(t *testing.T) {
	real := filepath.Join(t.TempDir(), "my claude home")
	require.NoError(t, os.MkdirAll(filepath.Join(real, "projects", "a b"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(real, "projects", "a b", "abc-1.jsonl"), nil, 0o600))
	assert.True(t, realHasTranscript(real, "abc-1"))

	link := filepath.Join(t.TempDir(), "ns")
	require.NoError(t, os.Symlink(real, link))
	assert.True(t, realHasTranscript(link, "abc-1"))
	assert.False(t, realHasTranscript(link, "abc-2"))
}

// A projects dir that cannot be listed, or a project dir that cannot be searched, proves nothing: the resume goes on.
func TestHasTranscriptOfAnUnreadableNamespace(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}

	ns := t.TempDir()
	projects := filepath.Join(ns, "projects")
	require.NoError(t, os.MkdirAll(filepath.Join(projects, "p"), 0o700))
	require.NoError(t, os.Chmod(projects, 0o111))
	t.Cleanup(func() { _ = os.Chmod(projects, 0o700) })
	assert.True(t, realHasTranscript(ns, "abc-1"), "cannot list: unknown, not missing")

	require.NoError(t, os.Chmod(projects, 0o700))
	require.NoError(t, os.Chmod(filepath.Join(projects, "p"), 0o600))
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(projects, "p"), 0o700) })
	assert.True(t, realHasTranscript(ns, "abc-1"), "cannot search a project: unknown, not missing")
}

// Files under projects (.DS_Store, a link to a file, a dangling link) hold no conversation and prove nothing either
// way: a missing id is still missing.
func TestHasTranscriptSkipsFilesUnderProjects(t *testing.T) {
	ns := t.TempDir()
	projects := filepath.Join(ns, "projects")
	require.NoError(t, os.MkdirAll(filepath.Join(projects, "p"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(projects, ".DS_Store"), nil, 0o600))
	require.NoError(t, os.Symlink(filepath.Join(projects, ".DS_Store"), filepath.Join(projects, "to-file")))
	require.NoError(t, os.Symlink(filepath.Join(ns, "nowhere"), filepath.Join(projects, "dangling")))
	require.NoError(t, os.Symlink(filepath.Join(projects, ".DS_Store", "child"), filepath.Join(projects, "through-file")))
	assert.False(t, realHasTranscript(ns, "missing"))

	other := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(other, "abc-1.jsonl"), nil, 0o600))
	require.NoError(t, os.Symlink(other, filepath.Join(projects, "linked-dir")))
	assert.True(t, realHasTranscript(ns, "abc-1"), "a link to a project directory is followed")
}

// The way back a fresh restart names puts the conversation back where it ran: up --resume=<id> --dir starts the role in
// that directory. --dir goes only with an id to resume, and a directory that is gone is refused before anything starts.
func TestUpResumeInTheDirItRanIn(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	wt := t.TempDir()

	_, _, err := zm(t, file, "up", "dev", "--dir", wt)
	require.ErrorContains(t, err, "--dir goes with --resume=<session id>")

	_, _, err = zm(t, file, "up", "dev", "--resume", "--dir", wt)
	require.ErrorContains(t, err, "--dir goes with --resume=<session id>")

	_, _, err = zm(t, file, "up", "dev", "--resume=abc-1", "--dir", filepath.Join(wt, "gone"))
	require.ErrorContains(t, err, "no such directory")
	assert.False(t, stateOf(t, file).Role("dev").Up, "nothing started")

	_, _, err = zm(t, file, "up", "dev", "--resume=abc-1", "--dir="+wt)
	require.NoError(t, err)

	rs := stateOf(t, file).Role("dev")
	assert.Equal(t, wt, rs.Dir, "started where the conversation ran")
}
