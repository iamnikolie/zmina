package clitest

import (
	"bytes"
	"io"
	"path/filepath"
	"testing"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/codex"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/stretchr/testify/require"
)

// CodexSeatCrew is the Codex seats of a crew on a shared App Server daemon: the tools of such a seat run in the daemon's
// process, so they carry the seat's thread (CODEX_THREAD_ID) and no ZMINA_ROLE. A seat is up under a bridge pid, and the
// bridge's record in the crew's codex directory names its thread, as the real bridge writes it.
type CodexSeatCrew struct {
	File string
	Pids map[string]int
	// starter is the Claude session the daemon was started from, when a Claude role's tool started it: the daemon, and every
	// seat's tool on it, keeps it in its environment (CLAUDE_CODE_SESSION_ID). "" for a daemon started from a plain shell.
	Starter string
}

// CodexSeats is the crew-file lines of seats that run on the shared daemon, and what to put after them.
func CodexSeats(names ...string) string {
	var out string

	for _, name := range names {
		out += "  " + name + ":\n    runtime: codex\n    codex_transport: shared\n"
	}

	return out
}

// NewCodexSeatCrew brings the seats up on their threads (seat -> thread).
func NewCodexSeatCrew(t *testing.T, file string, threads map[string]string) *CodexSeatCrew {
	t.Helper()

	c := &CodexSeatCrew{File: file, Pids: map[string]int{}}
	reg := codex.Registry{Dir: filepath.Join(filepath.Dir(file), "codex")}
	pid := 5000

	for seat, thread := range threads {
		pid++
		c.Pids[seat] = pid

		require.NoError(t, reg.Save(codex.Record{Session: registry.Session{PID: pid, SessionID: thread, Name: seat}}))
	}

	a := Wired(&cli.App{Out: io.Discard, Err: io.Discard, CrewFile: file})
	require.NoError(t, a.WithState(func(s *shift.Shift) error {
		for seat := range threads {
			s.State.Role(seat).Up = true
		}

		return nil
	}))

	return c
}

// SeatTmux answers for the seats that run on the daemon: up under their bridge's pid. Every other role is the real tmux's.
type SeatTmux struct {
	shift.Tmux
	Pids map[string]int
}

func (m SeatTmux) Probe(name string) (tmux.Pane, error) {
	if pid, ok := m.Pids[name]; ok {
		return tmux.Pane{State: tmux.Up, PID: pid}, nil
	}

	return m.Tmux.Probe(name)
}

// Zm runs a command as a tool of the daemon does: the role is $ZMINA_ROLE ("" for a daemon's tool) and the thread is
// $CODEX_THREAD_ID.
func (c *CodexSeatCrew) Zm(t *testing.T, role, thread string, args ...string) (string, string, error) {
	t.Helper()

	t.Setenv("ZMINA_ROLE", role)
	t.Setenv("CLAUDE_CODE_SESSION_ID", c.Starter)
	t.Setenv("CODEX_THREAD_ID", thread)

	var out, errb bytes.Buffer

	root := TreeOver(Wired(&cli.App{Out: &out, Err: &errb, ShiftSeams: func(s *shift.Shift) { s.Tmux = SeatTmux{Tmux: s.Tmux, Pids: c.Pids} }}))
	root.SetArgs(append([]string{"--crew", c.File}, args...))
	err := root.Execute()

	return out.String(), errb.String(), err
}
