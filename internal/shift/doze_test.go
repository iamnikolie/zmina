package shift

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/task"
)

// dozing is a crew whose dispatcher sleeps after 30 min idle, up past its boot and idle for 31 min.
func dozing(t *testing.T) fix {
	t.Helper()

	f := fixtureWith(t, strings.Replace(crewYAML, "    boot: read d and boot\n", "    boot: read d and boot\n    sleep_idle_minutes: 30\n", 1))
	f.s.Tick() // the harvester starts; a sleeping dispatcher with nothing to do does not
	require.False(t, f.tm.Has("dispatcher"))
	require.NoError(t, f.s.Up("dispatcher"))
	*f.now = f.now.Add(5 * time.Minute)
	f.s.State.Signals, f.s.State.Notes = nil, nil
	f.s.State.Role("dispatcher").Inbox = nil
	f.status("dispatcher", "idle", f.now.Add(-31*time.Minute))

	return f
}

func TestAQuietDispatcherSleepsAndALineWakesIt(t *testing.T) {
	f := dozing(t)

	f.s.Tick()
	assert.False(t, f.tm.Has("dispatcher"), "asleep")
	assert.True(t, f.ev.has("dispatcher", "dispatcher-sleep"))
	assert.False(t, f.s.State.Role("dispatcher").Held, "not held: the ticker wakes it")
	require.NoError(t, f.s.FinishDown("dispatcher"))

	*f.now = f.now.Add(10 * time.Minute)
	f.s.Tick()
	assert.False(t, f.tm.Has("dispatcher"), "nothing waits: it sleeps on")

	f.s.State.Signals = append(f.s.State.Signals, "dev: T-1 result ready")
	*f.now = f.now.Add(time.Minute)
	f.s.Tick()
	assert.True(t, f.tm.Has("dispatcher"), "a line for it wakes it")
}

func TestADispatcherWithSomethingToDoStaysUp(t *testing.T) {
	t.Run("a line waits", func(t *testing.T) {
		f := dozing(t)
		f.s.State.Signals = []string{"dev: T-1 result ready"}
		assert.Empty(t, f.s.doze("dispatcher", f.s.Crew.Roles["dispatcher"], *f.now))
	})

	t.Run("it holds a task", func(t *testing.T) {
		f := dozing(t)
		f.tk.list = []task.Task{{ID: "T-1", Role: "dispatcher", State: task.Open}}
		f.s.Tick()
		assert.True(t, f.tm.Has("dispatcher"))
	})

	t.Run("not idle long enough", func(t *testing.T) {
		f := dozing(t)
		f.status("dispatcher", "idle", f.now.Add(-10*time.Minute))
		f.s.Tick()
		assert.True(t, f.tm.Has("dispatcher"))
	})

	t.Run("the owner types into it", func(t *testing.T) {
		f := dozing(t)
		f.tm.drafts["dispatcher"] = "one more thing"
		f.s.Tick()
		assert.True(t, f.tm.Has("dispatcher"))
	})
}

func TestADispatcherWithoutTheKeyNeverSleeps(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	f.s.Tick()
	*f.now = f.now.Add(5 * time.Minute)
	f.status("dispatcher", "idle", f.now.Add(-24*time.Hour))
	f.s.Tick()
	assert.True(t, f.tm.Has("dispatcher"))
	assert.False(t, f.ev.has("dispatcher", "dispatcher-sleep"))
}
