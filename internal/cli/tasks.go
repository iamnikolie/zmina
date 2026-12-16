package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/turn"
)

// PollClock is the time a command that waits tells and spends: the real one when nil, a fake in the tests.
type PollClock struct {
	NowFunc   func() time.Time
	SleepFunc func(time.Duration)
}

// Now is the clock's time.
func (c *PollClock) Now() time.Time {
	if c == nil || c.NowFunc == nil {
		return time.Now()
	}

	return c.NowFunc()
}

// Sleep waits d on the clock.
func (c *PollClock) Sleep(d time.Duration) {
	if c == nil || c.SleepFunc == nil {
		time.Sleep(d)

		return
	}

	c.SleepFunc(d)
}

// Wait waits d on the clock, or until ctx is done: the fake clock of a test spends no time, and answers ctx.Err() after.
func (c *PollClock) Wait(ctx context.Context, d time.Duration) error {
	if c != nil && c.SleepFunc != nil {
		c.SleepFunc(d)

		return ctx.Err()
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// CheckTurnSayEvery is how often closing a task says again that its check still waits for the machine's turn.
var CheckTurnSayEvery = 5 * time.Minute

// CheckTurn takes the machine's test turn for a check that asks for it (done_check turn: true) before the check runs, in
// order of arrival, for up to its wait; the check's own timeout starts after it. The turn is passed down to the check in
// ZMINA_TEST_TURN (l.Env), so a make test or make verify inside it does not wait for itself. A wait that runs out is an
// *ledger.EnvFault: the check did not run, and the task stays open. release gives the turn back; it is never nil.
//
// This zmina holds the turn for the whole check and the check gets no descriptor of it: a lock a check's child inherited
// would stay held by anything the check left running (a test's tmux server that outlived its test), and every later
// run would wait for it. A zmina killed while its check runs frees the turn, and the check runs on without it.
func (a *App) CheckTurn(ctx context.Context, l *ledger.Ledger, plan *ledger.CheckPlan, crewPath string) (release func(), err error) {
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
		if !said.IsZero() && time.Since(said) < CheckTurnSayEvery {
			return
		}

		fmt.Fprintf(a.Err, "zmina: %s: waiting for the machine's test turn, %d ahead, %s of %s: %s\n", plan.Task.ID, st.Ahead,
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
		fmt.Fprintf(a.Err, "zmina: %s: got the machine's test turn after %s\n", plan.Task.ID,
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
func (a *App) AfterDrop(s *shift.Shift, was, t task.Task) {
	told, err := s.TaskDropped(was, t)
	if err != nil {
		fmt.Fprintln(a.Err, "zmina: warning:", err)
	}

	if told != "" {
		fmt.Fprintf(a.Err, "zmina: %s is told %s is dropped, to stop work on it\n", told, t.ID)
	}
}

// TaskWaitSync is how long a wait on a task of another node (zmina task wait) leaves between two rounds of the mesh
// with that node (App.SyncNode); a variable so a test makes it short.
var TaskWaitSync = 15 * time.Second
