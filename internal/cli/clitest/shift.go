package clitest

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/doctor"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/sweep"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/stretchr/testify/require"
)

// OwnCrew is a crew whose dev is up and booted, run through zm: its file, its pane's pid and a way to publish its
// registry entry.
func OwnCrew(t *testing.T, zm Runner) (file string, pane func() int, session func(pid int, status string)) {
	t.Helper()

	file = Crew(t, "  dev: {}\n")
	dir := filepath.Dir(file)
	_, _, err := zm(t, file, "up", "dev")
	require.NoError(t, err)
	require.Eventually(t, func() bool { out, _, _ := zm(t, file, "peek", "dev"); return strings.Contains(out, "claude ") }, 15*time.Second, 50*time.Millisecond)

	pane = func() int {
		t.Helper()
		out, _, err := zm(t, file, "ls", "dev", "--json")
		require.NoError(t, err)
		var views []struct {
			PID int `json:"pid"`
		}
		require.NoError(t, json.Unmarshal([]byte(out), &views))
		require.Len(t, views, 1)
		return views[0].PID
	}
	session = func(pid int, status string) {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"pid": pid, "sessionId": "conv-1", "cwd": dir, "status": status})
		require.NoError(t, err)
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "ns", "sessions"), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "ns", "sessions", strconv.Itoa(pid)+".json"), raw, 0o600))
	}
	a := &cli.App{CrewFile: file}
	require.NoError(t, a.WithState(func(s *shift.Shift) error { s.State.Role("dev").Booted = time.Now(); return nil }))

	return file, pane, session
}

// PidTmux answers for a crew whose roles all run as one pid, with nothing on their screens.
type PidTmux struct {
	shift.Tmux
	PID int
}

func (t PidTmux) Probe(string) (tmux.Pane, error)   { return tmux.Pane{State: tmux.Up, PID: t.PID}, nil }
func (PidTmux) Prompt(string) (string, bool, error) { return "", true, nil }
func (PidTmux) Capture(string, int) (string, error) { return "", nil }
func (PidTmux) KeepScreens(string) error            { return nil }
func (PidTmux) Attached(string) (bool, error)       { return false, nil }

// SnapshotDir is every file of a crew directory (not its tmux or lock files) with its content.
func SnapshotDir(t *testing.T, dir string) map[string]string {
	t.Helper()

	out := map[string]string{}

	require.NoError(t, filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() == "lock" {
			return err
		}

		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}

		out[path] = string(raw)

		return nil
	}))

	return out
}

// ContextLines are the doctor's context check over the crew at path, a line each: level, then what it said.
func ContextLines(t *testing.T, path string) []string {
	t.Helper()

	c, err := crew.Load(path)
	require.NoError(t, err)

	var lines []string

	doctor.CheckContext(c, func(name, level, format string, args ...any) {
		lines = append(lines, level+" "+fmt.Sprintf(format, args...))
	})

	return lines
}

// InboxOf is what waits in a role's queue, as the saved state has it.
func InboxOf(t *testing.T, file, role string) []string {
	t.Helper()

	st := StateOf(t, file)

	return append([]string(nil), st.Role(role).Inbox...)
}

// Beat is one beat of a crew's ticker, as far as what others read of it goes.
func Beat(t *testing.T, file string) {
	t.Helper()

	a := Wired(&cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard})
	require.NoError(t, a.WithState(func(s *shift.Shift) error {
		s.State.LastTick = s.Now()

		return nil
	}))
}

// WithRole changes a role's saved state, as a command holding the lock would.
func WithRole(t *testing.T, file, role string, fn func(rs *shift.RoleState)) {
	t.Helper()

	a := Wired(&cli.App{Out: io.Discard, Err: io.Discard, CrewFile: file})
	require.NoError(t, a.WithState(func(s *shift.Shift) error { fn(s.State.Role(role)); return nil }))
}

// Marker is the later sweep's marker of the crew in file.
func Marker(t *testing.T, file string) sweep.Marker {
	t.Helper()

	return sweep.Read(MustCrew(t, file).Layout().LaterSweep())
}
