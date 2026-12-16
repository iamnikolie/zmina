package cmd

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli/shifting"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

// priorityWorld is this machine's crews under a temporary home, each as top writes its file; it returns their paths by name.
func priorityWorld(t *testing.T, crews map[string]string) (home string, paths map[string]string) {
	t.Helper()

	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ZMINA_ROLE", "")
	t.Setenv("ZMINA_CREW", "")

	paths = map[string]string{}

	for name, top := range crews {
		path := filepath.Join(home, ".zmina", name, "crew.yaml")
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte(top+"name: "+name+"\nnamespace: "+filepath.Join(home, "ns")+"\ndir: "+home+
			"\nclaude: /usr/bin/true\nremote_control: false\nroles:\n  dispatcher:\n    boot: hello\n  alex: {}\n"), 0o600))
		paths[name] = path
	}

	return home, paths
}

// holdStart writes a crew's state as its ticker would while it holds a start for memory, its last beat at tick.
func holdStart(t *testing.T, path string, tick time.Time, keys ...string) {
	t.Helper()

	c, err := crew.Load(path)
	require.NoError(t, err)

	l, err := shift.Lock(c.StateDir())
	require.NoError(t, err)

	l.LastTick = tick
	for _, k := range keys {
		if l.RecordNotified == nil {
			l.RecordNotified = map[string]bool{}
		}

		l.RecordNotified[k] = true
	}

	require.NoError(t, l.Save())
}

// The crews the priority rule ranks this one against: every other crew of this machine whose ticker beat lately and holds a start
// (for memory, or waiting by the rule), with its rank and oldest waiting task; a crew whose state does not read is named.
func TestPriorityOthersReadsTheCrewsOfThisMachine(t *testing.T) {
	_, paths := priorityWorld(t, map[string]string{
		"acme-office": "rank: 2\nrules: {priority: shadow}\n",
		"acme":        "rank: 1\n",
		"acme-lab":    "",
		"stale":       "rank: 1\n",
		"idle":        "rank: 1\n",
		"broken":      "",
	})

	now := time.Now()

	holdStart(t, paths["acme"], now.Add(-time.Minute), "memory-low")
	holdStart(t, paths["acme-lab"], now.Add(-30*time.Second), "priority-wait/1780000000")
	holdStart(t, paths["stale"], now.Add(-time.Hour), "memory-low")
	holdStart(t, paths["idle"], now.Add(-time.Minute))

	acme, err := crew.Load(paths["acme"])
	require.NoError(t, err)

	created := now.Add(-20 * time.Minute).Truncate(time.Second)
	_, err = cli.TaskStore(acme).Add(task.Task{Role: "alex", Asked: "x"}, created)
	require.NoError(t, err)

	broken, err := crew.Load(paths["broken"])
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(broken.StateDir(), 0o700))
	require.NoError(t, os.WriteFile(broken.Layout().State(), []byte("{"), 0o600))

	held, unread := shifting.PriorityOthers(paths["acme-office"], now)

	require.Len(t, held, 2, "%+v", held)

	byName := map[string]rule.PriorityCrew{}
	for _, c := range held {
		byName[c.Crew] = c
	}

	got := byName["acme"]
	assert.Equal(t, 1, got.Rank)
	assert.Equal(t, "T-1", got.Task)
	assert.True(t, created.Equal(got.Since), "%s", got.Since)
	assert.Equal(t, rule.PriorityCrew{Crew: "acme-lab"}, byName["acme-lab"])

	require.Len(t, unread, 1)
	assert.Contains(t, unread[0], "broken: ")

	self, err := crew.Load(paths["acme-office"])
	require.NoError(t, err)

	p := shifting.PriorityFor(self)
	require.NotNil(t, p)
	assert.Equal(t, crew.RuleShadow, p.Mode)
	assert.Equal(t, "acme-office", p.Crew)

	acmeCrew, err := crew.Load(paths["acme"])
	require.NoError(t, err)
	assert.Nil(t, shifting.PriorityFor(acmeCrew), "the kind off: nothing runs")
}

// On in the file reads as shadow in this build: the rule holds no start back until the owner's hand on it is checked.
func TestPriorityOnReadsAsShadow(t *testing.T) {
	_, paths := priorityWorld(t, map[string]string{"acme": "rank: 1\nrules: {priority: on}\n"})

	c, err := crew.Load(paths["acme"])
	require.NoError(t, err)
	assert.Equal(t, crew.RuleShadow, shifting.PriorityFor(c).Mode)
}
