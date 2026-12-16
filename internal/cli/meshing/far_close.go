package meshing

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/delivery"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
)

// farCloseBeat runs the checks of the closes as done that a worker's lead asked for from another node and that wait on them
// (takeTaskClose keeps them, Task.FarCloses): while the mark says one waits, it reads which with no state lock, runs each check
// as task done runs one (PlanCheck, the machine's turn, RunCheck), then under the lock closes the task as its filer with the check
// that passed, or keeps the close as refused and sends its filer a rejected receipt with why. The task's closure goes back as its
// outcome, as any. A check stopped by a signal is run again by the next beat. The pass holds a lock of its own, so a beat that
// overlaps it runs none of its checks again. It fails nothing: what goes wrong is in the event log.
func (a *area) farCloseBeat() {
	var (
		c       *crew.Crew
		pending []task.Task
		unlock  func()
	)

	quiet := a.Copy()
	quiet.Err = io.Discard

	if quiet.ReadState(func(s *shift.Shift) error {
		if !s.State.Stopped.IsZero() || s.Crew.IsRetired() {
			return nil
		}

		if _, err := os.Stat(s.Crew.Layout().FarClose()); err != nil {
			return nil //nolint:nilerr // no mark: nothing waits
		}

		var err error
		if unlock, err = cli.TryLockFile(s.Crew.Layout().FarCloseLock()); err != nil {
			return nil //nolint:nilerr // busy: the pass that runs looks
		}

		c = s.Crew
		pending, err = farPending(c)

		return err
	}) != nil || c == nil {
		if unlock != nil {
			unlock()
		}

		return
	}

	defer unlock()

	if len(pending) == 0 {
		// Taken away under the lock a close is kept under, and only when none waits then either.
		_ = a.WithState(func(s *shift.Shift) error {
			if again, err := farPending(s.Crew); err == nil && len(again) == 0 {
				_ = os.Remove(s.Crew.Layout().FarClose())
			}

			return nil
		})

		return
	}

	for _, t := range pending {
		f, _ := t.PendingFarClose()

		if sig := a.farCloseRun(t.ID, f); sig != nil {
			unlock()
			cli.Raise(sig)
		}
	}
}

// farPending are the tasks of crew c with a close as done that waits on its check.
func farPending(c *crew.Crew) ([]task.Task, error) {
	all, err := cli.TaskStore(c).All()
	if err != nil {
		return nil, err
	}

	var pending []task.Task

	for _, t := range all {
		if _, ok := t.PendingFarClose(); ok {
			pending = append(pending, t)
		}
	}

	return pending, nil
}

// farCloseRun runs the check of close f of task id with no lock held, then records what came of it (farCloseRecord). It returns
// the signal that stopped the check, nil when none did: the close then still waits, for the next beat.
func (a *area) farCloseRun(id string, f task.FarClose) os.Signal {
	quiet := a.Copy()
	quiet.Err = io.Discard

	var (
		l          *ledger.Ledger
		plan       *ledger.CheckPlan
		crewPath   string
		checked    *ledger.Checked
		sig        os.Signal
		superseded error
	)

	err := quiet.ReadState(func(s *shift.Shift) error {
		l, crewPath = a.Ledger(s), s.Crew.Path

		// Superseded by a newer change of the task: refused with no check run.
		if t, err := s.Tasks.Get(id); err == nil {
			if why := t.Superseded(f); why != "" {
				superseded = errors.New(why)

				return nil
			}
		}

		var err error

		plan, err = l.PlanCheck(id, ledger.Change{State: task.Done, Note: f.Note, By: f.By})

		return err
	})

	if err == nil && plan != nil {
		ctx, stop := cli.SignalContext(cli.CheckSignals...)

		release, terr := delivery.CheckTurn(a.Err, ctx, l, plan, crewPath)
		if terr == nil {
			checked, err = l.RunCheck(ctx, plan)

			release()
		} else {
			err = terr
		}

		sig = stop()
	}

	if sig != nil || errors.Is(err, ledger.ErrCheckInterrupted) {
		return sig
	}

	if superseded != nil {
		err = superseded
	}

	var (
		fault *ledger.EnvFault
		tell  shift.CheckEnvTell
	)

	envFault := errors.As(err, &fault)

	saved := a.WithState(func(s *shift.Shift) error {
		a.farCloseRecord(s, id, f, checked, err)

		// A check that could not run is the environment's, as for task done here: kept on the task as check_env and the
		// dispatcher told once for the task and cause (checkEnvFault), besides the refusal its filer is sent.
		if envFault {
			if t, gerr := s.Tasks.Get(id); gerr == nil {
				var rerr error
				if tell, rerr = s.RecordCheckEnv(t, f.By, fault.Result); rerr != nil {
					s.Log(t.Role, "task-close-across", id, f.Request+": the fault could not be kept on the task: "+rerr.Error())
				} else if tell.Err != nil {
					s.Log(t.Role, "task-close-across", id, f.Request+": the dispatcher could not be told of the fault: "+tell.Err.Error())
				}
			}
		}

		return nil
	})

	// Told only once the state that holds the note is saved: a save that failed lost it, and the next run of the check tells.
	if envFault && tell.Queued && saved == nil {
		_ = a.WithState(func(s *shift.Shift) error { return s.MarkCheckEnvTold(id, fault.Result) })
	}

	return nil
}

