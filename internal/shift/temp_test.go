package shift

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/alarm"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/task"
)

// tempFix is the fixture's crew with a store of temporary roles beside its file, loaded again so that they are merged.
func tempFix(t *testing.T, store string) fix {
	t.Helper()

	f := fixtureWith(t, crewYAML)
	writeStore(t, f, store)

	c, err := crew.Load(f.s.Crew.Path)
	require.NoError(t, err)
	require.True(t, c.Roles["watcher"].Temp())

	f.s.Crew = c
	f.s.Alarms = &alarm.Store{Dir: c.Layout().Alarms()}

	return f
}

func writeStore(t *testing.T, f fix, store string) {
	t.Helper()

	p := f.s.Crew.Layout().TempRoles()
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
	require.NoError(t, os.WriteFile(p, []byte(store), 0o600))
}

func storeText(t *testing.T, f fix) string {
	t.Helper()

	raw, err := os.ReadFile(f.s.Crew.Layout().TempRoles())
	require.NoError(t, err)

	return string(raw)
}

// The fixture's clock is 2026-10-24 12:00 UTC: the seat expires a day later.
const watcherStore = "roles:\n  watcher:\n    keep: always\n    expires: \"2026-10-25T12:00:00Z\"\n    budget: 5\n"

// Past its expires a temporary role is released as an idle one is (asked to park, what it left parked, put down), then removed from
// the store with a tombstone, its alarms taken off and the dispatcher told; it is never started again.
func TestExpiredTempRoleIsReleasedRemovedAndNotRestarted(t *testing.T) {
	f := tempFix(t, watcherStore)

	f.s.Tick()
	require.True(t, f.tm.Has("watcher"), "keep: always, before its expires")

	f.tk.list = []task.Task{{ID: "T-1", Role: "watcher", State: task.Open, Title: "watch the dispatcher"}}
	al, err := f.s.Alarms.Add(alarm.Alarm{Kind: alarm.Remind, Role: "watcher", Text: "look again", At: f.now.Add(48 * time.Hour)}, *f.now)
	require.NoError(t, err)

	*f.now = time.Date(2026, 10, 25, 12, 30, 0, 0, time.UTC)
	f.status("watcher", "idle", f.now.Add(-10*time.Minute))
	f.s.Tick()
	require.True(t, f.tm.Has("watcher"), "asked to park first")
	require.NotEmpty(t, f.tm.typed["watcher"])
	assert.Contains(t, f.tm.typed["watcher"][len(f.tm.typed["watcher"])-1], "[zmina release]")
	assert.Equal(t, "its temporary seat expired 2026-10-25T12:00:00Z", f.s.StartBlock("watcher", *f.now))

	*f.now = f.now.Add(releaseWait)
	f.status("watcher", "idle", f.now.Add(-10*time.Minute))
	f.s.Tick()
	require.False(t, f.tm.Has("watcher"), "put down")
	require.NoError(t, f.s.FinishDown("watcher"))
	tk, _ := f.tk.Get("T-1")
	assert.Equal(t, task.Parked, tk.State)
	assert.Contains(t, storeText(t, f), "watcher", "removed only once it is down")

	*f.now = f.now.Add(time.Minute)
	f.s.Tick()
	assert.False(t, f.tm.Has("watcher"), "not started again")
	assert.NotContains(t, storeText(t, f), "watcher")
	assert.True(t, f.ev.has("watcher", "temp-removed"))
	assert.Contains(t, strings.Join(f.s.State.Notes, "|"), "watcher: temporary seat expired 2026-10-25T12:00:00Z; released and removed")

	got, err := f.s.Alarms.Get(al.ID)
	require.NoError(t, err)
	assert.Equal(t, alarm.Off, got.State)

	c, err := crew.Load(f.s.Crew.Path)
	require.NoError(t, err)
	assert.Nil(t, c.Roles["watcher"])
	require.Len(t, c.GoneTemp(), 1)
	assert.Equal(t, "zm-watcher", c.GoneTemp()[0].Session, "its spend is still the crew's")

	*f.now = f.now.Add(time.Hour)
	f.s.Tick()
	assert.False(t, f.tm.Has("watcher"))
	assert.ErrorContains(t, f.s.Up("watcher"), "temporary seat expired")
}

// One that does not go quiet (a terminal attached) is put down at the grace.
func TestExpiredTempRoleIsForcedAfterTheGrace(t *testing.T) {
	f := tempFix(t, watcherStore)

	f.s.Tick()
	require.True(t, f.tm.Has("watcher"))
	f.tm.attached["watcher"] = true

	*f.now = time.Date(2026, 10, 25, 12, 30, 0, 0, time.UTC)
	f.status("watcher", "idle", f.now.Add(-10*time.Minute))
	f.s.Tick()
	*f.now = f.now.Add(releaseWait)
	f.s.Tick()
	assert.True(t, f.tm.Has("watcher"), "an attached terminal is waited for")

	*f.now = f.now.Add(tempGrace)
	f.s.Tick()
	assert.False(t, f.tm.Has("watcher"), "the grace is over")
}

