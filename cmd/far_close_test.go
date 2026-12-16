package cmd

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/testgit"
)

// farReq is a close of a task on beta written on alpha: its envelope's id, its body and when it was written.
type farReq struct {
	id   string
	b    mesh.CrewBody
	sent time.Time
}

// farClose writes on alpha a close of task id on beta from fromRole, as of sent, without queueing it.
func (w *linesWorld) farClose(fromRole, id, state, note string, sent time.Time) farReq {
	w.t.Helper()

	me, err := mesh.Open(filepath.Join(w.homeA, ".zmina", "mesh"))
	require.NoError(w.t, err)

	rid, err := mesh.NewRequestID(me.Name, sent)
	require.NoError(w.t, err)

	b, err := mesh.NewCrewBody(mesh.KindTaskClose, rid, fromRole, "", "", mesh.TaskClose{TaskID: id, State: state, Note: note})
	require.NoError(w.t, err)

	e, err := me.NewCrewEnvelope("acme", mesh.Address{Node: "beta", Crew: "acme"}, b, sent)
	require.NoError(w.t, err)

	return farReq{id: e.ID, b: b, sent: sent}
}

// takeOnBeta is beta taking close r, as its node does each time the envelope is handed to it.
func (w *linesWorld) takeOnBeta(r farReq) error {
	w.t.Helper()

	var err error

	w.as("beta", func(file string) {
		a := &app{App: &cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard}}
		err = a.takeTaskClose("acme", mesh.Address{Node: "alpha", Crew: "acme"}, r.id, r.b, r.sent)
	})

	return err
}

// farBeat is the ticker's pass on node for the closes that wait on a check.
func (w *linesWorld) farBeat(node string) {
	w.t.Helper()

	w.as(node, func(file string) {
		(&app{App: &cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard}}).farCloseBeat()
	})
}

// TestFarCloseIsTakenOnceAndALateOneIsRefused: a close from the lead is taken once: the same envelope taken again, after a lost
// receipt or a crash before it was marked seen, changes nothing, also once the owner reopened the task; another close written
// before that reopen, or before the close taken already, is late and refused; one written after it is taken.
func TestFarCloseIsTakenOnceAndALateOneIsRefused(t *testing.T) {
	body := linesCrew("%s", linesNodes, acrossLeadRoles)
	w := newLinesWorld(t, body, body)
	id := w.filedOnBeta("research-lead", "researcher", "pull", "the", "numbers")

	first := w.farClose("research-lead", id, "done", "good", time.Now())
	require.NoError(t, w.takeOnBeta(first))

	done := w.taskOn("beta", id)
	require.Equal(t, task.Done, done.State)
	require.Len(t, done.FarCloses, 1)
	assert.Equal(t, task.FarApplied, done.FarCloses[0].Outcome)

	require.NoError(t, w.takeOnBeta(first))

	again := w.taskOn("beta", id)
	assert.Equal(t, done.Updated, again.Updated, "a copy taken again changes nothing")
	assert.Equal(t, done.Closed, again.Closed)
	assert.Len(t, again.FarCloses, 1)

	_, err := w.on("beta", "", "task", "set", id, "open", "--note", "one more source")
	require.NoError(t, err)

	reopened := w.taskOn("beta", id)
	require.Equal(t, task.Open, reopened.State)
	require.True(t, reopened.StateAt.After(first.sent), "the reopen is after the close that was written first")

	require.NoError(t, w.takeOnBeta(first))
	assert.Equal(t, task.Open, w.taskOn("beta", id).State, "a copy coming after the reopen does not close it again")
	assert.Equal(t, reopened.Updated, w.taskOn("beta", id).Updated)

	// Written after the first close and before the reopen, whatever the time between them.
	between := first.sent.Add(reopened.StateAt.Sub(first.sent) / 2)

	err = w.takeOnBeta(w.farClose("research-lead", id, "dropped", "", between))
	require.ErrorIs(t, err, mesh.ErrRefused)
	assert.ErrorContains(t, err, "and the task became open here at")

	err = w.takeOnBeta(w.farClose("research-lead", id, "dropped", "", first.sent.Add(-time.Second)))
	require.ErrorIs(t, err, mesh.ErrRefused)
	assert.ErrorContains(t, err, "before "+first.b.RequestID)
	assert.Equal(t, task.Open, w.taskOn("beta", id).State)

	require.NoError(t, w.takeOnBeta(w.farClose("research-lead", id, "dropped", "not needed", time.Now())))
	assert.Equal(t, task.Dropped, w.taskOn("beta", id).State)
}

