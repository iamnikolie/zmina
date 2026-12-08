package cmd

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/limits"
)

// tapSevenDay writes what a status line drew of the Claude 7-day window: used, ending in left.
func tapSevenDay(t *testing.T, c *crew.Crew, used int, left time.Duration) {
	t.Helper()

	now := time.Now()
	_, err := limits.Tap(c.Layout().Limits(), []byte(fmt.Sprintf(`{"rate_limits":{"seven_day":{"used_percentage":%d,"resets_at":%d}}}`,
		used, now.Add(left).Unix())), now)
	require.NoError(t, err)
}

// task new --loop makes no task while the role's plan is spent ahead of the weekly pace, and says why; under the line, or for a role with
// pace: off, or without --loop, the task is made.
func TestTaskNewLoopWaitsAheadOfPace(t *testing.T) {
	file := testCrew(t, "  dev: {}\n  alarms:\n    pace: off\n")

	c, err := crew.Load(file)
	require.NoError(t, err)

	tapSevenDay(t, c, 60, 4*24*time.Hour) // three sevenths of the week gone

	out, _, err := zm(t, file, "task", "new", "--loop", "dev", "Look at the dev logs")
	require.NoError(t, err)
	assert.Equal(t, "not made: loop work for dev waits while claude 60% with 42% of the week gone: ahead of pace (zmina limits)\n", out)

	out, _, err = zm(t, file, "task", "new", "--loop", "--json", "dev", "Look at the dev logs")
	require.NoError(t, err)
	assert.Contains(t, out, `"made": false`)

	out, _, err = zm(t, file, "task", "ls", "--all")
	require.NoError(t, err)
	assert.NotContains(t, out, "T-1")

	out, _, err = zm(t, file, "task", "new", "--loop", "alarms", "Look at the alarms")
	require.NoError(t, err)
	assert.Equal(t, "T-1 · alarms\n", out, "pace: off is urgent work")

	out, _, err = zm(t, file, "task", "new", "dev", "Fix the login")
	require.NoError(t, err)
	assert.Equal(t, "T-2 · dev\n", out, "work that is not loop work is not paced")

	// A lower figure: the tap takes it only for another period, with a later reset.
	tapSevenDay(t, c, 30, 4*24*time.Hour+time.Hour)

	out, _, err = zm(t, file, "task", "new", "--loop", "dev", "Look at the dev logs")
	require.NoError(t, err)
	assert.Equal(t, "T-3 · dev\n", out, "under the line")
}

// A task carries a class: --class on task new and task set, the default of --loop background, task show says it when it is not
// plain normal; a class zmina does not know is refused.
func TestTaskClassIsSetAndShown(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	_, _, err := zm(t, file, "task", "new", "--class", "low", "dev", "Fix the login")
	require.ErrorContains(t, err, "one of urgent, normal, background")

	out, _, err := zm(t, file, "task", "new", "--class", "urgent", "dev", "Fix the login")
	require.NoError(t, err)
	assert.Equal(t, "T-1 · dev\n", out)

	out, _, err = zm(t, file, "task", "show", "T-1")
	require.NoError(t, err)
	assert.Contains(t, out, "\nclass: urgent\n")

	out, _, err = zm(t, file, "task", "show", "--json", "T-1")
	require.NoError(t, err)
	assert.Contains(t, out, `"class": "urgent"`)

	_, _, err = zm(t, file, "task", "new", "--loop", "dev", "Look at the dev logs")
	require.NoError(t, err)

	out, _, err = zm(t, file, "task", "show", "T-2")
	require.NoError(t, err)
	assert.Contains(t, out, "\nclass: background\n", "loop work is background")

	_, _, err = zm(t, file, "task", "new", "dev", "Tidy the readme")
	require.NoError(t, err)

	out, _, err = zm(t, file, "task", "show", "T-3")
	require.NoError(t, err)
	assert.NotContains(t, out, "class:", "plain normal says nothing")

	_, _, err = zm(t, file, "task", "set", "T-3", "--class", "background")
	require.NoError(t, err)

	out, _, err = zm(t, file, "task", "show", "T-3")
	require.NoError(t, err)
	assert.Contains(t, out, "\nclass: background\n")

	_, _, err = zm(t, file, "task", "set", "T-3", "--class", "-")
	require.NoError(t, err)

	out, _, err = zm(t, file, "task", "show", "--json", "T-3")
	require.NoError(t, err)
	assert.NotContains(t, out, `"class"`)

	_, _, err = zm(t, file, "task", "set", "T-3", "--class", "later")
	require.ErrorContains(t, err, "one of urgent, normal, background")
}
