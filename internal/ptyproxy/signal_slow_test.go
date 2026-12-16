//go:build slow

// A signal sent to the test process while a command runs, and the command hung up by it: real signals and a process that
// has to end, which a loaded machine may take its time over (see AGENTS.md, the slow tag).

package ptyproxy

import (
	"os"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSignalEndsTheCommandWithTheTerminalBack(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT, syscall.SIGQUIT} {
		s := newScreen(t)
		done := s.run(ready+"exec sleep 60", upper{})

		s.waitFor("ready")
		require.NoError(t, syscall.Kill(os.Getpid(), sig))

		var se *SignalError

		require.ErrorAs(t, result(t, done), &se, sig.String())
		assert.Equal(t, sig, se.Signal)
		s.restored()
	}
}

// Closing the window must stop the child. Linux returns EIO for terminal
// settings after the master closes, so restoration is checked with a live
// terminal in TestWindowSizeFollows and the signal tests above.
func TestWindowHangupStopsTheCommand(t *testing.T) {
	s := readScreenUntil(t, "ready")
	done := s.run(ready+"exec sleep 60", upper{})
	s.waitFor("ready")

	require.NoError(t, s.typed.Close())
	require.Error(t, result(t, done))
}
