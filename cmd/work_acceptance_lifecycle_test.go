package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/acceptance"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/worklist"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/iamnikolie/zmina/internal/workops"
	"github.com/stretchr/testify/require"
)

// Prepare a real handoff and a successful, unreviewed acceptance run.
func trialWork(t *testing.T, reviewer, assignee, writer string) (file, review, stage string) {
	t.Helper()
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("ZMINA_ROLE", "")
	file = testCrew(t, "  dev: {}\n  auditor: {}\n")
	c := mustCrew(t, file)
	newWork(t, file)
	stage = filepath.Join(c.Dir, "release")
	require.NoError(t, os.Mkdir(stage, 0o700))
	write := func(name, value string) string {
		path := filepath.Join(c.Dir, name)
		require.NoError(t, os.WriteFile(path, []byte(value), 0o600))
		return path
	}
	write("release/index", "old")
	write("release/latency", `{"ms":40}`)
	plan := write("plan.json", fmt.Sprintf(`{"root":"release","artifact":"index","reviewer":%q,"areas":["index","latency"],
 "criteria":[{"id":"ready","requirement":"It is ready","file":"index","contains":"ready"}],
 "guardrails":[{"id":"latency","file":"latency","field":"ms","better":"lower","max_worse":1}]}`, reviewer))
	deliveryRun(t, file, "acceptance", "plan", "W-1", "--file", plan)
	deliveryRun(t, file, "task", "new", assignee, "--work", "W-1", "Publish release")
	write("release/index", "ready")
	result := write("result.json", `{"summary":"release","done":"published","remaining":"none","open_questions":"none","artifacts":"release/index","next_step":"none"}`)
	t.Setenv("ZMINA_ROLE", writer)
	deliveryRun(t, file, "task", "done", "T-1", "--result", result)
	t.Setenv("ZMINA_ROLE", "")
	if assignee != "dev" {
		deliveryRun(t, file, "task", "set", "T-1", "--role", "dev")
	}
	var trial acceptance.Run
	out := deliveryRun(t, file, "acceptance", "run", "W-1")
	require.NoError(t, json.Unmarshal([]byte(out), &trial))
	require.Empty(t, trial.Failures)
	review = write("review.json", fmt.Sprintf(`{"run":%q,"criteria":{"ready":{"pass":true,"observation":"visible"}}}`, trial.ID))
	return file, review, stage
}

func TestAcceptanceOriginalAuthorCannotJudgeAfterReassignment(t *testing.T) {
	for _, test := range []struct{ reviewer, assignee, writer, actor string }{
		{"auditor", "auditor", "auditor", "auditor"},
		{"hand", "dev", "", ""},
	} {
		t.Run(test.reviewer, func(t *testing.T) {
			file, review, _ := trialWork(t, test.reviewer, test.assignee, test.writer)
			t.Setenv("ZMINA_ROLE", test.actor)
			_, _, err := zm(t, file, "acceptance", "review", "W-1", "--file", review)
			require.ErrorContains(t, err, "their own work")
			t.Setenv("ZMINA_ROLE", "")
			// Simulate an approval persisted by a build without this check.
			a := &app{App: &cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard}}
			require.NoError(t, a.WithState(func(s *shift.Shift) error {
				store := worklist.WorkStore(s.Crew)
				w, err := store.Get("W-1")
				if err != nil {
					return err
				}
				r, err := acceptance.Load(s.Crew.StateDir(), w.ID, w.Acceptance)
				if err != nil {
					return err
				}
				if r.Run == nil || r.Review != nil {
					return fmt.Errorf("expected an unreviewed acceptance run for %s", w.ID)
				}
				r.Review = &acceptance.Review{Judgment: acceptance.Judgment{Run: r.Run.ID}, By: test.reviewer, Accepted: true}
				if err := acceptance.Save(s.Crew.StateDir(), &w, r); err != nil {
					return err
				}
				return store.Put(w)
			}))
			workBeatRun(t, file, time.Now())
			require.True(t, getWork(t, file, "W-1").State.Open(), "a previous self-review cannot close a work")
		})
	}
}

func TestAcceptanceFinalStageAndInterruptedRerun(t *testing.T) {
	file, review, stage := trialWork(t, "auditor", "dev", "dev")
	t.Setenv("ZMINA_ROLE", "auditor")
	deliveryRun(t, file, "acceptance", "review", "W-1", "--file", review)
	t.Setenv("ZMINA_ROLE", "")
	c := mustCrew(t, file)
	a := &app{App: &cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard}}
	now := time.Now()
	tasks, err := cli.TaskStore(c).All()
	require.NoError(t, err)
	w := getWork(t, file, "W-1")
	w.Parents = []string{"W-2"}
	b := workops.Book(c, localnode.NodeHere(), a.CrewKey(), []work.Work{{ID: "W-2", State: work.Going}, w}, tasks)
	checks := workops.CheckLandings(c, &work.Book{Node: b.Node, Crew: b.Crew, Works: b.Works, Tasks: b.Tasks}, now)
	// Change the staged bytes between the beat's outside probes and its commit.
	index := filepath.Join(stage, "index")
	require.NoError(t, os.WriteFile(index, []byte("replaced"), 0o600))
	require.NoError(t, a.WithState(func(s *shift.Shift) error {
		workops.ApplyLandings(s, b, checks)
		require.True(t, b.Status(w.ID, now).Ready)
		require.False(t, b.Status("W-2", now).Ready, "a parent must wait for the child commit")
		require.ErrorContains(t, workops.Complete(s, b, w, now), "staged files changed")
		return nil
	}))
	require.True(t, getWork(t, file, "W-1").State.Open())
	require.NoError(t, os.WriteFile(index, []byte("ready"), 0o600))
	latency := filepath.Join(stage, "latency")
	require.NoError(t, os.WriteFile(latency, []byte("{}"), 0o600))
	_, _, err = zm(t, file, "acceptance", "run", "W-1")
	require.ErrorContains(t, err, "numeric field")
	require.NoError(t, os.WriteFile(latency, []byte(`{"ms":40}`), 0o600))
	workBeatRun(t, file, now)
	w = getWork(t, file, "W-1")
	require.True(t, w.State.Open())
	r, err := acceptance.Load(c.StateDir(), w.ID, w.Acceptance)
	require.NoError(t, err)
	require.NotEmpty(t, r.Attempt)
	require.Nil(t, r.Review)
	require.Nil(t, r.Run)
	// A retry can recover, but the prior verdict does not attach to its run.
	deliveryRun(t, file, "acceptance", "run", "W-1")
	t.Setenv("ZMINA_ROLE", "auditor")
	_, _, err = zm(t, file, "acceptance", "review", "W-1", "--file", review)
	require.ErrorContains(t, err, "stale run")
}
