package cmd

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/worklist"
	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/iamnikolie/zmina/internal/workops"
	"github.com/stretchr/testify/require"
)

func deliveryRun(t *testing.T, file string, args ...string) string {
	t.Helper()
	out, _, err := zm(t, file, args...)
	require.NoError(t, err)
	return out
}

func TestWorkDeliveryWaitsForCurrentBranch(t *testing.T) {
	file, git := afterMergeCrew(t)
	tk := afterMergeTask(t, file, "T-1")
	first := reachedRev(t, tk.Worktree, "HEAD")
	deliveryRun(t, file, "work", "set", "W-1", "--delivery", "merge")
	reachedDone(t, file, "T-1")
	workBeatRun(t, file, time.Now())
	require.Equal(t, work.Waiting, getWork(t, file, "W-1").State)
	git(tk.Repo, "merge", "-q", "--ff-only", tk.Branch)
	deliveryRun(t, file, "task", "reached", "T-1", first)
	reachedCommit(t, git, tk.Worktree, "followup")
	workBeatRun(t, file, time.Now())
	require.Equal(t, work.Waiting, getWork(t, file, "W-1").State, "the recorded head no longer covers the branch")
	require.Contains(t, deliveryRun(t, file, "work", "show", "W-1"), "confirmation of T-1 on main")
	git(tk.Repo, "merge", "-q", "--ff-only", tk.Branch)
	second := reachedRev(t, tk.Repo, "main")
	workBeatRun(t, file, time.Now())
	w := getWork(t, file, "W-1")
	require.Equal(t, work.Done, w.State)
	require.Equal(t, second, w.Closed.Proof[0].Commit)
	require.Equal(t, second, afterMergeTask(t, file, "T-1").Reached.Head)
}

func TestWorkDeliveryAuthorAndReview(t *testing.T) {
	for _, reviewLast := range []bool{false, true} {
		file := testCrew(t, "  dev: {}\n  reviewer:\n    handoff:\n      sections:\n        - name: verdict\n          guidance: Record the verdict\n")
		newWork(t, file)
		for _, role := range []string{"dev", "reviewer", "dev"} {
			deliveryRun(t, file, "task", "new", role, "--work", "W-1", "release")
		}
		path := filepath.Join(t.TempDir(), "handoff.json")
		order := []string{"T-1", "T-2", "T-3"}
		if reviewLast {
			order[1], order[2] = order[2], order[1]
		}
		for _, id := range order {
			data := `{"summary":"built","done":"ready","remaining":"none","open_questions":"none","artifacts":"dist/` + id + `","next_step":"publish"}`
			if id == "T-2" {
				data = `{"verdict":"accept"}`
			}
			require.NoError(t, os.WriteFile(path, []byte(data), 0600))
			deliveryRun(t, file, "task", "done", id, "--result", path)
		}
		c := mustCrew(t, file)
		ts := cli.TaskStore(c)
		review, err := ts.Get("T-2")
		require.NoError(t, err)
		review.Review = &task.Review{Of: "T-1", Round: 1, Verdict: "accept"}
		require.NoError(t, ts.Put(review))
		deliveryRun(t, file, "work", "set", "W-1", "--delivery", "artifact")
		workBeatRun(t, file, time.Now())
		w := getWork(t, file, "W-1")
		require.Equal(t, work.Done, w.State)
		require.Len(t, w.Closed.Proof, 3)
		require.NotEmpty(t, w.Closed.Receipt)
		require.Empty(t, w.Closed.Proof[1].Revision)
		for _, i := range []int{0, 2} {
			step, err := ts.Get(w.Closed.Proof[i].Task)
			require.NoError(t, err)
			require.Equal(t, step.Result.Revision, w.Closed.Proof[i].Revision)
		}
		all, _, err := cli.AskStore(c).Scan()
		require.NoError(t, err)
		require.Len(t, all, 1)
		require.Contains(t, all[0].Text, "artifacts: dist/T-1")
		require.Contains(t, all[0].Text, "artifacts: dist/T-3")
		require.Contains(t, all[0].Text, "review T-2 of T-1: accept")
		// The owner answered after Add but the beat died before it saved Notice.
		_, err = cli.AskStore(c).CloseBy(all[0].ID, asks.Done, "", "owner", time.Now())
		require.NoError(t, err)
		w.Closed.Notice = ""
		require.NoError(t, worklist.WorkStore(c).Put(w))
		workBeatRun(t, file, time.Now())
		require.Equal(t, all[0].ID, getWork(t, file, "W-1").Closed.Notice)
		all, _, err = cli.AskStore(c).Scan()
		require.NoError(t, err)
		require.Len(t, all, 1)
		require.Equal(t, asks.Done, all[0].State)
	}
}