// farCloseRecord closes task id as done for close f, on the check that passed (checked; nil when it had none to run), when f is
// still the close that waits on it and nothing superseded it since it was kept (Task.Superseded): the ledger refuses a task, a
// commit or a hand-out that changed since the check was planned.
// A check that failed or could not run, and a close the ledger refuses, are kept as refused and told to the filer
// (refuseFarClose). The caller holds the state lock.
func (a *area) farCloseRecord(s *shift.Shift, id string, f task.FarClose, checked *ledger.Checked, ran error) {
	t, err := s.Tasks.Get(id)
	if err != nil {
		s.Log("zmina", "task-close-across", id, f.Request+": "+err.Error())

		return
	}

	// Overtaken by a newer close of its filer, or settled by a beat that overlapped: nothing more to do for it.
	if cur, ok := t.PendingFarClose(); !ok || cur.Request != f.Request {
		return
	}

	// A newer change of the task's state, role or hand-out than the close is refused, whatever its check came to.
	if why := t.Superseded(f); why != "" {
		a.refuseFarClose(s, t, f, why)

		return
	}

	if ran == nil {
		prev := s.By
		s.By = f.By

		far := f
		closed, err := a.Ledger(s).Set(id, ledger.Change{State: task.Done, Note: f.Note, By: f.By, Checked: checked, Far: &far})
		s.By = prev

		if err == nil {
			s.Log(closed.Role, "task-close-across", id, fmt.Sprintf("%s from %s: %s, its check passed", f.Request, f.By,
				closed.Status()))
			s.NotifyClosed()
			s.ReleaseWaiters()
			s.Deliver()

			return
		}

		if errors.Is(err, ledger.ErrAlreadyDone) {
			err = errors.New("it is done already")
		}

		ran = err
	}

	if t, err = s.Tasks.Get(id); err == nil {
		a.refuseFarClose(s, t, f, ran.Error())
	}
}

// refuseFarClose keeps close f of task t as refused, with why, and sends its filer a rejected receipt for the envelope it came in:
// the receipt first, so a close kept as refused is never one its filer was not sent (a copy of the receipt is the same envelope).
// The task stays as it is.
func (a *area) refuseFarClose(s *shift.Shift, t task.Task, f task.FarClose, why string) {
	here := txt.IfEmpty(s.Crew.Here, s.Node)
	reason := refusedf("%s on %s: %s", t.ID, here, why).Error()

	if err := farRefusal(f, reason); err != nil {
		s.Log(t.Role, "task-close-across", t.ID, f.Request+": its refusal could not be queued, tried again next beat: "+err.Error())

		return
	}

	f.Outcome, f.Why = task.FarRefused, why
	t.KeepFarClose(f)

	if err := s.Tasks.Put(t); err != nil {
		s.Log(t.Role, "task-close-across", t.ID, f.Request+": "+err.Error())

		return
	}

	s.Log(t.Role, "task-close-across", t.ID, fmt.Sprintf("%s from %s: refused: %s", f.Request, f.By, why))
}

// farRefusal queues the rejected receipt of close f, with reason, back to its filer's node.
func farRefusal(f task.FarClose, reason string) error {
	me, err := localnode.Open()
	if err != nil {
		return err
	}

	role, node, _ := strings.Cut(f.By, "@")
	of := mesh.CrewBody{RequestID: f.Request, FromRole: role, ToRole: f.To}
	now := time.Now().UTC()

	_, err = me.QueueReceipt(f.Crew, mesh.Address{Node: node, Crew: f.Crew}, &of,
		mesh.Receipt{Envelope: f.Envelope, Track: mesh.TrackOutcome, Stage: "rejected", At: now, Reason: reason}, now)

	return err
}
