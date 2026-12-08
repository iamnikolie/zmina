package shift

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/iamnikolie/zmina/internal/task"
)

// pacedLimits sets what the beat reads of the Claude plan with its pace, as Collect gives it: the 7-day window at seven, ending in six days.
func (f fix) pacedLimits(seven float64) {
	r7 := f.now.Add(6 * 24 * time.Hour)
	r5 := f.now.Add(time.Hour)
	r := limits.Report{
		Claude: &limits.Claude{FiveHour: &limits.Window{Used: 1, Resets: &r5}, SevenDay: &limits.Window{Used: seven, Resets: &r7}, At: *f.now},
		Policy: f.s.Crew.LimitsPolicy(),
	}
	r.Pace = r.Paces(*f.now)
	f.s.Limits = &r
}

// A scheduled run is loop work: while its plan is spent ahead of the weekly pace it waits, said once, and goes once the plan is back under
// the line. A role with pace: off goes all the same.
func TestScheduledRunWaitsAheadOfPace(t *testing.T) {
	f := fixtureWith(t, "timezone: UTC\n"+crewYAML+"  nightly:\n    schedule: \"0 22 * * *\"\n    prompt: run the harvest\n"+
		"  urgent:\n    schedule: \"0 22 * * *\"\n    prompt: check the alarms\n    pace: off\n")

	*f.now = time.Date(2026, 10, 24, 21, 58, 0, 0, time.UTC)
	f.s.Tick()

	due := time.Date(2026, 10, 24, 22, 0, 0, 0, time.UTC)
	require.Equal(t, due, f.s.State.Role("nightly").NextRun)

	// 40% used with a seventh of the week gone: ahead.
	*f.now = due.Add(time.Minute)
	f.pacedLimits(40)
	f.s.Tick()

	require.Len(t, f.tk.list, 1, "only the unpaced role's run went")
	assert.Equal(t, "urgent", f.tk.list[0].Role)
	assert.Equal(t, due, f.s.State.Role("nightly").NextRun, "the paced run is still due")
	assert.Equal(t, 1, f.ev.count("nightly", "schedule-paced"))
	assert.False(t, f.ev.has("urgent", "schedule-paced"))
	assert.False(t, f.ev.has("nightly", "schedule-skipped"))

	// Still ahead a beat later: not said again.
	*f.now = f.now.Add(time.Minute)
	f.pacedLimits(40)
	f.s.limitBook = nil
	f.s.Tick()
	assert.Equal(t, 1, f.ev.count("nightly", "schedule-paced"))
	assert.Len(t, f.tk.list, 1)

	// Under the line: the run goes, once, and the next is tomorrow's.
	*f.now = f.now.Add(time.Minute)
	f.pacedLimits(10)
	f.s.Tick()

	require.Len(t, f.tk.list, 2)
	assert.Equal(t, "nightly", f.tk.list[1].Role)
	assert.Equal(t, due.Add(24*time.Hour), f.s.State.Role("nightly").NextRun)
}

// limits: pace: off paces nothing, and a report with no pace (no reset time, or none read) keeps nothing back.
func TestScheduledRunUnpacedByTheCrewFile(t *testing.T) {
	f := fixtureWith(t, "timezone: UTC\nlimits:\n  claude: {pace: off}\n"+crewYAML+"  nightly:\n    schedule: \"0 22 * * *\"\n    prompt: run the harvest\n")

	*f.now = time.Date(2026, 10, 24, 21, 58, 0, 0, time.UTC)
	f.s.Tick()

	*f.now = time.Date(2026, 10, 24, 22, 1, 0, 0, time.UTC)
	f.pacedLimits(90)
	f.s.Tick()

	require.Len(t, f.tk.list, 1)
	assert.False(t, f.ev.has("nightly", "schedule-paced"))

	_, waits := LoopWaits(f.s.Crew.Roles["nightly"], &limits.Report{Policy: limits.DefaultPolicy()})
	assert.False(t, waits)

	_, waits = LoopWaits(f.s.Crew.Roles["nightly"], nil)
	assert.False(t, waits)
}

// Work waits by its class: ahead of the line background work, from pace_normal points ahead normal work too, urgent never; a role with
// pace: off waits for nothing.
func TestClassWaitsByThePace(t *testing.T) {
	f := fixtureWith(t, "timezone: UTC\nlimits:\n  claude: {pace_normal: 10}\n"+crewYAML+"  alarms:\n    pace: off\n")
	dev, alarms := f.s.Crew.Roles["designer"], f.s.Crew.Roles["alarms"]

	waits := func(r *crew.Role, class task.Class) bool {
		_, w := ClassWaits(r, f.s.Limits, class)

		return w
	}

	// A seventh of the week gone (about 14%): 20% is ahead by less than 10 points, 30% by more.
	f.pacedLimits(20)
	assert.True(t, waits(dev, task.Background))
	assert.False(t, waits(dev, task.Normal))
	assert.False(t, waits(dev, task.Urgent))

	f.pacedLimits(30)
	assert.True(t, waits(dev, task.Background))
	assert.True(t, waits(dev, task.Normal))
	assert.False(t, waits(dev, task.Urgent))
	assert.False(t, waits(alarms, task.Background), "pace: off")

	f.pacedLimits(10)
	assert.False(t, waits(dev, task.Background), "under the line")
}
