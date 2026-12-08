package shift

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/task"
)

// polling is a crew with a poller every five minutes (restart_done 60k), its first run done and its conversation at
// a size, idle since that run; the next run is due at the next beat.
func polling(t *testing.T, keys string, context int) fix {
	t.Helper()

	f := fixtureWith(t, "timezone: UTC\nrestart_done: 60k\n"+crewYAML+"  poller:\n    schedule: \"*/5 * * * *\"\n    prompt: look at the queue\n"+keys)
	*f.now = time.Date(2026, 10, 24, 9, 58, 0, 0, time.UTC)
	f.s.Tick()

	*f.now = f.now.Add(3 * time.Minute)
	f.s.Tick()
	require.True(t, f.tm.Has("poller"), "the first run starts it")
	require.Len(t, f.tk.list, 1)

	*f.now = f.now.Add(bootPause)
	f.status("poller", "idle", *f.now)
	f.s.Tick()
	require.Equal(t, []string{"[zmina T-1, scheduled] look at the queue"}, f.tm.typed["poller"])

	closed := f.now.Add(time.Minute).UTC()
	f.tk.list[0].State, f.tk.list[0].Closed = task.Done, &task.Closure{By: "poller", At: closed, State: task.Done}

	*f.now = time.Date(2026, 10, 24, 10, 5, 30, 0, time.UTC)
	f.rg.activity = map[string]registry.Activity{}
	f.idle("poller", context, 3*time.Minute)

	return f
}

// A poller of fresh_each_run whose conversation grew past restart_done is restarted fresh for its next run: the run's
// prompt goes to the fresh session, behind the line that says why.
func TestFreshEachRunStartsAScheduledRoleFresh(t *testing.T) {
	f := polling(t, "    fresh_each_run: true\n", 80_000)

	did := f.s.Tick()
	require.Len(t, f.tk.list, 2, "the run is recorded")
	require.Len(t, f.s.Restarts, 1, "%v", did)
	assert.Contains(t, did, "poller: scheduled run T-2 (fresh_each_run): context 80k over restart_done 60k; restarting fresh")
	assert.Contains(t, f.tm.typed["poller"], "/exit")
	assert.NotContains(t, f.tm.typed["poller"], "[zmina T-2, scheduled] look at the queue", "not into the old conversation")
	assert.False(t, f.ev.has("poller", "restart-asked"), "no note is asked for")
	assert.Equal(t, KindRestartDone, rotationKind(f.s.Restarts[0].Why, f.s.Restarts[0].Done), "a restart between tasks")

	out := f.finish(t)
	require.Len(t, out, 1)
	assert.Equal(t, "poller: restarted fresh (scheduled run T-2 (fresh_each_run): context 80k over restart_done 60k)", out[0])
	assert.Empty(t, f.s.Resumed("poller"), "a fresh conversation")
	crew := shellWord(f.s.Crew.Path)
	assert.Equal(t, []string{
		"[zmina] restarted fresh: scheduled run T-2 (fresh_each_run): context 80k over restart_done 60k. The conversation " +
			"before: zmina --crew " + crew + " down 'poller' --clear && zmina --crew " + crew + " up 'poller' --resume='sid-poller'",
		"[zmina T-2, scheduled] look at the queue",
	}, f.s.State.Role("poller").Inbox)
}

func TestFreshEachRunLeavesItBe(t *testing.T) {
	for name, c := range map[string]struct {
		keys    string
		context int
		change  func(f fix)
	}{
		"without the key":     {context: 80_000},
		"under restart_done":  {keys: "    fresh_each_run: true\n", context: 50_000},
		"busy with something": {keys: "    fresh_each_run: true\n", context: 80_000, change: func(f fix) { f.status("poller", "busy", f.now.Add(-time.Minute)) }},
		"background work": {keys: "    fresh_each_run: true\n", context: 80_000, change: func(f fix) {
			act := f.rg.activity["sid-poller"]
			act.Background = []string{"b1"}
			f.rg.activity["sid-poller"] = act
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f := polling(t, c.keys, c.context)
			if c.change != nil {
				c.change(f)
			}

			f.s.Tick()
			require.Len(t, f.tk.list, 2, "the run is recorded all the same")
			assert.Empty(t, f.s.Restarts)
			assert.NotContains(t, f.tm.typed["poller"], "/exit")
		})
	}
}

// With restart_done off, fresh_each_run starts every run fresh.
func TestFreshEachRunWithRestartDoneOff(t *testing.T) {
	f := polling(t, "    fresh_each_run: true\n    restart_done: \"off\"\n", 20_000)

	did := f.s.Tick()
	require.Len(t, f.s.Restarts, 1, "%v", did)
	assert.Contains(t, did, "poller: scheduled run T-2 (fresh_each_run, restart_done off): context 20k; restarting fresh")
}
