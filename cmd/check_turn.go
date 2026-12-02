package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/turn"
)

// checkTurnSayEvery is how often closing a task says again that its check still waits for the machine's turn.
var checkTurnSayEvery = 5 * time.Minute

// checkTurn takes the machine's test turn for a check that asks for it (done_check turn: true) before the check runs, in
// order of arrival, for up to its wait; the check's own timeout starts after it. The turn is passed down to the check in
// ZMINA_TEST_TURN (l.Env), so a make test or make verify inside it does not wait for itself. A wait that runs out is an
// *ledger.EnvFault: the check did not run, and the task stays open. release gives the turn back; it is never nil.
//
// This zmina holds the turn for the whole check and the check gets no descriptor of it: a lock a check's child inherited
// would stay held by anything the check left running (a test's tmux server that outlived its test), and every later
// run would wait for it. A zmina killed while its check runs frees the turn, and the check runs on without it.
func (a *app) checkTurn(ctx context.Context, l *ledger.Ledger, plan *ledger.CheckPlan, crewPath string) (release func(), err error) {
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

		fmt.Fprintf(a.err, "zmina: %s: waiting for the machine's test turn, %d ahead, %s of %s: %s\n", plan.Task.ID, st.Ahead,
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
		fmt.Fprintf(a.err, "zmina: %s: got the machine's test turn after %s\n", plan.Task.ID,
			donecheck.Span(time.Since(start).Round(time.Second)))
	}

	env := l.Env
	if env == nil {
		env = os.Environ()
	}

	l.Env = turn.Env(env, t.Path)

	return func() { _ = t.Release() }, nil
}

// checkTurnWords is what task show says of a check of task id in the crew at crewPath that waits for the machine's turn
// or holds it; empty when it does neither.
func checkTurnWords(crewPath, id string) string {
	m, err := turn.FromEnv(os.Getenv)
	if err != nil {
		return ""
	}

	st := m.Look()

	for _, h := range st.Held {
		if h.Who != nil && h.Who.Crew == crewPath && h.Who.Task == id {
			return fmt.Sprintf("check: running since %s, in the machine's test turn (slot %d)",
				h.Who.Since.Local().Format(time.TimeOnly), h.Slot)
		}
	}

	for i, w := range st.Waiting {
		if w.Crew == crewPath && w.Task == id {
			return fmt.Sprintf("check: waiting for the machine's test turn since %s, %d ahead: %s",
				w.Since.Local().Format(time.TimeOnly), len(st.Held)+i, st)
		}
	}

	return ""
}

// checkTurnDoctor says, for a crew whose done check takes the machine's test turn, who holds it and who waits.
func checkTurnDoctor(c *crew.Crew, add func(name, level, format string, args ...any)) {
	if c.DoneCheck == nil || !c.DoneCheck.Turn {
		return
	}

	m, err := turn.FromEnv(os.Getenv)
	if err != nil {
		add("test turn", "warn", "%v", err)

		return
	}

	st := m.Look()

	var mine int

	for _, w := range st.Waiting {
		if w.Crew == c.Path {
			mine++
		}
	}

	add("test turn", "ok", "%d slot(s) at %s.<n>, %s; %d of this crew's checks waiting, each for %s at most", m.Slots,
		m.Prefix, st, mine, donecheck.Span(c.DoneCheck.WaitLimit()))
}