// An expires moved since the beat read the crew (a seat set) keeps the role: the removal compares it under the lock.
func TestExtendedTempRoleIsNotRemoved(t *testing.T) {
	f := tempFix(t, strings.Replace(watcherStore, "keep: always", "keep: manual", 1))

	*f.now = time.Date(2026, 10, 25, 12, 30, 0, 0, time.UTC)
	writeStore(t, f, strings.Replace(watcherStore, "2026-10-25T12:00:00Z", "2026-10-28T12:00:00Z", 1))

	f.s.Tick()
	assert.Contains(t, storeText(t, f), "2026-10-28T12:00:00Z")
	assert.False(t, f.ev.has("watcher", "temp-removed"))
}

// The beat drops a store entry the crew file has too (a promote cut short).
func TestBeatDropsAShadowedTempEntry(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	writeStore(t, f, "roles:\n  designer: {expires: \"2026-10-25T12:00:00Z\", budget: 5}\n")

	c, err := crew.Load(f.s.Crew.Path)
	require.NoError(t, err)
	assert.False(t, c.Roles["designer"].Temp())
	f.s.Crew = c

	f.s.Tick()
	assert.NotContains(t, storeText(t, f), "designer")
}

// A scheduled run of a temporary role past its expires records no task and starts nothing.
func TestExpiredTempRoleRunsNoSchedule(t *testing.T) {
	f := tempFix(t, strings.Replace(watcherStore, "keep: always", "keep: manual\n    schedule: \"0 * * * *\"\n    prompt: look", 1))

	f.s.Tick()
	require.False(t, f.s.State.Role("watcher").NextRun.IsZero())

	*f.now = time.Date(2026, 10, 25, 14, 30, 0, 0, time.UTC)
	f.s.Tick()
	assert.False(t, f.tm.Has("watcher"))
	assert.Empty(t, f.tk.list, "no run's task")
}

// An expires moved since the beat read the crew keeps what the role holds too: nothing is parked before the store, read again under
// the lock, says the role is still expired.
func TestExtendedTempRoleKeepsItsTasks(t *testing.T) {
	f := tempFix(t, strings.Replace(watcherStore, "keep: always", "keep: manual", 1))
	f.tk.list = []task.Task{{ID: "T-1", Role: "watcher", State: task.Open, Title: "watch"}}

	*f.now = time.Date(2026, 10, 25, 12, 30, 0, 0, time.UTC)
	writeStore(t, f, strings.Replace(watcherStore, "2026-10-25T12:00:00Z", "2026-10-28T12:00:00Z", 1))

	f.s.Tick()
	assert.Contains(t, storeText(t, f), "2026-10-28T12:00:00Z")
	tk, _ := f.tk.Get("T-1")
	assert.Equal(t, task.Open, tk.State)
}

// An up role whose expires moved since the beat read the crew is not released.
func TestExtendedTempRoleIsNotReleased(t *testing.T) {
	f := tempFix(t, watcherStore)

	f.s.Tick()
	require.True(t, f.tm.Has("watcher"))

	*f.now = time.Date(2026, 10, 25, 12, 30, 0, 0, time.UTC)
	f.status("watcher", "idle", f.now.Add(-10*time.Minute))
	writeStore(t, f, strings.Replace(watcherStore, "2026-10-25T12:00:00Z", "2026-10-28T12:00:00Z", 1))

	f.s.Tick()
	assert.True(t, f.tm.Has("watcher"))
	assert.True(t, f.s.State.Role("watcher").Releasing.IsZero())
	assert.False(t, f.ev.has("watcher", "releasing"))
}

// An entry the load leaves out (its lead is no role) runs as no role; past its expires it is still removed, with its tombstone.
func TestLeftOutTempEntryIsRemovedAtItsEnd(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	writeStore(t, f, "roles:\n  watcher: {lead: gone, expires: \"2026-10-25T12:00:00Z\", budget: 5}\n")

	c, err := crew.Load(f.s.Crew.Path)
	require.NoError(t, err)
	require.Nil(t, c.Roles["watcher"])
	require.Len(t, c.TempLeftOut(), 1)
	f.s.Crew = c

	f.s.Tick()
	assert.Contains(t, storeText(t, f), "watcher", "kept until its expires")

	*f.now = time.Date(2026, 10, 25, 12, 30, 0, 0, time.UTC)
	f.s.Tick()
	assert.NotContains(t, storeText(t, f), "watcher")
	assert.True(t, f.ev.has("watcher", "temp-removed"))

	c, err = crew.Load(f.s.Crew.Path)
	require.NoError(t, err)
	require.Len(t, c.GoneTemp(), 1)
	assert.Equal(t, "zm-watcher", c.GoneTemp()[0].Session)
}
