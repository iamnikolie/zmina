//go:build slow

package cmd

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/task"
)

// Two crews take work from one folder through the example source: no item is taken by both, whichever pulls when, and what became
// of each is written in the folder.
func TestSourceDirSharedByTwoCrews(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("no python3")
	}

	prog, err := os.ReadFile("../examples/plugins/zmina-plugin-dir")
	require.NoError(t, err)

	dir := t.TempDir()
	t.Setenv("ZMINA_SOURCE_DIR", dir)

	put := func(id, body string) {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "items"), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "items", id+".json"), []byte(body), 0o600))
	}

	state := func(id string) map[string]any {
		raw, err := os.ReadFile(filepath.Join(dir, "state", id+".json"))
		require.NoError(t, err)

		var st map[string]any
		require.NoError(t, json.Unmarshal(raw, &st))

		return st
	}

	crewWith := func() string {
		file := pluginCrew(t, "  dev: {}\n", "  - {name: dir, on: [], source: {max_open: 2, on: [ask, answered], accept: [{kind: code, role: dev, asked: Do it.}]}}\n")
		plugins := filepath.Join(filepath.Dir(file), "plugins")
		require.NoError(t, os.MkdirAll(plugins, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(plugins, "dir"), prog, 0o700))

		return file
	}

	one, two := crewWith(), crewWith()

	for _, id := range []string{"A", "B", "C", "D", "E"} {
		put(id, `{"kind":"code","title":"`+id+`"}`)
	}

	put("X", `{"kind":"call","title":"not taken by anyone"}`)

	out, _, err := zm(t, one, "plugin", "test", "dir", "--event", "pull")
	require.NoError(t, err)
	assert.Contains(t, out, "A")
	assert.NoFileExists(t, filepath.Join(dir, "state", "A.json"), "a test claims nothing")

	now := time.Now()
	beat := func() {
		now = now.Add(time.Minute)
		deliver(t, one, now)
		deliver(t, two, now)
	}

	beat()

	owner := map[string]string{}

	for _, file := range []string{one, two} {
		tasks := sourceTasks(t, file)
		require.Len(t, tasks, 2)

		for _, tk := range tasks {
			assert.Empty(t, owner[tk.Source.ID], "taken once")
			owner[tk.Source.ID] = file
		}
	}

	require.Equal(t, one, owner["A"])
	require.Equal(t, two, owner["C"])

	// One closes A and has room for E; an edit, a message and a cancel reach whoever has the item.
	_, _, err = zm(t, one, "task", "done", "T-1", "--note", "done well")
	require.NoError(t, err)
	_, _, err = zm(t, one, "todo", "add", "Which colour?", "--from", "dev", "--task", "T-2")
	require.NoError(t, err)
	put("C", `{"kind":"code","title":"C2","rev":2,"text":"more","messages":[{"message_id":"m1","by":"alex","text":"hello"}]}`)
	put("D", `{"kind":"code","title":"D","cancelled":true}`)

	for range 3 {
		beat()
	}

	assert.Equal(t, "done", state("A")["state"])
	assert.Equal(t, "done well", state("A")["result"].(map[string]any)["note"])
	assert.Equal(t, map[string]any{"A-1": "Which colour?"}, state("B")["questions"])
	assert.Equal(t, "dropped", state("D")["state"])

	first, second := sourceTasks(t, one), sourceTasks(t, two)
	require.Len(t, first, 3)
	require.Len(t, second, 2)
	assert.Equal(t, "E", first[2].Source.ID)
	assert.Equal(t, "C2", second[0].Title)
	assert.Equal(t, "2", second[0].Source.Rev)
	assert.Equal(t, []string{"m1"}, second[0].Source.Messages)
	assert.Equal(t, task.Dropped, second[1].State)

	// The first crew sleeps past its lease and the second takes B: awake again, the first is told and lets go.
	raw, err := json.Marshal(map[string]any{"crew": "asleep", "until": 0, "seq": map[string]any{}, "state": "started"})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "state", "B.json"), raw, 0o600))

	now = now.Add(time.Minute)
	deliver(t, two, now)
	require.Len(t, sourceTasks(t, two), 3)
	deliver(t, one, now)
	assert.Equal(t, task.Dropped, sourceTasks(t, one)[1].State)

	beat()
	assert.Equal(t, "taken", state("B")["state"], "the first crew's drop is not told over the second's work")
}