// TestFarCloseOnlyFromTheExactFiler: a task one copy of the lead filed is closed from another node by that copy only: another
// copy, and the lead's bare name, are refused there.
func TestFarCloseOnlyFromTheExactFiler(t *testing.T) {
	roles := strings.Replace(acrossLeadRoles, "research-lead: {place: alpha}", "research-lead: {place: alpha, instances: 3}", 1)
	body := linesCrew("%s", linesNodes, roles)
	w := newLinesWorld(t, body, body)
	id := w.filedOnBeta("research-lead#2", "researcher", "pull", "the", "numbers")
	require.Equal(t, "research-lead#2@alpha", w.taskOn("beta", id).By)

	for _, who := range []string{"research-lead#3", "research-lead"} {
		err := w.takeOnBeta(w.farClose(who, id, "dropped", "", time.Now()))
		require.ErrorIs(t, err, mesh.ErrRefused, who)
		assert.ErrorContains(t, err, "was filed by research-lead#2@alpha", who)
		assert.Equal(t, task.Open, w.taskOn("beta", id).State, who)
	}

	require.NoError(t, w.takeOnBeta(w.farClose("research-lead#2", id, "dropped", "", time.Now())))
	assert.Equal(t, task.Dropped, w.taskOn("beta", id).State)
}

