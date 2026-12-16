package learning_test

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/learn"
	"github.com/iamnikolie/zmina/internal/retro"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func retroFixture(t *testing.T, path string) {
	t.Helper()
	c := mustCrew(t, path)
	l, err := shift.Lock(c.StateDir())
	require.NoError(t, err)
	defer l.Release()
	at := func(d int) time.Time { return time.Date(2026, 1, d, 12, 0, 0, 0, time.UTC) }
	for i := range 5 {
		item := task.Task{Role: "dispatcher", Asked: "TODO"}
		if i > 1 {
			item.Asked = "private request"
			item.State = task.Done
			item.Closed = &task.Closure{At: at(i + 6), Check: &donecheck.Result{Run: "private check"}}
		}
		_, err := cli.TaskStore(c).Add(item, at(i+5))
		require.NoError(t, err)
	}
	for _, e := range []events.Event{
		{TS: at(4), Event: "up"},
		{TS: at(6), Event: "task-reopened", Task: "T-1", Detail: "done -> active"},
		{TS: at(6), Event: "ask-over-budget", Task: "T-1", Role: "dispatcher", Detail: "private question"},
		{TS: at(7), Event: "ask-over-budget", Task: "T-2", Role: "dispatcher", Detail: "private question"},
	} {
		require.NoError(t, cli.EventLog(c).Add(e))
	}
}

func TestLearnRetroCLILedgersAndUncertainty(t *testing.T) {
	path := learnHome(t, "", nil)
	t.Setenv("CODEX_THREAD_ID", "")
	retroFixture(t, path)
	args := []string{"learn", "retro", "--week", "2026-01-05", "--weeks", "1"}
	out := coordRun(t, path, args...)
	t.Log(out)
	for _, line := range []string{"3 tasks done", "rework 1/2 vs 0/3", "policy · ask-over-budget", "automation candidate", "7/7 event days"} {
		require.Contains(t, out, line)
	}
	require.NotContains(t, out, "private")
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(path), "events.jsonl.1"), []byte("{"), 0o600))
	require.Contains(t, coordRun(t, path, args...), "1 unreadable event lines")
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(path), "tasks", "T-9.json"), []byte("{"), 0o600))
	out = coordRun(t, path, append(args, "--json")...)
	var report retro.Report
	require.NoError(t, json.Unmarshal([]byte(out), &report))
	require.Contains(t, out, "1 unreadable ledger records")
	require.NotContains(t, out, "private")
	require.Empty(t, report.Crews[0].Procedures)
	require.Len(t, report.Crews[0].Briefs, 2)
	_, _, err := zm(t, path, "learn", "retro", "--org", "acme", "--probe", "abc")
	require.Error(t, err)
	t.Setenv("ZMINA_ROLE", "dispatcher")
	for _, words := range [][]string{args, {"learn", "share", "acme", "LS-1", "--as", "dispatcher"}, {"learn", "export-lesson", "LS-1", "--probe", "abc"}} {
		_, _, err := zm(t, path, words...)
		require.ErrorContains(t, err, "owner")
	}
}

func TestLearnRetroWeeklyCarrierAndUnknownMembers(t *testing.T) {
	path := learnHome(t, "learn:\n  retro: acme\n", nil)
	t.Setenv("CODEX_THREAD_ID", "")
	other := filepath.Join(filepath.Dir(path), "acme", "crew.yaml")
	retroFixture(t, other)
	c := mustCrew(t, path)
	a := over(&cli.App{Out: io.Discard, Err: io.Discard, CrewFile: path})
	now := time.Date(2026, 1, 12, 1, 0, 0, 0, time.UTC)
	archive := filepath.Join(learn.Dir(c), "retro", "acme", "2026-01-05.json")
	l, err := shift.Lock(mustCrew(t, other).StateDir())
	require.NoError(t, err)
	a.LearnBeat(now)
	l.Release()
	require.NoFileExists(t, archive, "retry a busy local crew on the next daily count")
	a.LearnBeat(now.AddDate(0, 0, 1))
	data, err := os.ReadFile(archive)
	require.NoError(t, err)
	var report retro.Report
	require.NoError(t, json.Unmarshal(data, &report))
	require.Equal(t, "acme", report.Org)
	require.Len(t, report.Crews, 1)
	require.Equal(t, "here/acme", report.Crews[0].Place)
	require.Equal(t, 3, report.Totals[3].Done)
	require.NotContains(t, string(data), "private")
	a.LearnBeat(now.AddDate(0, 0, 2))
	again, err := os.ReadFile(archive)
	require.NoError(t, err)
	require.Equal(t, data, again)
	a.LearnBeat(now.AddDate(0, 0, 7))
	require.FileExists(t, filepath.Join(filepath.Dir(archive), "2026-01-12.json"))
	out := coordRun(t, path, "learn", "retro", "--org", "acme", "--week", "2026-01-05")
	require.Contains(t, out, "here/acme")
	require.NotContains(t, out, "here/default")
	raw, err := yaml.Marshal(c.Learn)
	require.NoError(t, err)
	var cfg crew.Learn
	require.NoError(t, yaml.Unmarshal(raw, &cfg))
	require.Equal(t, c.Learn, cfg)
	require.NoError(t, os.WriteFile(path, []byte("learn:\n  retro: ../outside\nroles:\n  dispatcher:\n"), 0o600))
	_, err = crew.Load(path)
	require.ErrorContains(t, err, "learn.retro")
}

func TestLearnRetroCountsOwnerDecisionsWithoutARecommendation(t *testing.T) {
	path := learnHome(t, "", nil)
	t.Setenv("CODEX_THREAD_ID", "")
	coordRun(t, path, "todo", "add", "Which date should we use?", "--decide")
	coordRun(t, path, "todo", "add", "Approve this access request?", "--security")
	coordRun(t, path, "todo", "add", "A routine check")
	out := coordRun(t, path, "learn", "retro", "--json")
	var report retro.Report
	require.NoError(t, json.Unmarshal([]byte(out), &report))
	require.Equal(t, []string{"A-1", "A-2"}, report.Crews[0].OpenDecisions)
	require.NotContains(t, out, "Which date")
}