func TestWorkDeliveryWaitsForProof(t *testing.T) {
	file := testCrew(t, workCrewRoles)
	_, _, err := zm(t, file, "work", "new", "--title", "A release is out", "--why", "requested", "--done-when", "published", "--delivery", "unknown")
	require.ErrorContains(t, err, "--delivery")
	deliveryRun(t, file, "work", "new", "--title", "A release is out", "--why", "requested", "--done-when", "published", "--delivery", "artifact")
	deliveryRun(t, file, "task", "new", "dev", "--work", "W-1", "publish")
	deliveryRun(t, file, "task", "done", "T-1")
	workBeatRun(t, file, time.Now())
	require.Equal(t, work.Waiting, getWork(t, file, "W-1").State)
	require.Contains(t, deliveryRun(t, file, "work", "show", "W-1"), "saved author result")
	deliveryRun(t, file, "work", "set", "W-1", "--delivery", "merge")
	workBeatRun(t, file, time.Now())
	require.Equal(t, work.Waiting, getWork(t, file, "W-1").State)
	deliveryRun(t, file, "work", "set", "W-1", "--delivery", "out")
	deliveryRun(t, file, "todo", "add", "--work", "W-1", "--decide", "--rec", "send", "Send it?")
	deliveryRun(t, file, "todo", "yes", "A-1")
	workBeatRun(t, file, time.Now())
	require.Equal(t, work.Waiting, getWork(t, file, "W-1").State, "approval alone is not delivery")
	deliveryRun(t, file, "work", "out", "W-1", "--what", "release", "--to", "website", "--yes", "A-1")
	workBeatRun(t, file, time.Now())
	w := getWork(t, file, "W-1")
	require.Equal(t, work.Done, w.State)
	require.Equal(t, "A-1", w.Closed.OutYes)
	deliveryRun(t, file, "work", "reopen", "W-1")
	workBeatRun(t, file, time.Now())
	require.Equal(t, work.Waiting, getWork(t, file, "W-1").State)
	it, err := cli.AskStore(mustCrew(t, file)).Get(w.Closed.Notice)
	require.NoError(t, err)
	require.Equal(t, asks.Ignored, it.State)
}

func TestWorkDeliveryLoopRequiresIntegration(t *testing.T) {
	file, _ := loopCrewFile(t, "")
	a, _, _ := testLoop(t, file)
	workBeatRun(t, file, time.Now())
	require.Equal(t, work.Waiting, getWork(t, file, "W-1").State)
	require.Contains(t, deliveryRun(t, file, "work", "show", "W-1"), "reach main")
	require.Empty(t, cli.AskStore(mustCrew(t, file)).Pending())
	loopPass(t, a)
	workBeatRun(t, file, time.Now())
	w := getWork(t, file, "W-1")
	require.Equal(t, work.Done, w.State)
	require.NotEmpty(t, w.Closed.Proof[0].Commit)
	require.Equal(t, afterMergeTask(t, file, "T-1").Loop.Merge, w.Closed.Proof[0].Commit)
}

// The work and its parent closed on a previous version before the merge gate.
// A manual closure for another work on that same task stands.
func TestWorkDeliveryGateCorrectsOnlyAutomaticClosures(t *testing.T) {
	file, _ := loopCrewFile(t, "")
	a, env, _ := testLoop(t, file)
	c := mustCrew(t, file)
	newWork(t, file)
	newWork(t, file)
	deliveryRun(t, file, "work", "part", "W-1", "W-2")
	deliveryRun(t, file, "work", "add", "W-3", "T-1")
	deliveryRun(t, file, "work", "done", "W-3", "--note", "the owner accepted the draft")
	for _, id := range []string{"W-1", "W-2"} {
		_, err := worklist.WorkStore(c).Close(id, work.Done, "zmina", "every step and part is done", time.Now())
		require.NoError(t, err)
	}
	it, err := cli.AskStore(c).Add(asks.Ask{Kind: asks.Check, Class: asks.Look, Role: "zmina", By: "zmina work", Work: "W-2", Quiet: true}, time.Now())
	require.NoError(t, err)
	env.verify = &loop.Failed{Err: errors.New("exit 2"), Lines: "verification failed"}
	loopPass(t, a)
	require.Equal(t, task.Open, afterMergeTask(t, file, "T-1").State)
	for _, id := range []string{"W-1", "W-2"} {
		w := getWork(t, file, id)
		require.Equal(t, work.Going, w.State)
		require.Nil(t, w.Closed)
	}
	require.Equal(t, work.Done, getWork(t, file, "W-3").State)
	removed, err := cli.AskStore(c).Get(it.ID)
	require.NoError(t, err)
	require.Equal(t, asks.Ignored, removed.State)
	require.Contains(t, removed.Answer, "did not merge")
}

