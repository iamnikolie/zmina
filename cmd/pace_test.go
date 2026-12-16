package cmd

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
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

// A task whose class waits for its plan's pace is made waiting on the pace, not handed, and task show says why; urgent work and a role
// with pace: off go. Normal work waits only from pace_normal points ahead (off by default).
func TestTaskNewIsPacedByItsClass(t *testing.T) {
	file := testCrew(t, "  dev: {}\n  alarms:\n    pace: off\nlimits:\n  claude: {pace_normal: 10}\n")

	c, err := crew.Load(file)
	require.NoError(t, err)

	tapSevenDay(t, c, 60, 4*24*time.Hour) // three sevenths of the week gone: 18 points ahead

	out, _, err := zm(t, file, "task", "new", "dev", "Fix the login")
	require.NoError(t, err)
	assert.Equal(t, "T-1 · dev · waits for pace: normal work waits while claude 60% with 42% of the week gone: ahead of pace (zmina limits)\n", out)

	out, _, err = zm(t, file, "task", "show", "T-1")
	require.NoError(t, err)
	assert.Contains(t, out, "T-1 · dev · waiting on pace · ")
	assert.Contains(t, out, "\npaced: since ")
	assert.Contains(t, out, ": normal work waits while claude 60%")

	rec := readTaskFile(t, file, "T-1")
	assert.Equal(t, "waiting", rec["state"])
	assert.Equal(t, "pace", rec["on"])
	assert.NotContains(t, rec, "delivery", "a paced task is not handed")
	require.Contains(t, rec, "paced")

	out, _, err = zm(t, file, "task", "new", "--class", "background", "dev", "Tidy the readme")
	require.NoError(t, err)
	assert.Contains(t, out, "T-2 · dev · waits for pace: background work waits")

	out, _, err = zm(t, file, "task", "new", "--class", "urgent", "dev", "The site is down")
	require.NoError(t, err)
	assert.Equal(t, "T-3 · dev\n", out, "urgent work never waits on pace")

	out, _, err = zm(t, file, "task", "new", "alarms", "Look at the alarms")
	require.NoError(t, err)
	assert.Equal(t, "T-4 · alarms\n", out, "pace: off")

	out, _, err = zm(t, file, "task", "new", "--json", "dev", "Fix the logout")
	require.NoError(t, err)
	assert.Contains(t, out, `"on": "pace"`)
	assert.Contains(t, out, `"paced": {`)
}

// With pace_normal off (the default) normal work goes ahead of pace as it always did; background work waits.
func TestTaskNewNormalWorkGoesWithPaceNormalOff(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	c, err := crew.Load(file)
	require.NoError(t, err)

	tapSevenDay(t, c, 90, 4*24*time.Hour)

	out, _, err := zm(t, file, "task", "new", "dev", "Fix the login")
	require.NoError(t, err)
	assert.Equal(t, "T-1 · dev\n", out)

	out, _, err = zm(t, file, "task", "new", "--class", "background", "dev", "Tidy the readme")
	require.NoError(t, err)
	assert.Contains(t, out, "T-2 · dev · waits for pace: background work waits while claude 90%")

	out, _, err = zm(t, file, "task", "new", "--loop", "--class", "urgent", "dev", "Look at the dev logs")
	require.NoError(t, err)
	assert.Equal(t, "T-3 · dev\n", out, "urgent loop work is made")
}

// The beat lets a paced task go once its class goes again: normal work before background work while the plan is still a little
// ahead, and task set --class urgent lets a paced task go at the next beat.
func TestPaceBeatLetsPacedWorkGoByClass(t *testing.T) {
	file := testCrew(t, "  dev: {}\nlimits:\n  claude: {pace_normal: 10}\n")
	c := mustCrew(t, file)

	tapSevenDay(t, c, 60, 4*24*time.Hour) // 18 points ahead: background and normal work wait

	for _, args := range [][]string{{"--class", "background", "dev", "Tidy the readme"}, {"dev", "Fix the login"},
		{"--class", "background", "dev", "Sort the issues"}} {
		out, _, err := zm(t, file, append([]string{"task", "new"}, args...)...)
		require.NoError(t, err)
		require.Contains(t, out, "waits for pace")
	}

	a := &app{App: &cli.App{Out: &bytes.Buffer{}, Err: &bytes.Buffer{}, CrewFile: file}}
	state := func(id string) task.State { return afterMergeTask(t, file, id).State }

	a.wired().Beat("pace", time.Now())
	assert.Equal(t, []task.State{task.Waiting, task.Waiting, task.Waiting}, []task.State{state("T-1"), state("T-2"), state("T-3")})

	// A later reset, a lower figure: about 3 points ahead, so normal work goes, background still waits.
	tapSevenDay(t, c, 45, 4*24*time.Hour+time.Hour)
	a.wired().Beat("pace", time.Now())
	assert.Equal(t, []task.State{task.Waiting, task.Open, task.Waiting}, []task.State{state("T-1"), state("T-2"), state("T-3")})
	assert.Nil(t, afterMergeTask(t, file, "T-2").Paced)

	_, _, err := zm(t, file, "task", "set", "T-3", "--class", "urgent")
	require.NoError(t, err)

	a.wired().Beat("pace", time.Now())
	assert.Equal(t, []task.State{task.Waiting, task.Open, task.Open}, []task.State{state("T-1"), state("T-2"), state("T-3")})

	out, _, err := zm(t, file, "log")
	require.NoError(t, err)
	assert.Contains(t, out, "task-unpaced")
}

