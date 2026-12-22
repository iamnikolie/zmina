package delivery

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/turn"
	"github.com/iamnikolie/zmina/internal/txt"
)

// checkTurnSayEvery is how often closing a task says again that its check still waits for the machine's turn.
const checkTurnSayEvery = 5 * time.Minute

// CheckTurn takes the machine's test turn for a check that asks for it (done_check turn: true) before the check runs, in
// order of arrival, for up to its wait; the check's own timeout starts after it. The turn is passed down to the check in
// ZMINA_TEST_TURN (l.Env), so a make test or make verify inside it does not wait for itself. A wait that runs out is an
// *ledger.EnvFault: the check did not run, and the task stays open. release gives the turn back; it is never nil.
//
// This zmina holds the turn for the whole check and the check gets no descriptor of it: a lock a check's child inherited
// would stay held by anything the check left running (a test's tmux server that outlived its test), and every later
// run would wait for it. A zmina killed while its check runs frees the turn, and the check runs on without it.
func CheckTurn(errw io.Writer, ctx context.Context, l *ledger.Ledger, plan *ledger.CheckPlan, crewPath string) (release func(), err error) {
	release = func() {}

	if !plan.Spec.Turn {
		return release, nil
	}

	// A zmina run where the turn is held already (by whoever runs it) does not wait for itself.
	if held := os.Getenv(turn.EnvTurn); held != "" && turn.Held(held) {
		return release, nil
	}

	m, err := turn.FromEnv(os.Getenv)
	if err != nil {
		return release, fmt.Errorf("%s: %w", plan.Task.ID, err)
	}

	wait, start := plan.Spec.WaitLimit(), time.Now()

	var said time.Time

	who := turn.Who{Crew: crewPath, Task: plan.Task.ID, Dir: plan.Task.Worktree, Cmd: donecheck.Line(plan.Spec.Run)}

	t, err := m.Take(ctx, who, wait, func(st turn.Status) {
		if !said.IsZero() && time.Since(said) < checkTurnSayEvery {
			return
		}

		fmt.Fprintf(errw, "zmina: %s: waiting for the machine's test turn, %d ahead, %s of %s: %s\n", plan.Task.ID, st.Ahead,
			donecheck.Span(time.Since(start).Round(time.Second)), donecheck.Span(wait), st)

		said = time.Now()
	})

	switch {
	case errors.Is(err, turn.ErrNoTurn):
		return release, l.NoTurn(plan, time.Since(start), err.Error())
	case ctx.Err() != nil:
		return release, fmt.Errorf("%s: %w: it was stopped while it waited for the machine's test turn, before it ran: the task "+
			"is not closed; run it again", plan.Task.ID, ledger.ErrCheckInterrupted)
	case err != nil:
		return release, fmt.Errorf("%s: the machine's test turn: %w", plan.Task.ID, err)
	}

	if !said.IsZero() {
		fmt.Fprintf(errw, "zmina: %s: got the machine's test turn after %s\n", plan.Task.ID,
			donecheck.Span(time.Since(start).Round(time.Second)))
	}

	env := l.Env
	if env == nil {
		env = os.Environ()
	}

	l.Env = turn.Env(env, t.Path)

	return func() { _ = t.Release() }, nil
}

// AfterDrop is what a drop does to the seat a task was handed to (shift.TaskDropped): its packet that still waits is taken out,
// a seat that has it is told once. was is the task before the change, t after it; any other change does nothing. What could
// not be told is a warning: the drop stands.
func AfterDrop(errw io.Writer, s *shift.Shift, was, t task.Task) {
	told, err := s.TaskDropped(was, t)
	if err != nil {
		fmt.Fprintln(errw, "zmina: warning:", err)
	}

	if told != "" {
		fmt.Fprintf(errw, "zmina: %s is told %s is dropped, to stop work on it\n", told, t.ID)
	}
}

// AfterMove is what giving a task to another role does to the seat that has it (shift.TaskMoved): it is told to stop. A busy
// seat reads that only when it can, so whoever moved the task is told that two may work on it until then.
func AfterMove(errw io.Writer, s *shift.Shift, was, t task.Task, crewArgs string) {
	told, err := s.TaskMoved(was, t)
	if err != nil {
		fmt.Fprintln(errw, "zmina: warning:", err)
	}

	if told == "" {
		return
	}

	s.DeliverTo(told)

	where := ""
	if t.Worktree != "" {
		where = " in the same worktree"
	}

	fmt.Fprintf(errw, "zmina: %s is still up on %s and is told to stop; until it reads that, both may work%s: zmina%s down %s ends it now\n",
		told, t.ID, where, crewArgs, txt.QuoteArg(told))
}