func TestWorkDeliveryIncompleteLedgerCannotClose(t *testing.T) {
	for _, name := range []string{"tasks/T-2.json", "asks/A-1.json", "works/W-2.json"} {
		t.Run(name, func(t *testing.T) {
			file := testCrew(t, workCrewRoles)
			newWork(t, file)
			deliveryRun(t, file, "task", "new", "dev", "--work", "W-1", "release")
			deliveryRun(t, file, "task", "done", "T-1")
			c := mustCrew(t, file)
			p := filepath.Join(c.StateDir(), name)
			require.NoError(t, os.MkdirAll(filepath.Dir(p), 0700))
			require.NoError(t, os.WriteFile(p, []byte("{"), 0600))
			workBeatRun(t, file, time.Now())
			require.Nil(t, getWork(t, file, "W-1").Closed)
			require.Contains(t, deliveryRun(t, file, "work", "show", "W-1"), "complete ledger")
			require.NoError(t, os.Remove(p))
			workBeatRun(t, file, time.Now())
			require.Equal(t, work.Done, getWork(t, file, "W-1").State)
		})
	}
}

func TestWorkDeliveryBudgetBeforeParent(t *testing.T) {
	file := testCrew(t, workCrewRoles)
	newWork(t, file)
	newWork(t, file)
	deliveryRun(t, file, "work", "part", "W-2", "W-1")
	deliveryRun(t, file, "work", "set", "W-2", "--budget", "5")
	for i, id := range []string{"W-1", "W-2"} {
		deliveryRun(t, file, "task", "new", "dev", "--work", id, "release")
		deliveryRun(t, file, "task", "done", []string{"T-1", "T-2"}[i])
	}
	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: file}}
	require.NoError(t, a.WithState(func(s *shift.Shift) error {
		b, err := worklist.WorkBook(a.App, s)
		if err != nil {
			return err
		}
		workops.CheckBudgets(s, b, map[string]cost.Row{"W-2": {Cost: 6}})
		for _, id := range []string{"W-1", "W-2"} {
			st := b.Status(id, s.Now())
			require.False(t, st.Ready)
			require.Equal(t, work.OnOwner, st.WaitsOn)
		}
		return nil
	}))
	workBeatRun(t, file, time.Now())
	require.Equal(t, work.Waiting, getWork(t, file, "W-1").State)
	require.Len(t, cli.AskStore(mustCrew(t, file)).Pending(), 1)
}

func TestWorkDeliveryRetryCannotDuplicateAnUnreadableReceipt(t *testing.T) {
	file := testCrew(t, workCrewRoles)
	newWork(t, file)
	deliveryRun(t, file, "task", "new", "dev", "--work", "W-1", "release")
	deliveryRun(t, file, "task", "done", "T-1")
	c := mustCrew(t, file)
	now := time.Now()
	workBeatRun(t, file, now)
	w := getWork(t, file, "W-1")
	require.NotNil(t, w.Closed)
	id := w.Closed.Notice
	path := filepath.Join(c.Layout().Asks(), id+".json")
	data := mustRead(t, path)
	// A crash between saving the ask and recording its ID, then a broken file.
	w.Closed.Notice = ""
	require.NoError(t, worklist.WorkStore(c).Put(w))
	require.NoError(t, os.WriteFile(path, []byte("{"), 0600))
	workBeatRun(t, file, now)
	require.Empty(t, getWork(t, file, "W-1").Closed.Notice)
	require.NoError(t, os.WriteFile(path, data, 0600))
	workBeatRun(t, file, now)
	require.Equal(t, id, getWork(t, file, "W-1").Closed.Notice)
	require.Len(t, cli.AskStore(c).Pending(), 1)

	// The primary reopen and the obligation to retire its receipt survive
	// even if the corresponding ask cannot be read until another beat.
	require.NoError(t, os.WriteFile(path, []byte("{"), 0600))
	deliveryRun(t, file, "work", "reopen", "W-1")
	old := getWork(t, file, "W-1")
	require.True(t, old.State.Open())
	require.NotNil(t, old.Retract)
	require.NoError(t, os.WriteFile(path, data, 0600))
	workBeatRun(t, file, now.Add(time.Hour))
	current := getWork(t, file, "W-1")
	require.Nil(t, current.Retract)
	require.NotNil(t, current.Closed)
	require.NotEqual(t, w.Closed.Receipt, current.Closed.Receipt)
	require.Len(t, cli.AskStore(c).Pending(), 1)
	previous, err := cli.AskStore(c).Get(id)
	require.NoError(t, err)
	require.Equal(t, asks.Ignored, previous.State)
}
