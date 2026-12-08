package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/handoff"
)

// scoutWatchYAML is a scout whose gate prints what gate.jsonl next to the crew file holds.
const scoutWatchYAML = `watch:
  errs:
    kind: exec
    every: 1h
    baseline: false
    run: "cat gate.jsonl"
    task:
      asked: look into the new errors in the dev logs
      kind: code
      criteria: [each new error is fixed or said to be someone else's]
`

func scoutCrew(t *testing.T) (file, gate string) {
	t.Helper()

	file = routeCrew(t, scoutWatchYAML)
	routeLimits(t, file, 41, 50)

	// The exec source runs in the crew's dir (dir: is the temp dir testCrew made).
	gate = filepath.Join(filepath.Dir(file), "gate.jsonl")

	return file, gate
}

func TestAWatchEventMakesARoutedTaskWithTheScoutsMemoryInItsPacket(t *testing.T) {
	file, gate := scoutCrew(t)
	dir := filepath.Dir(file)

	require.NoError(t, os.MkdirAll(filepath.Join(dir, "scouts"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scouts", "errs.md"), []byte("ruled out: the nightly timeout\n"), 0o600))
	require.NoError(t, os.WriteFile(gate, []byte(`{"key":"api","fingerprint":"3","text":"3 new errors in api","url":"https://logs.example.com/api"}`+"\n"), 0o600))

	out, _, err := zm(t, file, "watch", "run", "errs")
	require.NoError(t, err)
	assert.Contains(t, out, "errs: T-1 for api")

	rec := readTaskFile(t, file, "T-1")
	assert.Equal(t, "dev", rec["role"], "the routes picked the seat: rule 6, the pool")
	assert.Equal(t, "look into the new errors in the dev logs\n\nerrs: 3 new errors in api https://logs.example.com/api", rec["asked"])
	assert.Equal(t, "https://logs.example.com/api", rec["url"])
	assert.Equal(t, "errs: 3 new errors in api", rec["title"])
	assert.Equal(t, []any{"each new error is fixed or said to be someone else's"}, rec["criteria"])
	assert.Equal(t, map[string]any{"watch": "errs", "memory": filepath.Join(dir, "scouts", "errs.md"),
		"text": "ruled out: the nightly timeout\n"}, rec["scout"])

	route, ok := rec["route"].(map[string]any)
	require.True(t, ok, "the task keeps what the routes said")
	assert.InDelta(t, 6, route["rule"], 0)

	evs := routeEvents(t, file)
	require.Len(t, evs, 1)
	assert.Equal(t, "dev", evs[0].Picked)

	// No note for the dispatcher: the routes took it.
	raw, err := os.ReadFile(filepath.Join(dir, "state.json"))
	require.NoError(t, err)

	var st struct {
		Signals []string `json:"signals"`
	}
	require.NoError(t, json.Unmarshal(raw, &st))
	assert.Empty(t, st.Signals)

	// The packet carries the memory and says how to write it back.
	pj, _, err := zm(t, file, "task", "handoff", "T-1", "--json")
	require.NoError(t, err)

	var p handoff.Packet
	require.NoError(t, json.Unmarshal([]byte(pj), &p))
	require.NotNil(t, p.Task.Scout)
	assert.Equal(t, "ruled out: the nightly timeout\n", p.Task.Scout.Text)
	assert.Contains(t, p.Instructions, "This task was made by scout errs")
	assert.Contains(t, p.Instructions, "rewrite '"+filepath.Join(dir, "scouts", "errs.md")+"'")

	shown, _, err := zm(t, file, "task", "show", "T-1")
	require.NoError(t, err)
	assert.Contains(t, shown, "scout: errs · memory "+filepath.Join(dir, "scouts", "errs.md"))
	assert.Contains(t, shown, "\nclass: background (its default)\n", "a scout's work is background")
	assert.NotContains(t, rec, "class", "a default is not written")

	// New news while T-1 is open makes no second task.
	require.NoError(t, os.WriteFile(gate, []byte(`{"key":"api","fingerprint":"4","text":"4 new errors in api"}`+"\n"), 0o600))

	out, _, err = zm(t, file, "watch", "run", "errs")
	require.NoError(t, err)
	assert.Contains(t, out, "not queued, retried next run: api: the scout makes no task now: T-1 of this scout is still open")
	assert.NoFileExists(t, filepath.Join(dir, "tasks", "T-2.json"))

	ls, _, err := zm(t, file, "watch", "ls")
	require.NoError(t, err)
	assert.Contains(t, ls, "errs is a scout: the routes pick; memory "+filepath.Join(dir, "scouts", "errs.md")+"; T-1 open")
}

func TestAScoutPausesAfterThreeEmptyClosesAndResumes(t *testing.T) {
	file, gate := scoutCrew(t)
	dir := filepath.Dir(file)

	for i, fp := range []string{"1", "2", "3"} {
		require.NoError(t, os.WriteFile(gate, []byte(`{"key":"api","fingerprint":"`+fp+`","text":"new errors"}`+"\n"), 0o600))

		out, _, err := zm(t, file, "watch", "run", "errs")
		require.NoError(t, err)

		id := "T-" + fp
		assert.Contains(t, out, "errs: "+id+" for api", "run %d", i+1)

		_, _, err = zm(t, file, "task", "drop", id, "--note", "noise")
		require.NoError(t, err)
	}

	require.NoError(t, os.WriteFile(gate, []byte(`{"key":"api","fingerprint":"4","text":"new errors"}`+"\n"), 0o600))

	out, _, err := zm(t, file, "watch", "run", "errs")
	require.NoError(t, err)
	assert.Contains(t, out, "the scout makes no task now: paused")
	assert.NoFileExists(t, filepath.Join(dir, "tasks", "T-4.json"))

	ls, _, err := zm(t, file, "watch", "ls")
	require.NoError(t, err)
	assert.Contains(t, ls, "paused: its last 3 tasks were closed with nothing (T-3, T-2, T-1); zmina watch resume errs")

	sig, _, err := zm(t, file, "watch", "ls", "--json")
	require.NoError(t, err)
	assert.Contains(t, sig, `"paused": true`)

	raw, err := os.ReadFile(filepath.Join(dir, "state.json"))
	require.NoError(t, err)
	assert.Contains(t, string(raw), "errs: paused: its last 3 tasks were closed with nothing (T-3, T-2, T-1)",
		"the dispatcher is told")

	out, _, err = zm(t, file, "watch", "resume", "errs")
	require.NoError(t, err)
	assert.Equal(t, "errs: resumed; its next run may make a task\n", out)

	out, _, err = zm(t, file, "watch", "run", "errs")
	require.NoError(t, err)
	assert.Contains(t, out, "errs: T-4 for api")

	_, _, err = zm(t, file, "watch", "resume", "ci")
	require.Error(t, err)
}

// A scout's class: in its task: block is its tasks' class.
func TestAScoutsClassIsItsTasks(t *testing.T) {
	file := routeCrew(t, strings.Replace(scoutWatchYAML, "      kind: code\n", "      kind: code\n      class: urgent\n", 1))
	routeLimits(t, file, 41, 50)

	gate := filepath.Join(filepath.Dir(file), "gate.jsonl")
	require.NoError(t, os.WriteFile(gate, []byte(`{"key":"api","fingerprint":"1","text":"2 errors in api"}`+"\n"), 0o600))

	_, _, err := zm(t, file, "watch", "run", "errs")
	require.NoError(t, err)

	rec := readTaskFile(t, file, "T-1")
	assert.Equal(t, "urgent", rec["class"])
}

// A scout's task is background work: while its plan is spent ahead of pace it is made waiting on the pace, not handed; a scout whose
// task: block says urgent goes all the same.
func TestAScoutsTaskWaitsForThePace(t *testing.T) {
	file := routeCrew(t, scoutWatchYAML)
	routeLimits(t, file, 70, 75) // both plans a little ahead of their line, under pinned

	gate := filepath.Join(filepath.Dir(file), "gate.jsonl")
	require.NoError(t, os.WriteFile(gate, []byte(`{"key":"api","fingerprint":"1","text":"2 errors in api"}`+"\n"), 0o600))

	_, _, err := zm(t, file, "watch", "run", "errs")
	require.NoError(t, err)

	rec := readTaskFile(t, file, "T-1")
	assert.Equal(t, "waiting", rec["state"])
	assert.Equal(t, "pace", rec["on"])
	assert.NotContains(t, rec, "delivery")
	assert.Contains(t, rec["paced"].(map[string]any)["why"], "background work waits while ")

	file = routeCrew(t, strings.Replace(scoutWatchYAML, "      kind: code\n", "      kind: code\n      class: urgent\n", 1))
	routeLimits(t, file, 70, 75)

	gate = filepath.Join(filepath.Dir(file), "gate.jsonl")
	require.NoError(t, os.WriteFile(gate, []byte(`{"key":"api","fingerprint":"1","text":"2 errors in api"}`+"\n"), 0o600))

	_, _, err = zm(t, file, "watch", "run", "errs")
	require.NoError(t, err)

	rec = readTaskFile(t, file, "T-1")
	assert.Equal(t, "open", rec["state"])
	assert.NotContains(t, rec, "paced")
}

func TestAScoutRunWithSeveralEventsIsOneTaskSaidOnce(t *testing.T) {
	file, gate := scoutCrew(t)

	require.NoError(t, os.WriteFile(gate, []byte(`{"key":"api","fingerprint":"1","text":"2 errors in api"}`+"\n"+
		`{"key":"web","fingerprint":"1","text":"1 error in web"}`+"\n"), 0o600))

	_, _, err := zm(t, file, "watch", "run", "errs")
	require.NoError(t, err)

	rec := readTaskFile(t, file, "T-1")
	assert.Equal(t, "look into the new errors in the dev logs\n\nerrs: 2 errors in api, 1 error in web", rec["asked"])
	assert.Equal(t, "errs: 2 errors in api, 1 error in web", rec["title"])
	assert.NoFileExists(t, filepath.Join(filepath.Dir(file), "tasks", "T-2.json"))
}

func TestAScoutTaskKeepsEveryEventsURL(t *testing.T) {
	file, gate := scoutCrew(t)

	require.NoError(t, os.WriteFile(gate, []byte(`{"key":"a","fingerprint":"1","text":"failure A","url":"https://example.com/a"}`+"\n"+
		`{"key":"b","fingerprint":"1","text":"failure B","url":"https://example.com/b"}`+"\n"), 0o600))

	out, _, err := zm(t, file, "watch", "run", "errs")
	require.NoError(t, err)
	assert.Contains(t, out, "errs: T-1 for a")
	assert.Contains(t, out, "errs: T-1 for b")
	assert.NoFileExists(t, filepath.Join(filepath.Dir(file), "tasks", "T-2.json"), "one task")

	rec := readTaskFile(t, file, "T-1")
	assert.Equal(t, "look into the new errors in the dev logs\n\nerrs: failure A https://example.com/a, failure B https://example.com/b",
		rec["asked"])
	assert.Equal(t, "https://example.com/a", rec["url"])
	assert.Equal(t, "errs: failure A, failure B", rec["title"])

	pj, _, err := zm(t, file, "task", "handoff", "T-1", "--json")
	require.NoError(t, err)

	var p handoff.Packet
	require.NoError(t, json.Unmarshal([]byte(pj), &p))
	assert.Contains(t, p.Task.Asked, "https://example.com/a")
	assert.Contains(t, p.Task.Asked, "https://example.com/b")
}
