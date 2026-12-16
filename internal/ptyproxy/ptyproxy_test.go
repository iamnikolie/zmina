package ptyproxy

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/term"
)

// wait is how long a step of a run may take; a step ends as soon as it is done.
const wait = 30 * time.Second

// screen is the terminal a test runs on: a pty whose far end the test reads and types on, its near end what Run is
// given as the terminal. No real terminal is touched.
type screen struct {
	t      *testing.T
	typed  *os.File
	term   *os.File
	before *term.State

	mu   sync.Mutex
	seen bytes.Buffer
}

func newScreen(t *testing.T) *screen {
	t.Helper()

	return readScreenUntil(t, "")
}

// Stop reading at the marker when a test needs to hang up the terminal.
// A blocked Read can keep the master open on Linux even after Close returns.
func readScreenUntil(t *testing.T, marker string) *screen {
	t.Helper()

	far, near, err := pty.Open()
	require.NoError(t, err)
	require.NoError(t, pty.Setsize(far, &pty.Winsize{Rows: 24, Cols: 80}))

	before, err := term.GetState(int(near.Fd()))
	require.NoError(t, err)

	s := &screen{t: t, typed: far, term: near, before: before}
	t.Cleanup(func() { _, _ = near.Close(), far.Close() })

	go func() {
		buf := make([]byte, 4096)

		for {
			n, err := far.Read(buf)
			s.mu.Lock()
			s.seen.Write(buf[:n])
			s.mu.Unlock()

			if err != nil || marker != "" && s.shows(marker) {
				return
			}
		}
	}()

	return s
}

func (s *screen) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.seen.String()
}

func (s *screen) shows(text string) bool { return strings.Contains(s.text(), text) }

func (s *screen) waitFor(text string) {
	s.t.Helper()

	require.Eventually(s.t, func() bool { return s.shows(text) }, wait, 10*time.Millisecond, "the terminal never showed %q: %q", text, s.text())
}

func (s *screen) typeText(text string) {
	s.t.Helper()

	_, err := s.typed.WriteString(text)
	require.NoError(s.t, err)
}

// restored says the terminal is as it was before the run.
func (s *screen) restored() {
	s.t.Helper()

	now, err := term.GetState(int(s.term.Fd()))
	require.NoError(s.t, err)
	assert.Equal(s.t, s.before, now, "the terminal is left as the run made it")
}

// run runs a shell script on the screen in the background, and returns what Run returns.
func (s *screen) run(script string, filter Filter) <-chan error {
	done := make(chan error, 1)

	go func() { done <- Run(exec.Command("sh", "-c", script), s.term, s.term, filter) }()

	return done
}

func result(t *testing.T, done <-chan error) error {
	t.Helper()

	select {
	case err := <-done:
		return err
	case <-time.After(wait):
		require.FailNow(t, "the run did not end")

		return nil
	}
}

// ready is what a script says once its pty is raw and without echo: what is typed before is not the run's to judge.
const ready = "stty raw -echo; echo ready; "

// upper is a filter that makes what is typed capitals.
type upper struct{}

func (upper) Feed(_ context.Context, p []byte) []byte { return bytes.ToUpper(p) }
func (upper) Hold() time.Duration                     { return 0 }
func (upper) Flush() []byte                           { return nil }

func TestInputGoesThroughTheFilterAndOutputComesBack(t *testing.T) {
	s := newScreen(t)
	done := s.run(ready+"read x; echo got:$x; exit 7", upper{})

	s.waitFor("ready")
	s.typeText("abc\n")
	s.waitFor("got:ABC")

	var ee *exec.ExitError

	require.ErrorAs(t, result(t, done), &ee)
	assert.Equal(t, 7, ee.ExitCode())
	s.restored()
}

// The terminal is raw while the command runs: what is typed reaches it a byte at a time, unechoed.
func TestTerminalIsRawWhileRunning(t *testing.T) {
	s := newScreen(t)
	done := s.run(ready+"read x; echo got:$x", upper{})

	s.waitFor("ready")

	state, err := term.GetState(int(s.term.Fd()))
	require.NoError(t, err)
	assert.NotEqual(t, s.before, state)

	s.typeText("q\n")
	require.NoError(t, result(t, done))
	s.restored()
}

// held is a filter that keeps what it is given until its hold runs out, then ends it with a line break.
type held struct {
	mu   sync.Mutex
	data []byte
}

func (h *held) Feed(_ context.Context, p []byte) []byte {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.data = append(h.data, p...)

	return nil
}

func (h *held) Hold() time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()

	if len(h.data) > 0 {
		return 20 * time.Millisecond
	}

	return 0
}

func (h *held) Flush() []byte {
	h.mu.Lock()
	defer h.mu.Unlock()

	out := append(h.data, '\n')
	h.data = nil

	return out
}

func TestFlushComesWhenTheHoldRunsOut(t *testing.T) {
	s := newScreen(t)
	done := s.run(ready+"read x; echo got:$x", &held{})

	s.waitFor("ready")
	s.typeText("q")
	s.waitFor("got:q")
	require.NoError(t, result(t, done))
	s.restored()
}

func TestExitStatusIsTheCommands(t *testing.T) {
	s := newScreen(t)

	var ee *exec.ExitError

	require.ErrorAs(t, result(t, s.run("exit 3", upper{})), &ee)
	assert.Equal(t, 3, ee.ExitCode())
	s.restored()

	s = newScreen(t)
	require.NoError(t, result(t, s.run("echo fine", upper{})))
	s.waitFor("fine")
	s.restored()

	s = newScreen(t)
	err := Run(exec.Command("zmina-no-such-program-ever"), s.term, s.term, upper{})
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrNoPty)
	s.restored()
}

func TestWindowSizeFollows(t *testing.T) {
	s := newScreen(t)
	done := s.run(ready+`while read x && [ -z "$x" ]; do stty size; done`, upper{})

	s.waitFor("ready")
	s.typeText("\n")
	s.waitFor("24 80")

	require.NoError(t, pty.Setsize(s.typed, &pty.Winsize{Rows: 31, Cols: 117}))
	require.NoError(t, syscall.Kill(os.Getpid(), syscall.SIGWINCH))

	// The signal is handled when it is, and a line asks for the size each time.
	require.Eventually(t, func() bool {
		s.typeText("\n")

		return s.shows("31 117")
	}, wait, 50*time.Millisecond)

	// Finish with a nonempty line while the terminal is still observable.
	s.typeText("quit\n")
	require.NoError(t, result(t, done))
	s.restored()
}

// boom is a filter whose input is more than it can take.
type boom struct{}

func (boom) Feed(context.Context, []byte) []byte { panic("boom") }
func (boom) Hold() time.Duration                 { return 0 }
func (boom) Flush() []byte                       { return nil }

func TestPanicOfTheBridgeEndsTheRunWithTheTerminalBack(t *testing.T) {
	s := newScreen(t)
	done := s.run(ready+"exec sleep 60", boom{})

	s.waitFor("ready")
	s.typeText("a")

	err := result(t, done)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "internal error in the terminal bridge: boom")
	s.restored()
}

func TestNoTerminalIsNotRun(t *testing.T) {
	in, out, err := os.Pipe()
	require.NoError(t, err)

	t.Cleanup(func() { _, _ = in.Close(), out.Close() })

	marker := t.TempDir() + "/ran"
	err = Run(exec.Command("sh", "-c", "touch "+marker), in, &bytes.Buffer{}, upper{})

	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrNoPty))
	assert.NoFileExists(t, marker, "a run that could not be set up starts nothing")
}
