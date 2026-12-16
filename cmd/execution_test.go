package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/worklist"
	"github.com/iamnikolie/zmina/internal/cli/working"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/execution"
	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/stretchr/testify/require"
)

func TestExecutionRevalidateDependenciesAtResume(t *testing.T) {
	c := testCrew(t, "  dev: {}\n  qa: {}\n")
	call := func(args ...string) string {
		t.Helper()
		out, _, err := zm(t, c, args...)
		require.NoError(t, err)
		return out
	}
	call("task", "new", "dev", "Prepare a guide")
	call("task", "new", "qa", "Check the links")
	p := filepath.Join(t.TempDir(), "observed")
	require.NoError(t, os.WriteFile(p, []byte("captured answer"), 0600))
	call("execution", "observe", "T-1", "answer", "--file", p)
	call("execution", "observe", "T-1", "answer", "--file", p)
	require.NoError(t, os.WriteFile(p, []byte("different answer"), 0600))
	_, _, err := zm(t, c, "execution", "observe", "T-1", "answer", "--file", p)
	require.ErrorContains(t, err, "already used")
	call("execution", "save", "T-1", "--watch", "T-2", "--cursor", "outline", "--next", "proof")
	require.Contains(t, call("task", "show", "1"), "execution resume T-1")
	require.Contains(t, call("execution", "resume", "1"), "next: proof")
	call("task", "park", "T-1", "--note", "return after proof")
	call("task", "done", "T-2")
	_, _, err = zm(t, c, "later", "take", "1", "dev")
	require.ErrorContains(t, err, "T-2 changed")
	_, _, err = zm(t, c, "execution", "save", "T-1", "--cursor", "proof", "--next", "layout")
	require.ErrorContains(t, err, "--revalidate")
	call("execution", "save", "T-1", "--cursor", "proof", "--next", "layout", "--revalidate")
	call("later", "take", "1", "dev")
	out := call("execution", "replay", "T-3", "--json")
	var state execution.State
	require.NoError(t, json.Unmarshal([]byte(out), &state))
	require.Equal(t, "T-1", state.Task)
	require.Equal(t, 3, state.Seq)
	require.Equal(t, "captured answer", state.Observations["answer"])
	require.Equal(t, "layout", state.Checkpoint.Next)
	_, _, err = zm(t, c, "execution", "resume", "T-3")
	require.ErrorContains(t, err, "review before resuming")
	call("execution", "save", "T-3", "--cursor", "resumed", "--next", "layout", "--revalidate")
	require.Contains(t, call("execution", "resume", "3"), "next: layout")
	t.Setenv("ZMINA_ROLE", "qa")
	_, _, err = zm(t, c, "execution", "save", "3", "--cursor", "third", "--next", "publish")
	require.ErrorContains(t, err, "belongs to dev")
}

func TestExecutionDecisionPinAndReopen(t *testing.T) {
	c := testCrew(t, "  dev: {}\n")
	call := func(args ...string) string {
		t.Helper()
		out, _, err := zm(t, c, args...)
		require.NoError(t, err)
		return out
	}
	call("task", "new", "dev", "Prepare the guide")
	call("todo", "add", "Choose the edition")
	call("execution", "save", "T-1", "--cursor", "draft", "--next", "print", "--watch", "A-1")
	call("task", "done", "1")
	call("todo", "answer", "A-1", "short")
	_, _, err := zm(t, c, "task", "set", "T-1", "open")
	require.ErrorContains(t, err, "A-1 changed")
	call("execution", "save", "T-1", "--cursor", "short edition", "--next", "print", "--revalidate")
	call("task", "set", "T-1", "open")
}

func TestExecutionRetireOptionalPin(t *testing.T) {
	c := testCrew(t, "  dev: {}\n")
	call := func(args ...string) { t.Helper(); _, _, err := zm(t, c, args...); require.NoError(t, err) }
	call("task", "new", "dev", "Prepare a guide")
	call("todo", "add", "Choose the edition")
	save := []string{"execution", "save", "T-1", "--cursor", "draft", "--next", "proof"}
	call(append(save, "--watch", "A-1")...)
	_, _, err := zm(t, c, append(save, "--unwatch", "A-1")...)
	require.ErrorContains(t, err, "only a reviewed")
	call(append(save, "--unwatch", "A-1", "--revalidate")...)
	call("todo", "answer", "A-1", "short")
	call("execution", "resume", "1")
}

func TestExecutionStaysWithProviderLockOnMove(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	_, _, err := zm(t, file, "task", "new", "dev", "Prepare a guide")
	require.NoError(t, err)
	canMove := func() error {
		return (&app{App: &cli.App{CrewFile: file}}).ReadState(func(s *shift.Shift) error {
			item, err := s.Tasks.Get("T-1")
			require.NoError(t, err)
			return s.CheckMoveExecution(item)
		})
	}
	require.NoError(t, canMove())
	_, _, err = zm(t, file, "execution", "save", "1", "--cursor", "draft", "--next", "proof")
	require.NoError(t, err)
	require.ErrorContains(t, canMove(), "local execution journal")
}

