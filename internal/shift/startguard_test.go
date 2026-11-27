package shift

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func startedIn(did []string, name string) bool { return slices.Contains(did, "started "+name) }

// A role whose session keeps ending before its boot turn is over waits 5 min after the first such end, then 15 min after each
// next one in a row, before the beat starts it again; an end after a boot clears the row. The dispatcher: never marked broken,
// it is the one a host short of memory kept starting.
func TestLostBootBacksOffFiveThenFifteen(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	d := f.s.Crew.Dispatcher
	require.True(t, startedIn(f.s.Tick(), d), "the first start")

	die := func() []string {
		*f.now = f.now.Add(time.Minute)
		f.tm.die(d)

		return f.s.Tick()
	}

	said := func(did []string, what string) bool {
		return slices.ContainsFunc(did, func(l string) bool { return strings.Contains(l, what) })
	}

	did := die()
	require.True(t, said(did, "ended before its boot turn was over (1 in a row): not started again for 5m"), "%v", did)

	lost := *f.now

	*f.now = lost.Add(bootLostFirst - time.Minute)
	assert.False(t, startedIn(f.s.Tick(), d), "reopenPause is over, 5 min after the lost boot are not")

	*f.now = lost.Add(bootLostFirst)
	require.True(t, startedIn(f.s.Tick(), d), "5 min after the first lost boot")

	did = die()
	require.True(t, said(did, "(2 in a row): not started again for 15m"), "%v", did)

	ended := *f.now

	*f.now = ended.Add(reopenPause + time.Minute)
	assert.False(t, startedIn(f.s.Tick(), d), "reopenPause is over, the backoff is not")

	*f.now = ended.Add(bootLostAgain)
	require.True(t, startedIn(f.s.Tick(), d))

	did = die()
	require.True(t, said(did, "(3 in a row): not started again for 15m"), "%v", did)

	// This time it boots: a turn of its conversation ends after its start. Its next end clears the row.
	*f.now = f.now.Add(bootLostAgain)
	require.True(t, startedIn(f.s.Tick(), d))
	f.s.State.Role(d).LastSession = "sid-booted"
	f.rg.endedAt["sid-booted"] = f.now.Add(time.Minute).UTC()

	did = die()
	assert.False(t, said(did, "before its boot turn"), "%v", did)

	n, _ := f.s.bootLost(d)
	assert.Zero(t, n, "an end after a boot clears the row")
	assert.Zero(t, f.s.bootWait(d, *f.now))
}

// A host short of memory: the beat starts no role again, says so once, and starts it the first beat memory is enough again.
func TestShortOfMemoryHoldsStartsAndIsSaidOnce(t *testing.T) {
	f := crashed(t, "")
	f.s.MemoryLow = "MemAvailable 300 MiB of 7.8 GiB"

	did := f.s.Tick()
	assert.False(t, startedIn(did, "designer"))

	held := func() int {
		n := 0
		for _, note := range f.s.State.Notes {
			if strings.Contains(note, "not started, the host is short of memory (MemAvailable 300 MiB of 7.8 GiB)") {
				n++
			}
		}

		return n
	}
	assert.Equal(t, 1, held(), "%v", f.s.State.Notes)
	assert.True(t, f.ev.has("designer", "start-held"))

	for range 3 {
		*f.now = f.now.Add(time.Minute)
		assert.False(t, startedIn(f.s.Tick(), "designer"))
	}

	assert.Equal(t, 1, held(), "said once")

	f.s.MemoryLow = ""
	*f.now = f.now.Add(time.Minute)
	assert.True(t, startedIn(f.s.Tick(), "designer"))
	assert.False(t, f.s.State.RecordNotified[memoryLowKey], "the next shortage is said again")
}

// A beat that finds memory enough ends the shortage though it has no role to start: the role was started by hand meanwhile.
// The next shortage that holds a start is told again.
func TestMemoryEnoughOnABeatWithNothingToStartRearmsTheNote(t *testing.T) {
	f := crashed(t, "")
	f.s.MemoryLow = "low"
	f.s.Tick()
	require.Equal(t, 1, f.ev.count("designer", "start-held"))

	require.NoError(t, f.s.Up("designer"))

	f.s.MemoryLow = ""
	*f.now = f.now.Add(time.Hour)
	f.s.Tick()
	assert.False(t, f.s.State.RecordNotified[memoryLowKey], "a beat with memory enough ends the shortage")

	f.s.MemoryLow = "low"
	f.tm.die("designer")
	f.s.Tick()
	assert.Equal(t, 2, f.ev.count("designer", "start-held"), "a new shortage is told again")
}