// TestFarCloseRunsTheTasksCheckOnItsNode: the lead's close as done of a task with a check is taken and waits on it; the ticker on
// the worker's node runs it with no lock held. One that fails is refused and the lead's record says so; a task that changed while
// its check ran is not closed on it; one that passes closes the task as the lead, with the check kept in its closure.
func TestFarCloseRunsTheTasksCheckOnItsNode(t *testing.T) {
	body := linesCrew("%s", linesNodes, acrossLeadRoles)
	w := newLinesWorld(t, body, body)
	id := w.filedOnBeta("research-lead", "researcher", "pull", "the", "numbers")

	repo := t.TempDir()
	testgit.Run(t, repo, "init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a"), []byte("a"), 0o600))
	testgit.Run(t, repo, "add", ".")
	testgit.Run(t, repo, "commit", "-q", "-m", "a")

	w.as("beta", func(file string) {
		c, err := crew.Load(file)
		require.NoError(t, err)

		store := cli.TaskStore(c)
		tk, err := store.Get(id)
		require.NoError(t, err)

		tk.Repo, tk.Worktree, tk.Branch, tk.Base = repo, repo, "main", "main"
		tk.Check, tk.CheckBy = &donecheck.Spec{Run: "test -f ok"}, "hand"
		require.NoError(t, store.Put(tk))
	})

	// Taken, and waiting on its check: the task is still open.
	out, err := w.on("alpha", "research-lead", "task", "done", "beta/"+id)
	require.NoError(t, err)

	rid := farRequestOf(t, out, "close")
	tk := w.taskOn("beta", id)
	assert.Equal(t, task.Open, tk.State)

	f, ok := tk.PendingFarClose()
	require.True(t, ok)
	assert.Equal(t, rid, f.Request)

	// It fails: refused, the task open, and the lead's record says why.
	w.farBeat("beta")

	tk = w.taskOn("beta", id)
	assert.Equal(t, task.Open, tk.State)
	require.Len(t, tk.FarCloses, 1)
	assert.Equal(t, task.FarRefused, tk.FarCloses[0].Outcome)
	assert.Contains(t, tk.FarCloses[0].Why, "test -f ok")

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	out, err = w.on("alpha", "", "message", "show", rid)
	require.NoError(t, err)
	assert.Contains(t, out, rid+" · close · refused: ")
	assert.Contains(t, out, "test -f ok")

	// The work is fixed; a task changed while its check ran is not closed on that run.
	require.NoError(t, os.WriteFile(filepath.Join(repo, "ok"), []byte("ok"), 0o600))
	testgit.Run(t, repo, "add", ".")
	testgit.Run(t, repo, "commit", "-q", "-m", "ok")

	_, err = w.on("alpha", "research-lead", "task", "done", "beta/"+id)
	require.NoError(t, err)

	f, ok = w.taskOn("beta", id).PendingFarClose()
	require.True(t, ok)

	var checked *ledger.Checked

	w.as("beta", func(file string) {
		a := &app{App: &cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard}}
		require.NoError(t, a.ReadState(func(s *shift.Shift) error {
			l := a.Ledger(s)

			plan, err := l.PlanCheck(id, ledger.Change{State: task.Done, By: f.By})
			require.NoError(t, err)
			require.NotNil(t, plan)

			checked, err = l.RunCheck(context.Background(), plan)

			return err
		}))
	})

	_, err = w.on("beta", "", "task", "set", id, "--note", "one more thing")
	require.NoError(t, err)

	w.as("beta", func(file string) {
		a := &app{App: &cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard}}
		require.NoError(t, a.WithState(func(s *shift.Shift) error {
			a.farCloseRecord(s, id, f, checked, nil)

			return nil
		}))
	})

	tk = w.taskOn("beta", id)
	assert.Equal(t, task.Open, tk.State)

	got, ok := tk.FarClose(f.Request)
	require.True(t, ok)
	assert.Equal(t, task.FarRefused, got.Outcome)

	// It passes: closed as the lead, on the check.
	_, err = w.on("alpha", "research-lead", "task", "done", "beta/"+id, "--note", "the table is good")
	require.NoError(t, err)

	w.farBeat("beta")

	tk = w.taskOn("beta", id)
	require.Equal(t, task.Done, tk.State)
	require.NotNil(t, tk.Closed)
	assert.Equal(t, "research-lead@alpha", tk.Closed.By)
	assert.Equal(t, "the table is good", tk.Closed.Note)
	require.NotNil(t, tk.Closed.Check)
	assert.Equal(t, task.FarApplied, tk.FarCloses[len(tk.FarCloses)-1].Outcome)

	// Nothing waits any more: the next pass takes the mark away.
	w.farBeat("beta")
	w.as("beta", func(file string) {
		c, err := crew.Load(file)
		require.NoError(t, err)
		assert.NoFileExists(t, c.Layout().FarClose())
	})
}

// TestLeadsAnswerFromAnotherNodeReachesADownWorker: the lead on alpha answers its worker's question on beta while the worker is
// down: the answer waits in its queue for when it is up. With its queue full, the answer is owed in the ask's file and a later
// beat queues it once there is room, once.
func TestLeadsAnswerFromAnotherNodeReachesADownWorker(t *testing.T) {
	body := linesCrew("%s", linesNodes, acrossLeadRoles)
	w := newLinesWorld(t, body, body)

	out, err := w.on("beta", "researcher", "todo", "add", "Which source?")
	require.NoError(t, err)
	require.Equal(t, "A-1", strings.TrimSpace(out))

	_, err = w.on("alpha", "research-lead", "todo", "answer", "beta/A-1", "the", "archive")
	require.NoError(t, err)

	got := w.askOn("beta", "A-1")
	assert.Equal(t, "the archive", got.Answer)
	assert.Nil(t, got.Lapse, "told: nothing owed")
	assert.Contains(t, strings.Join(w.inbox("beta", "researcher"), "\n"),
		"[zmina] Your lead research-lead answered your A-1 («Which source?»): «the archive».")

	// A full queue: owed, not lost.
	out, err = w.on("beta", "researcher", "todo", "add", "Which year?")
	require.NoError(t, err)
	require.Equal(t, "A-2", strings.TrimSpace(out))

	full := func(lines []string) {
		w.as("beta", func(file string) {
			a := &app{App: &cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard}}
			require.NoError(t, a.WithState(func(s *shift.Shift) error {
				r := s.State.Role("researcher")
				r.Inbox = lines

				if s.State.Roles == nil {
					s.State.Roles = map[string]*shift.RoleState{}
				}

				s.State.Roles["researcher"] = r

				return nil
			}))
		})
	}

	fill := make([]string, 20)
	for i := range fill {
		fill[i] = "[zmina] something else"
	}

	full(fill)

	_, err = w.on("alpha", "research-lead", "todo", "answer", "beta/A-2", "2025")
	require.NoError(t, err)

	got = w.askOn("beta", "A-2")
	assert.Equal(t, "2025", got.Answer)
	require.NotNil(t, got.Lapse, "owed while the queue is full")
	assert.NotContains(t, strings.Join(w.inbox("beta", "researcher"), "\n"), "answered your A-2")

	full(nil)

	for range 2 {
		w.as("beta", func(file string) {
			(&app{App: &cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard}}).wired().Beat("todo", time.Now())
		})
	}

	n := 0

	for _, l := range w.inbox("beta", "researcher") {
		if strings.Contains(l, "answered your A-2") {
			n++
		}
	}

	assert.Equal(t, 1, n, "queued once")
	assert.Nil(t, w.askOn("beta", "A-2").Lapse)
}