// With reconcile: assign (restart off), paced tasks of a seat that is down start it once their class goes: two paced tasks do not stand in
// each other's way, the seat starts on the first and is handed the second; a seat that may not be started now keeps its tasks paced for
// the next beat.
func TestPaceBeatStartsADownSeatWithReconcileAssign(t *testing.T) {
	file := testCrew(t, assignSeats+assignOn)
	c := mustCrew(t, file)

	tapSevenDay(t, c, 60, 4*24*time.Hour)

	for _, asked := range []string{"Tidy the readme", "Sort the issues"} {
		out, _, err := zm(t, file, "task", "new", "--class", "background", "dev", asked)
		require.NoError(t, err)
		require.Contains(t, out, "waits for pace")
	}

	assert.False(t, isUp(t, file, "dev"), "a paced task starts no seat")

	// Under the line, but the seat was put down by hand: nothing goes, nothing is left open.
	tapSevenDay(t, c, 30, 4*24*time.Hour+time.Hour)
	withRole(t, file, "dev", func(rs *shift.RoleState) { rs.Held = true })

	a := &app{App: &cli.App{Out: &bytes.Buffer{}, Err: &bytes.Buffer{}, CrewFile: file}}
	a.wired().Beat("pace", time.Now())
	assert.False(t, isUp(t, file, "dev"))
	assert.True(t, readTask(t, file, "T-1").WaitsForPace())
	assert.True(t, readTask(t, file, "T-2").WaitsForPace())

	withRole(t, file, "dev", func(rs *shift.RoleState) { rs.Held = false })
	a.wired().Beat("pace", time.Now())

	assert.True(t, isUp(t, file, "dev"), "started on the first")
	assert.Len(t, eventsNamed(t, file, "assign-started"), 1)

	for _, id := range []string{"T-1", "T-2"} {
		got := readTask(t, file, id)
		assert.Equal(t, task.Open, got.State, id)
		assert.Nil(t, got.Paced, id)
		require.NotNil(t, got.Delivery, id+" is handed")
		assert.Equal(t, "dev", got.Delivery.Role, id)
	}

	inbox := strings.Join(inboxOf(t, file, "dev"), "\n")
	assert.Contains(t, inbox, "task accept T-1")
	assert.Contains(t, inbox, "task accept T-2")
}

// A task whose class goes again starts its seat although a task of a lower class still waits on the pace there.
func TestPaceBeatStartsTheEligibleTaskPastAPacedOne(t *testing.T) {
	file := testCrew(t, assignSeats+assignOn+"limits:\n  claude: {pace_normal: 10}\n")
	c := mustCrew(t, file)

	tapSevenDay(t, c, 60, 4*24*time.Hour) // 18 points ahead: background and normal work wait

	_, _, err := zm(t, file, "task", "new", "--class", "background", "dev", "Tidy the readme")
	require.NoError(t, err)
	_, _, err = zm(t, file, "task", "new", "dev", "Fix the login")
	require.NoError(t, err)

	tapSevenDay(t, c, 45, 4*24*time.Hour+time.Hour) // about 3 points ahead: normal work goes, background waits

	a := &app{App: &cli.App{Out: &bytes.Buffer{}, Err: &bytes.Buffer{}, CrewFile: file}}
	a.wired().Beat("pace", time.Now())

	assert.True(t, isUp(t, file, "dev"))
	assert.True(t, readTask(t, file, "T-1").WaitsForPace(), "background still waits")

	got := readTask(t, file, "T-2")
	assert.Equal(t, task.Open, got.State)
	require.NotNil(t, got.Delivery)
	assert.Contains(t, strings.Join(inboxOf(t, file, "dev"), "\n"), "task accept T-2")
}
