// Package delivery checks a handoff, waits for the test turn and reports task closure.
package delivery

import (
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/spf13/cobra"
)

// ExitLate is the exit code of a report a session made on a task after it was handed to another: a result or checkpoint is
// kept as a revision, a close or a change is refused, and in neither the task changed.
const ExitLate = 5

// HandoffFlag adds --handoff to a command that reports on a task.
func HandoffFlag(c *cobra.Command, into *string) {
	c.Flags().StringVar(into, "handoff", "", "the packet id of the hand-out you report for (the id on the line you were handed): "+
		"for a role whose session zmina cannot tell from the one the task was handed to")
}

// Caller is who runs this command and what it can show of the hand-out it reports for: the role it runs as, its
// conversation, the packet --handoff names, and the role's live one, asked when the delivery cannot say. work says the command
// reports or ends the work as the worker does (a result, a checkpoint, a close, a park).
func Caller(s *shift.Shift, handoff string, work bool) *ledger.Caller {
	return &ledger.Caller{By: s.By, Session: cli.CallerSession(s, s.By), Handoff: strings.TrimSpace(handoff), Live: s.LiveSession, Work: work}
}

// HoldDelivery says where the caller of this command stands against the hand-out of task t. A session of the task's role that is the
// role's live one holds it by definition, also when the conversation changed under the running role since the line was
// submitted (its own /clear, a /resume in its pane): the delivery is moved to it, one `rebound` event and nobody told, and the
// task it returns is the one to write on from.
func HoldDelivery(a *cli.App, s *shift.Shift, t task.Task, handoff string, work bool) (task.Task, ledger.Standing, error) {
	st := a.Ledger(s).Current(t, *Caller(s, handoff, work))
	if !st.Rebind {
		return t, st, nil
	}

	t, err := s.RebindDelivery(t, cli.CallerSession(s, s.By))

	return t, st, err
}

// LateReport keeps a late report of this command on task t, tells of it (shift.RecordLate) and ends the command with exitLate.
// what is what it did (result, checkpoint, done, drop, park, set) and revision the record it saved, when it saved one. The
// error is partial: the state, which holds the note to the dispatcher, is saved.
func LateReport(s *shift.Shift, t task.Task, what, revision string, st ledger.Standing) error {
	_, err := s.RecordLate(t, task.Late{What: what, Revision: revision, By: s.By, Session: cli.CallerSession(s, s.By), Gen: st.Gen, Other: st.Other})
	if err != nil {
		return err
	}

	return shift.Partial(&cli.ExitError{Code: ExitLate, Msg: LateMessage(t.ID, what, revision, st)})
}

// LateMessage is what the late caller is told: why it is late, which hand-out is current and for whom, what became of what it
// did, and what to do.
func LateMessage(id, what, revision string, st ledger.Standing) string {
	msg := st.Err(id).Error()

	if revision == "" {
		msg += fmt.Sprintf("; task %s refused, the task is unchanged", what)
	} else {
		msg += fmt.Sprintf("; kept as %s revision %s, not the task's %s, and the task is unchanged", what, record.Short(nil, revision), what)
	}

	if st.Next != "" {
		msg += "; " + st.Next
	}

	return msg
}