// TestPendingFarCloseIsSupersededByANewerChange: a close as done from the lead, taken and waiting on its check, is bound to the
// task as it was then. A newer change of the task's state (even back to open), its role or its hand-out supersedes it: the next
// beat refuses it without running its check, the task stays as the newer change left it, and the lead hears why. A note or a
// new check does not: the beat runs the check the task has then and closes it.
func TestPendingFarCloseIsSupersededByANewerChange(t *testing.T) {
	cases := []struct {
		name   string
		change func(w *linesWorld, id string)
		state  task.State
		why    string
	}{
		{"dropped and opened again", func(w *linesWorld, id string) {
			_, err := w.on("beta", "", "task", "drop", id, "--note", "not now")
			require.NoError(t, err)
			_, err = w.on("beta", "", "task", "set", id, "open", "--note", "more work")
			require.NoError(t, err)
		}, task.Open, "became open"},
		{"dropped", func(w *linesWorld, id string) {
			_, err := w.on("beta", "", "task", "drop", id, "--note", "not now")
			require.NoError(t, err)
		}, task.Dropped, "became dropped"},
		{"given to another role", func(w *linesWorld, id string) {
			_, err := w.on("beta", "", "task", "set", id, "--role", "analyst")
			require.NoError(t, err)
		}, task.Open, "given to analyst"},
		{"handed out again", func(w *linesWorld, id string) {
			w.as("beta", func(file string) {
				c, err := crew.Load(file)
				require.NoError(t, err)

				store := cli.TaskStore(c)
				tk, err := store.Get(id)
				require.NoError(t, err)

				tk.Delivery = &task.Delivery{ID: "packet-2", Role: tk.Role, Gen: tk.NextGen(), QueuedAt: time.Now().UTC()}
				require.NoError(t, store.Put(tk))
			})
		}, task.Open, "handed out again"},
		{"a note", func(w *linesWorld, id string) {
			_, err := w.on("beta", "", "task", "set", id, "--note", "one more thing")
			require.NoError(t, err)
		}, task.Done, ""},
		{"a new check", func(w *linesWorld, id string) {
			w.as("beta", func(file string) {
				c, err := crew.Load(file)
				require.NoError(t, err)

				store := cli.TaskStore(c)
				tk, err := store.Get(id)
				require.NoError(t, err)

				tk.Check = &donecheck.Spec{Run: tk.Check.Run + " && true"}
				require.NoError(t, store.Put(tk))
			})
		}, task.Done, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := linesCrew("%s", linesNodes, acrossLeadRoles)
			w := newLinesWorld(t, body, body)
			id := w.filedOnBeta("research-lead", "researcher", "read", "the", "sources")

			repo := t.TempDir()
			testgit.Run(t, repo, "init", "-q", "-b", "main")
			require.NoError(t, os.WriteFile(filepath.Join(repo, "a"), []byte("a"), 0o600))
			testgit.Run(t, repo, "add", ".")
			testgit.Run(t, repo, "commit", "-q", "-m", "a")

			ran := filepath.Join(t.TempDir(), "ran")

			w.as("beta", func(file string) {
				c, err := crew.Load(file)
				require.NoError(t, err)

				store := cli.TaskStore(c)
				tk, err := store.Get(id)
				require.NoError(t, err)

				tk.Repo, tk.Worktree, tk.Branch, tk.Base = repo, repo, "main", "main"
				tk.Check, tk.CheckBy = &donecheck.Spec{Run: "touch " + ran}, "hand"
				require.NoError(t, store.Put(tk))
			})

			out, err := w.on("alpha", "research-lead", "task", "done", "beta/"+id)
			require.NoError(t, err)

			rid := farRequestOf(t, out, "close")

			f, ok := w.taskOn("beta", id).PendingFarClose()
			require.True(t, ok)
			require.NotNil(t, f.Taken)

			tc.change(w, id)
			w.farBeat("beta")

			tk := w.taskOn("beta", id)
			assert.Equal(t, tc.state, tk.State)

			got, ok := tk.FarClose(rid)
			require.True(t, ok)

			if tc.why == "" {
				assert.Equal(t, task.FarApplied, got.Outcome)
				assert.FileExists(t, ran)

				return
			}

			assert.Equal(t, task.FarRefused, got.Outcome)
			assert.Contains(t, got.Why, tc.why)
			assert.NoFileExists(t, ran, "a superseded close runs no check")

			_, err = w.on("alpha", "", "node", "sync")
			require.NoError(t, err)

			out, err = w.on("alpha", "", "message", "show", rid)
			require.NoError(t, err)
			assert.Contains(t, out, rid+" · close · refused: ")
			assert.Contains(t, out, tc.why)
		})
	}
}

