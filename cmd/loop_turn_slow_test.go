//go:build slow

// The merge gate's make verify takes the machine's test turn: these run a real make and wait in real time for a held turn, so
// they run in make test and make test-slow, not in the fast gate (see AGENTS.md, the slow tag).

package cmd

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/turn"
)

// verifyMakefile is a make verify that says which turn it was given and who holds it: the slot file's own words.
func verifyMakefile(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	mk := "verify:\n\t@echo \"turn=$$ZMINA_TEST_TURN\"\n\t@cat \"$$ZMINA_TEST_TURN\"\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Makefile"), []byte(mk), 0o600))

	return dir
}

// make verify runs in the turn, passed down in ZMINA_TEST_TURN (so the test-fast inside does not wait for it), with the gate named
// as the holder; the turn is given back after.
func TestLoopMakeRunsInTheMachinesTurn(t *testing.T) {
	prefix := machineTurn(t)
	dir := verifyMakefile(t)

	out, err := cli.NewLoopEnv(nil, os.Environ()).Make(context.Background(), dir, "verify")
	require.NoError(t, err, out)
	assert.Contains(t, out, "turn="+prefix+".1")
	assert.Contains(t, out, "make verify (merge gate)", "a run that waits sees who holds the turn")
	assert.Contains(t, out, dir)
	assert.Empty(t, turn.Machine{Prefix: prefix, Slots: 1}.Look().Held, "the turn is given back")
}

// A turn held for a while is waited for in the queue, and make verify runs when it is free.
func TestLoopMakeWaitsForTheTurn(t *testing.T) {
	prefix := machineTurn(t)
	dir := verifyMakefile(t)

	release := holdSlot(t, prefix+".1")
	go func() { time.Sleep(300 * time.Millisecond); release() }()

	e := cli.NewLoopEnv(nil, os.Environ())
	e.TurnWait = time.Minute

	out, err := e.Make(context.Background(), dir, "verify")
	require.NoError(t, err, out)
	assert.Contains(t, out, "turn="+prefix+".1")
}

// A gate that runs inside a turn already (the process holds one) takes no second: it would wait for itself.
func TestLoopMakeInsideATurnTakesNone(t *testing.T) {
	prefix := machineTurn(t)
	dir := verifyMakefile(t)

	held := prefix + ".1"
	holdSlot(t, held)
	t.Setenv(turn.EnvTurn, held)

	e := cli.NewLoopEnv(nil, os.Environ())
	e.TurnWait = 50 * time.Millisecond

	out, err := e.Make(context.Background(), dir, "verify")
	require.NoError(t, err, out)
	assert.Contains(t, out, "turn=")
}