func TestExecutionWaiterIsReleasedOnlyAfterReview(t *testing.T) {
	file := testCrew(t, "  dev: {}\n  qa: {}\n")
	do := func(args ...string) string {
		t.Helper()
		out, _, err := zm(t, file, args...)
		require.NoError(t, err)
		return out
	}
	do("task", "new", "dev", "Prepare a guide")
	do("task", "new", "qa", "Check a guide")
	do("execution", "save", "1", "--cursor", "draft", "--next", "proof", "--watch", "T-2")
	do("task", "set", "T-1", "waiting", "--on", "T-2")
	do("task", "done", "T-2")
	require.NoError(t, (&app{App: &cli.App{CrewFile: file}}).WithState(func(s *shift.Shift) error {
		prev := len(s.State.Role("dev").Inbox)
		s.ReleaseWaiters()
		s.ReleaseWaiters()
		require.Len(t, s.State.Role("dev").Inbox, prev)
		item, err := s.Tasks.Get("T-1")
		require.NoError(t, err)
		require.Equal(t, task.Waiting, item.State)
		require.Equal(t, "T-2", item.On)
		return nil
	}))
	do("execution", "save", "1", "--cursor", "proof ready", "--next", "publish", "--revalidate")
	require.NoError(t, (&app{App: &cli.App{CrewFile: file}}).WithState(func(s *shift.Shift) error {
		s.ReleaseWaiters()
		item, err := s.Tasks.Get("T-1")
		require.NoError(t, err)
		require.Equal(t, task.Open, item.State)
		return nil
	}))
}

func TestExecutionFencesOldRolesAndRecoversInterruptedTake(t *testing.T) {
	file := testCrew(t, "  dev: {}\n  qa: {}\n")
	do := func(args ...string) string {
		t.Helper()
		out, _, err := zm(t, file, args...)
		require.NoError(t, err)
		return out
	}
	do("task", "new", "dev", "Prepare a guide")
	do("execution", "save", "1", "--cursor", "draft", "--next", "proof")
	do("task", "park", "1", "--note", "check proof")
	var item later.Item
	require.NoError(t, (&app{App: &cli.App{CrewFile: file}}).ReadState(func(s *shift.Shift) error { var err error; item, err = s.Later.Get("1"); return err }))
	do("later", "take", "1", "qa")
	// Crash after the new task was persisted but just before the item was closed.
	require.NoError(t, (&app{App: &cli.App{CrewFile: file}}).WithState(func(s *shift.Shift) error { return s.Later.Put(item) }))
	save := func(id string) error {
		_, _, err := zm(t, file, "execution", "save", id, "--cursor", "resumed", "--next", "proof", "--revalidate")
		return err
	}
	require.ErrorContains(t, save("1"), "already claimed")
	require.ErrorContains(t, save("2"), "finish taking")
	_, _, err := zm(t, file, "later", "take", "1", "dev")
	require.ErrorContains(t, err, "already claimed")
	require.Contains(t, do("later", "take", "1", "qa"), "T-2")
	require.NoError(t, save("2"))
	t.Setenv("ZMINA_ROLE", "dev")
	require.ErrorContains(t, save("1"), "superseded")
	_, _, err = zm(t, file, "execution", "observe", "1", "late", "--file", file)
	require.ErrorContains(t, err, "superseded")
	t.Setenv("ZMINA_ROLE", "")
	_, _, err = zm(t, file, "task", "show", "3")
	require.Error(t, err)
}

func TestExecutionPreflightAndDurableInputs(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	a := &app{App: &cli.App{CrewFile: file}}
	require.NoError(t, a.WithState(func(s *shift.Shift) error {
		store := worklist.WorkStore(s.Crew)
		w, err := store.Add(work.Work{Title: "Publish guide", Why: "reader", DoneWhen: "guide is available"}, time.Now())
		require.NoError(t, err)
		item, err := s.Tasks.Add(task.Task{Role: "dev", Asked: "Prepare a guide", Works: []string{w.ID}, Check: &donecheck.Spec{}}, s.Now())
		require.NoError(t, err)
		in := worklist.ExecInputs(s)
		cp, err := in.Capture(item, "draft", "proof", nil)
		require.NoError(t, err)
		st, err := working.RecordExec(s, item.ID, execution.Event{Kind: execution.Save, Checkpoint: cp})
		require.NoError(t, err)
		changed := item
		changed.Brief = "new instructions"
		require.ErrorContains(t, in.Check(changed, st), "T-1 changed")
		changed = item
		changed.Checkpoint = &record.Ref{Revision: "new"}
		require.ErrorContains(t, in.Check(changed, st), "handoff changed")
		_, err = in.Capture(changed, "draft", "proof", nil)
		require.Error(t, err)
		w.Wait = &work.Wait{On: "owner"}
		require.NoError(t, store.Put(w))
		require.ErrorContains(t, in.Check(item, st), "W-1 changed")
		w.Wait = nil
		w.AcceptanceTurn++
		require.NoError(t, store.Put(w))
		require.ErrorContains(t, in.Check(item, st), "W-1 changed")
		_, err = a.Ledger(s).PlanCheck(item.ID, ledger.Change{State: task.Done, By: "hand"})
		require.ErrorContains(t, err, "W-1 changed")
		return nil
	}))
}