// TestSupersededFarCloseIsRefusedBeforeItIsApplied: a change that lands while the check runs, after the beat read the task, is
// refused when the beat records it, for what superseded it, though the check passed.
func TestSupersededFarCloseIsRefusedBeforeItIsApplied(t *testing.T) {
	body := linesCrew("%s", linesNodes, acrossLeadRoles)
	w := newLinesWorld(t, body, body)
	id := w.filedOnBeta("research-lead", "researcher", "read", "the", "sources")

	repo := t.TempDir()
	testgit.Run(t, repo, "init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a"), []byte("a"), 0o600))
	testgit.Run(t, repo, "add", ".")
	testgit.Run(t, repo, "commit", "-q", "-m", "a")

	w.as("beta", func(file string) {
		c, err := crew.Load(file)
		require.NoError(t, err)

		store := cli.TaskStore(c)
		tk, err := store.Get(id)
		require.NoError(t, err)

		tk.Repo, tk.Worktree, tk.Branch, tk.Base = repo, repo, "main", "main"
		tk.Check, tk.CheckBy = &donecheck.Spec{Run: "true"}, "hand"
		require.NoError(t, store.Put(tk))
	})

	_, err := w.on("alpha", "research-lead", "task", "done", "beta/"+id)
	require.NoError(t, err)

	f, ok := w.taskOn("beta", id).PendingFarClose()
	require.True(t, ok)

	// The beat's read and run, then the owner's drop and reopen, then its record.
	var checked *ledger.Checked

	w.as("beta", func(file string) {
		a := &app{App: &cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard}}
		require.NoError(t, a.ReadState(func(s *shift.Shift) error {
			l := a.Ledger(s)

			plan, err := l.PlanCheck(id, ledger.Change{State: task.Done, By: f.By})
			require.NoError(t, err)
			require.NotNil(t, plan)

			checked, err = l.RunCheck(context.Background(), plan)

			return err
		}))
	})

	_, err = w.on("beta", "", "task", "drop", id, "--note", "not now")
	require.NoError(t, err)
	_, err = w.on("beta", "", "task", "set", id, "open", "--note", "more work")
	require.NoError(t, err)

	w.as("beta", func(file string) {
		a := &app{App: &cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard}}
		require.NoError(t, a.WithState(func(s *shift.Shift) error {
			a.farCloseRecord(s, id, f, checked, nil)

			return nil
		}))
	})

	tk := w.taskOn("beta", id)
	assert.Equal(t, task.Open, tk.State)

	got, ok := tk.FarClose(f.Request)
	require.True(t, ok)
	assert.Equal(t, task.FarRefused, got.Outcome)
	assert.Contains(t, got.Why, "became open")
}

