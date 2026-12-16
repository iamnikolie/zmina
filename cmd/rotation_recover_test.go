package cmd

import (
	"encoding/json"
	"testing"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A fresh start of a role that holds a task, by zmina up and by zmina restart --fresh, hands the task and keeps a record each,
// of its own kind; retry then finds the lines in the queue and hands nothing; one for a role that is down has no session to
// hand to.
func TestUpAndRestartFreshHandTheHeldTaskAndRetryHandsNothingTwice(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	_, _, err := zm(t, file, "task", "new", "dev", "Draw", "the", "logo")
	require.NoError(t, err)

	_, _, err = zm(t, file, "rotation", "retry", "dev")
	require.ErrorContains(t, err, "no rotation of it to retry")

	_, _, err = zm(t, file, "up", "dev")
	require.NoError(t, err)
	screenHas(t, file, "dev", "claude ")

	out, _, err := zm(t, file, "queue", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "restarted fresh: started by hand (zmina up)")
	assert.Contains(t, out, "Read handoff packet")

	out, _, err = zm(t, file, "rotation", "show", "dev", "--json")
	require.NoError(t, err)

	var r shift.Rotation
	require.NoError(t, json.Unmarshal([]byte(out), &r))
	assert.Equal(t, shift.KindUp, r.Kind)
	assert.Equal(t, []shift.RotationArtifact{{Task: "T-1"}}, r.Artifacts)
	assert.Len(t, r.Lines, 2)

	out, _, err = zm(t, file, "rotation", "retry", "dev")
	require.NoError(t, err)
	assert.Contains(t, out, "dev: T-1: left, its packet is already in its queue")

	_, _, err = zm(t, file, "restart", "dev", "--fresh")
	require.NoError(t, err)
	screenHas(t, file, "dev", "claude ")

	out, _, err = zm(t, file, "rotation", "show", "dev", "--json")
	require.NoError(t, err)

	r = shift.Rotation{}
	require.NoError(t, json.Unmarshal([]byte(out), &r))
	assert.Equal(t, shift.KindManual, r.Kind, "the restart is a rotation of its own")
	assert.Equal(t, []shift.RotationArtifact{{Task: "T-1"}}, r.Artifacts)
	assert.NotEmpty(t, r.Lines)
	assert.True(t, r.Open())

	out, _, err = zm(t, file, "rotation", "ls", "dev")
	require.NoError(t, err)
	assert.Contains(t, out, "manual")
	assert.Contains(t, out, "up ")

	// On its conversation: a record that closed resumed, and nothing handed.
	a := &app{App: &cli.App{CrewFile: file}}
	require.NoError(t, a.WithState(func(s *shift.Shift) error { s.State.Role("dev").LastSession = "previous-session"; return nil }))

	_, _, err = zm(t, file, "restart", "dev", "--continue")
	require.NoError(t, err)
	screenHas(t, file, "dev", "--resume previous-session")

	out, _, err = zm(t, file, "rotation", "show", "dev", "--json")
	require.NoError(t, err)

	r = shift.Rotation{}
	require.NoError(t, json.Unmarshal([]byte(out), &r))
	require.False(t, r.Open(), "%+v", r)
	assert.Equal(t, shift.OutcomeResumed, r.Closed.Outcome)

	_, _, err = zm(t, file, "down", "dev")
	require.NoError(t, err)

	_, _, err = zm(t, file, "rotation", "retry", "dev")
	require.ErrorContains(t, err, "closed resumed; only an open or a lost one is retried")
}
