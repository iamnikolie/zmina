package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/codex"
	"github.com/iamnikolie/zmina/internal/shift"
)

// The session-start hook (zmina pending --brief) is how a Claude seat learns its start's tag: at every source the role's
// own hook runs with (startup and resume too, since the boot line in its command names no tag), never run by hand or
// for another role.
func TestPendingBriefTellsTheTagAtEveryStart(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	a := &app{App: &cli.App{Out: os.Stderr, Err: os.Stderr, CrewFile: file}}
	require.NoError(t, a.withState(func(s *shift.Shift) error {
		rs := s.State.Role("dev")
		rs.Up, rs.Inbound, rs.Tag = true, true, "abcdefghijkl"

		return nil
	}))

	var record string

	require.NoError(t, a.withState(func(s *shift.Shift) error {
		record = s.Crew.Layout().HookTag("dev")

		return nil
	}))

	t.Setenv("ZMINA_ROLE", "dev")

	// Run by hand or for another role it tells no tag, and records none: no line of zmina's goes to the session yet.
	out, err := zmIn(t, file, "", "pending", "--role", "dev", "--brief")
	require.NoError(t, err)
	assert.NotContains(t, out, "abcdefghijkl", "by hand: no tag")
	assert.NoFileExists(t, record, "by hand: nothing recorded")

	t.Setenv("ZMINA_ROLE", "dispatcher")
	out, err = zmIn(t, file, `{"session_id":"sid-1","source":"startup"}`, "pending", "--role", "dev", "--brief")
	require.NoError(t, err)
	assert.NotContains(t, out, "abcdefghijkl", "another role: no tag")
	assert.NoFileExists(t, record, "another role: nothing recorded")

	t.Setenv("ZMINA_ROLE", "dev")

	for _, source := range []string{"startup", "resume", "clear", "compact"} {
		sid := "sid-" + source
		out, err := zmIn(t, file, `{"session_id":"`+sid+`","source":"`+source+`"}`, "pending", "--role", "dev", "--brief")
		require.NoError(t, err)
		assert.Contains(t, out, "starts with `[zmina:abcdefghijkl]`", source)

		// The hook that told it records the session it told: the evidence delivery waits for, which names no tag.
		raw, err := os.ReadFile(record)
		require.NoError(t, err, source)
		assert.Contains(t, string(raw), `"session_id":"`+sid+`"`, source)
		assert.NotContains(t, string(raw), "abcdefghijkl", "the record names a digest, never the tag")

		info, err := os.Stat(record)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}
}

// A seat started for real: its process's command line (the fake claude prints it) names no tag, while the tag its
// session-start hook prints is the one saved for this start.
func TestStartedSeatArgvNamesNoTag(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux")
	}

	file := testCrew(t, "  dev:\n    boot: hi dev\n")

	_, _, err := zm(t, file, "up", "dev")
	require.NoError(t, err)

	tag := stateOf(t, file).Roles["dev"].Tag
	require.Regexp(t, `^[a-z2-7]{12}$`, tag)

	var screen string

	require.Eventually(t, func() bool {
		screen, _, err = zm(t, file, "peek", "dev", "-n", "200")

		return err == nil && strings.Contains(screen, "--name")
	}, 15*time.Second, 100*time.Millisecond)

	assert.Contains(t, screen, "hi dev", "the boot went with the start")
	assert.Contains(t, screen, "[zmina:<tag>]", "naming where the tag comes from")
	assert.NotContains(t, screen, tag, "the command line names no tag")

	t.Setenv("ZMINA_ROLE", "dev")
	out, err := zmIn(t, file, `{"session_id":"sid-1","source":"startup"}`, "pending", "--role", "dev", "--brief")
	require.NoError(t, err)
	assert.Contains(t, out, "`[zmina:"+tag+"]`", "the hook tells this start's tag")
}

// A Codex bridge takes its boot from a file, once: read and removed as it starts, whether the bridge then runs or not.
func TestCodexBridgeTakesItsBootFile(t *testing.T) {
	dir := t.TempDir()
	path := codex.BootFile(filepath.Join(dir, "codex"), "zm-rev")
	require.NoError(t, codex.WriteBoot(path, "boot naming [zmina:abcdefghijkl]"))

	_, _, err := zm(t, testCrew(t, ""), "_codex", "--bin", filepath.Join(dir, "no-codex"), "--session", "zm-rev",
		"--state-dir", filepath.Join(dir, "codex"), "--boot-file", path)
	require.Error(t, err, "no codex to run")
	assert.NoFileExists(t, path, "read once: removed")

	_, _, err = zm(t, testCrew(t, ""), "_codex", "--bin", filepath.Join(dir, "no-codex"), "--session", "zm-rev",
		"--state-dir", filepath.Join(dir, "codex"), "--boot-file", path)
	require.ErrorContains(t, err, "boot file", "a boot file already taken: the bridge does not start without its boot")
}
