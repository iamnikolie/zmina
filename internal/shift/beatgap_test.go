package shift

import (
	"slices"
	"strconv"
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

// The owner hears of every silence longer than a quarter of an hour, slept through or not, once, as a reminder that rings on the
// next beat (the todo, the notify command, the plugins). The dispatcher hears what it did before.
func TestOwnerHearsOfASilenceOnceWhateverTheCause(t *testing.T) {
	for _, tc := range []struct {
		name  string
		gap   time.Duration
		woke  time.Duration // after the last beat; zero: the host never slept
		ended bool
		want  string // the line the owner gets; empty: nothing
		told  bool   // the dispatcher is told too
	}{
		{"ticker did not run", 50 * time.Minute, 0, false, "The shift stood still 50m (22:02–22:52): the ticker did not run.", true},
		{"machine slept, nothing ended", 50 * time.Minute, 49 * time.Minute, false,
			"The shift stood still 50m (22:02–22:52): the machine slept.", false},
		{"machine slept, a seat ended", 50 * time.Minute, 49 * time.Minute, true,
			"The shift stood still 50m (22:02–22:52): the machine slept. Seats that ended: harvester.", true},
		{"hours and minutes", 110 * time.Minute, 0, false, "The shift stood still 1h50m (22:02–23:52): the ticker did not run.", true},
		{"past midnight", 3 * time.Hour, 0, false, "The shift stood still 3h (03-02 22:02–03-03 01:02): the ticker did not run.", true},
		{"a quarter of an hour is no news", 15 * time.Minute, 0, false, "", true},
		{"ten minutes is no news", 10 * time.Minute, 0, false, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, _, as := alarmed(t)
			notifying(f)

			*f.now = time.Date(2026, 3, 2, 22, 2, 0, 0, f.s.Crew.Location())
			f.s.Woke = time.Time{}
			f.s.Tick()
			require.True(t, f.tm.Has("harvester"))

			last := *f.now
			if tc.woke > 0 {
				f.s.Woke = last.Add(tc.woke)
			}

			if tc.ended {
				f.tm.die("harvester")
			}

			*f.now = last.Add(tc.gap)
			f.s.Tick()

			said := slices.ContainsFunc(f.s.State.Notes, func(n string) bool { return strings.HasPrefix(n, "the ticker was silent") })
			assert.Equal(t, tc.told || tc.ended && tc.gap > beatGapMax, said, "the dispatcher: %v", f.s.State.Notes)
			assert.True(t, f.ev.has("", "beat-gap"))

			// The reminder rings on the next beat, pushed; it is news, not a check, so the todo stays empty.
			f.s.Rang = nil
			*f.now = f.now.Add(time.Minute)
			f.s.Tick()

			all, _, err := as.Scan()
			require.NoError(t, err)

			assert.Empty(t, all, "not on the todo")

			if tc.want == "" {
				assert.Empty(t, f.s.Rang)

				return
			}

			require.Len(t, f.s.Rang, 1)
			assert.Equal(t, tc.want, f.s.Rang[0].Notify)

			// Once: the next beats say nothing more of it.
			f.s.RungDone(f.s.Rang[0].ID, nil)
			f.s.Rang = nil
			*f.now = f.now.Add(time.Minute)
			f.s.Tick()
			assert.Empty(t, f.s.Rang)

			all, _, err = as.Scan()
			require.NoError(t, err)
			assert.Empty(t, all)
		})
	}
}

// A silence is told to the owner once, though the beat comes to it again (a beat that did not save its state); the keys of
// silences older than two days go.
func TestOwnerSilenceKeyIsOnePerSilenceAndExpires(t *testing.T) {
	f, al, _ := alarmed(t)

	since := *f.now
	*f.now = since.Add(time.Hour)
	f.s.Tick()

	key := beatGapOwnerKey + strconv.FormatInt(since.Unix(), 10)
	require.True(t, f.s.State.RecordNotified[key], "%v", f.s.State.RecordNotified)
	require.Len(t, al.Pending(), 1)

	g := BeatGap{Since: since, Until: *f.now}
	f.s.beatGapOwner(g, false)
	assert.Len(t, al.Pending(), 1, "the same silence is not told twice")

	f.s.beatGapOwner(BeatGap{Since: since.Add(beatGapOwnerKeep + time.Hour), Until: since.Add(beatGapOwnerKeep + 2*time.Hour)}, false)
	assert.NotContains(t, f.s.State.RecordNotified, key, "an old silence's key goes")
}
