package shift

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
)

// fakeRotation writes a rotation of a kind into the role's record, as a restart does: prepared with the context it came at and
// the task it handed, started at a time.
func fakeRotation(t *testing.T, f fix, role, kind, task string, at time.Time, context int) {
	t.Helper()

	path := f.s.Crew.Layout().Rotations(role)
	id := fmt.Sprintf("%s-%s-%d", task, kind, at.UnixNano())

	require.NoError(t, appendRotationLine(path, rotationLine{ID: id, At: at.Add(-time.Minute).UTC(), Phase: PhasePrepared, Role: role,
		Kind: kind, Why: "context over restart_at", From: &RotationFrom{Context: context}, Artifacts: []RotationArtifact{{Task: task}}}))
	require.NoError(t, appendRotationLine(path, rotationLine{ID: id, At: at.UTC(), Phase: PhaseStarted}))
}

// A role restarted for restart_at five times on one task within four hours is told to the owner once, on his todo as a look:
// role, task, how many, over how long, the context, the likely cause. Fewer, older ones, another task's or idle restarts do
// not count, and a sixth restart tells nothing more.
func TestARoleThatRestartsAgainAndAgainIsToldOnce(t *testing.T) {
	f := restarting(t, "", 100_000, time.Minute)
	store := &asks.Store{Dir: f.s.Crew.Layout().Asks()}
	f.s.Asks = store
	now := *f.now

	// Not counted: one before the window, one of another task, one for restart_idle.
	fakeRotation(t, f, "designer", KindRestartAt, "T-1", now.Add(-5*time.Hour), 260_000)
	fakeRotation(t, f, "designer", KindRestartAt, "T-2", now.Add(-3*time.Hour), 260_000)
	fakeRotation(t, f, "designer", KindRestartIdle, "T-1", now.Add(-150*time.Minute), 120_000)

	for i := range 4 {
		fakeRotation(t, f, "designer", KindRestartAt, "T-1", now.Add(time.Duration(i-4)*40*time.Minute), 260_000)
	}

	assert.Empty(t, f.s.restartChurn("designer", KindRestartAt, []string{"T-1"}), "four in the window")
	assert.Empty(t, f.s.restartChurn("designer", KindRestartIdle, []string{"T-1"}), "an idle restart counts nothing")

	fakeRotation(t, f, "designer", KindRestartAt, "T-1", now, 260_000)

	line := f.s.restartChurn("designer", KindRestartAt, []string{"T-1"})
	assert.Regexp(t, `^designer: restarted 5 times on T-1: told the owner \(A-\d+\)$`, line)

	open := store.Pending()
	require.Len(t, open, 1)
	assert.Equal(t, asks.Check, open[0].Kind)
	assert.Equal(t, asks.Look, open[0].Class, "his digest, not his phone")
	assert.Equal(t, "designer keeps restarting on T-1", open[0].Title)
	assert.Equal(t, "T-1", open[0].Task)
	assert.Equal(t, ChurnText("designer", "T-1", 5, 160*time.Minute, 260_000), open[0].Text)
	assert.Equal(t, "designer has restarted 5 times on T-1 in the last 2h (every 40m or so), each time at about 260k of context "+
		"(its restart_at). Each fresh start fills up again soon, so it does little work between restarts. Likely cause: it starts "+
		"big and reads the same large docs again every time. A smaller start (its brief and boot docs) or a higher restart_at "+
		"for it would help.", open[0].Text)
	assert.True(t, f.ev.has("designer", "restart-churn"))

	// The sixth: told already.
	*f.now = now.Add(40 * time.Minute)
	fakeRotation(t, f, "designer", KindRestartAt, "T-1", *f.now, 260_000)
	assert.Empty(t, f.s.restartChurn("designer", KindRestartAt, []string{"T-1"}))
	assert.Len(t, store.Pending(), 1, "one note per churning task, not one per restart")

	// Without the owner's todo, the dispatcher is told.
	f.s.Asks = nil

	for i := range 5 {
		fakeRotation(t, f, "designer", KindRestartAt, "T-3", f.now.Add(time.Duration(i-4)*30*time.Minute), 0)
	}

	assert.Equal(t, "designer: restarted 5 times on T-3: told the dispatcher", f.s.restartChurn("designer", KindRestartAt,
		[]string{"T-3"}))
	assert.Contains(t, f.s.State.Notes, ChurnText("designer", "T-3", 5, 2*time.Hour, 0))
}

// The restart's finish is where it is told: four restarts on T-1 in the record, and the fifth, a real one, tells the owner.
func TestTheFifthRestartTellsTheOwner(t *testing.T) {
	f := restarting(t, "", 262_000, 6*time.Minute)
	store := &asks.Store{Dir: f.s.Crew.Layout().Asks()}
	f.s.Asks = store

	for i := range 4 {
		fakeRotation(t, f, "designer", KindRestartAt, "T-1", f.now.Add(time.Duration(i-4)*30*time.Minute), 262_000)
	}

	f.s.Tick()
	*f.now = f.now.Add(time.Minute)
	f.note(t, "T-1", *f.now)
	f.status("designer", "idle", *f.now)
	*f.now = f.now.Add(restartDueSettle + time.Minute)
	f.s.Tick()
	require.Len(t, f.s.Restarts, 1)

	out := f.finish(t)
	require.Len(t, out, 1)
	assert.Contains(t, out[0], "designer: restarted fresh (context 262k over restart_at 250k); note T-1 ")
	assert.Contains(t, out[0], "; designer: restarted 5 times on T-1: told the owner (A-")
	assert.Len(t, store.Pending(), 1)
}
