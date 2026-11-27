package shift

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The first beat after the ticker stood still tells the dispatcher how long, and which seats it found ended; the record of it
// (BeatGaps) holds for half an hour. A gap the machine slept through, with nothing ended, is only logged.
func TestFirstBeatAfterAGapTellsHowLongAndWhoEnded(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	f.s.Woke = time.Time{} // the host never slept
	f.s.Tick()
	require.True(t, f.tm.Has("harvester"))

	// 85h without a beat; harvester died meanwhile.
	since := *f.now
	*f.now = f.now.Add(85 * time.Hour)
	f.tm.die("harvester")
	f.s.Tick()

	i := slices.IndexFunc(f.s.State.Notes, func(n string) bool { return strings.HasPrefix(n, "the ticker was silent") })
	require.GreaterOrEqual(t, i, 0, "%v", f.s.State.Notes)
	assert.Equal(t, "the ticker was silent 3d (since "+since.In(f.s.Crew.Location()).Format("01-02 15:04")+"); ended meanwhile: harvester",
		f.s.State.Notes[i])
	assert.True(t, f.ev.has("", "beat-gap"))

	gaps := f.s.State.BeatGaps(*f.now)
	require.Len(t, gaps, 1)
	assert.Equal(t, []string{"harvester"}, gaps[0].Ended)
	assert.Equal(t, 85*time.Hour, gaps[0].Until.Sub(gaps[0].Since))
	assert.Empty(t, f.s.State.BeatGaps(f.now.Add(beatGapTold+time.Minute)), "on the record for half an hour")

	// A night the machine slept through, the beat a minute after the wake, nothing ended: logged, not told.
	f.s.State.Notes = nil
	f.s.Woke = f.now.Add(8 * time.Hour)
	*f.now = f.s.Woke.Add(time.Minute)
	f.s.Tick()

	assert.False(t, slices.ContainsFunc(f.s.State.Notes, func(n string) bool { return strings.HasPrefix(n, "the ticker was silent") }),
		"%v", f.s.State.Notes)
	assert.Empty(t, f.s.State.BeatGaps(*f.now), "nothing on the record either")
}

// A brief sleep does not explain hours of silence after the wake: the ticker was silent awake, and the dispatcher hears it though
// no seat ended. A beat that came soon after the wake is still only logged.
func TestBriefSleepDoesNotHideAwakeSilence(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	f.s.Woke = time.Time{}
	f.s.Tick()

	told := func() bool {
		return slices.ContainsFunc(f.s.State.Notes, func(n string) bool { return strings.HasPrefix(n, "the ticker was silent") })
	}

	// Slept two minutes after the beat, then three hours awake without one.
	last := *f.now
	f.s.Woke = last.Add(2 * time.Minute)
	*f.now = last.Add(3 * time.Hour)
	f.s.Tick()

	assert.True(t, told(), "%v", f.s.State.Notes)
	require.Len(t, f.s.State.BeatGaps(*f.now), 1)

	// A night asleep, the beat a minute after the wake: sleep explains it.
	f.s.State.Notes = nil
	last = *f.now
	f.s.Woke = last.Add(8 * time.Hour)
	*f.now = f.s.Woke.Add(time.Minute)
	f.s.Tick()

	assert.False(t, told(), "%v", f.s.State.Notes)
}

// A wake that is not between the two beats proves no sleep: a wall clock set back after the wake leaves the wake ahead of the
// beat, and the hours of silence are told; a wake from before the last beat is no sleep in this gap either.
func TestWakeOutsideTheGapProvesNoSleep(t *testing.T) {
	for _, tc := range []struct {
		name       string
		wake, beat time.Duration
	}{
		{"clock set back after the wake", 3 * time.Hour, 2 * time.Hour},
		{"wake before the last beat", -time.Minute, time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := fixtureWith(t, crewYAML)
			f.s.Woke = time.Time{}
			f.s.Tick()

			last := *f.now
			f.s.Woke = last.Add(tc.wake)
			*f.now = last.Add(tc.beat)
			f.s.Tick()

			assert.True(t, slices.ContainsFunc(f.s.State.Notes, func(n string) bool { return strings.HasPrefix(n, "the ticker was silent") }),
				"%v", f.s.State.Notes)
			assert.Len(t, f.s.State.BeatGaps(*f.now), 1)
		})
	}
}