// TestFarCloseWhoseCheckCannotRunIsTheEnvironments: a check of a far close that could not run (the shell did not find it) is
// refused to the lead as before, and kept on the task as check_env, the dispatcher told once for it, as task done here does.
func TestFarCloseWhoseCheckCannotRunIsTheEnvironments(t *testing.T) {
	body := linesCrew("%s", linesNodes, acrossLeadRoles)
	w := newLinesWorld(t, body, body)
	id := w.filedOnBeta("research-lead", "researcher", "pull", "the", "numbers")

	repo := t.TempDir()
	testgit.Run(t, repo, "init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a"), []byte("a"), 0o600))
	testgit.Run(t, repo, "add", ".")
	testgit.Run(t, repo, "commit", "-q", "-m", "a")

	w.as("beta", func(file string) {
		c, err := crew.Load(file)
		require.NoError(t, err)

		store := cli.TaskStore(c)
		tk, err := store.Get(id)
		require.NoError(t, err)

		tk.Repo, tk.Worktree, tk.Branch, tk.Base = repo, repo, "main", "main"
		tk.Check, tk.CheckBy = &donecheck.Spec{Run: "no-such-check-anywhere"}, "hand"
		require.NoError(t, store.Put(tk))
	})

	_, err := w.on("alpha", "research-lead", "task", "done", "beta/"+id)
	require.NoError(t, err)

	w.farBeat("beta")

	tk := w.taskOn("beta", id)
	assert.Equal(t, task.Open, tk.State)
	require.Len(t, tk.FarCloses, 1)
	assert.Equal(t, task.FarRefused, tk.FarCloses[0].Outcome)

	require.NotNil(t, tk.CheckEnv, "kept on the task as the environment's")
	assert.Equal(t, "no-such-check-anywhere", tk.CheckEnv.Run)
	assert.Len(t, tk.CheckEnvTold, 1, "the dispatcher is told, once")
}

// A far close whose check could not run, on a node whose state does not save: the fault is kept on the task, but the note to the
// dispatcher was lost with the state, so the cause is not marked told and the next run of the check tells it.
func TestFarCloseFaultIsNotMarkedToldWhenItsNoteWasNotSaved(t *testing.T) {
	body := linesCrew("%s", linesNodes, acrossLeadRoles)
	w := newLinesWorld(t, body, body)
	id := w.filedOnBeta("research-lead", "researcher", "pull", "the", "numbers")

	repo := t.TempDir()
	testgit.Run(t, repo, "init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a"), []byte("a"), 0o600))
	testgit.Run(t, repo, "add", ".")
	testgit.Run(t, repo, "commit", "-q", "-m", "a")

	var state string

	w.as("beta", func(file string) {
		c, err := crew.Load(file)
		require.NoError(t, err)

		store := cli.TaskStore(c)
		tk, err := store.Get(id)
		require.NoError(t, err)

		tk.Repo, tk.Worktree, tk.Branch, tk.Base = repo, repo, "main", "main"
		tk.Check, tk.CheckBy = &donecheck.Spec{Run: "no-such-check-anywhere"}, "hand"
		require.NoError(t, store.Put(tk))

		state = filepath.Join(c.StateDir(), "state.json")
	})

	_, err := w.on("alpha", "research-lead", "task", "done", "beta/"+id)
	require.NoError(t, err)

	// The state's save keeps the one before it as state.json.prev: a folder there that holds a file fails every save.
	require.FileExists(t, state)
	require.NoError(t, os.RemoveAll(state+".prev"))
	require.NoError(t, os.MkdirAll(filepath.Join(state+".prev", "x"), 0o700))

	w.farBeat("beta")

	tk := w.taskOn("beta", id)
	require.NotNil(t, tk.CheckEnv, "kept on the task as the environment's")
	assert.Empty(t, tk.CheckEnvTold, "the dispatcher's note was not saved: not told")
}
