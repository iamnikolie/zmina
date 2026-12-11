package shift

import (
	"fmt"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/task"
)

// ReleaseWaiters opens again every task waiting on a task that is closed (waiting, on: T-<n>, done or dropped): the wait is
// over, so the task is open again, its seat is queued a line that names the closed task and the one to go on with (it goes
// when the seat is idle), and the dispatcher hears of it (a worker's lead, for a worker's task). The ticker runs it every
// beat, and a command that closes a task runs it at once. A task waiting on a role, a person or the pace is left alone.
func (s *Shift) ReleaseWaiters() {
	if s.Tasks == nil {
		return
	}

	all, err := s.Tasks.All()
	if err != nil {
		if s.Warn != nil {
			s.Warn(err)
		}

		return
	}

	closed := map[string]task.Task{}

	for _, t := range all {
		if !t.State.Active() {
			closed[t.ID] = t
		}
	}

	for _, t := range all {
		if t.State != task.Waiting || !task.ValidID(t.On) {
			continue
		}

		on, ok := closed[t.On]
		if !ok {
			continue
		}

		s.releaseWaiter(t, on)
	}
}

// releaseWaiter opens t, which waited on the closed task on, and tells its seat and the dispatcher.
func (s *Shift) releaseWaiter(t, on task.Task) {
	marker := "execution-wait/" + t.ID
	if _, err := s.ExecutionReview(t); err != nil {
		if s.State.MessageStages[marker][on.ID].IsZero() {
			text := fmt.Sprintf("[zmina] %s closed. Keep %s waiting until you review its execution with zmina execution resume %s", on.ID, t.ID, t.ID)
			if qerr := s.QueueFrom(t.Role, text, Facts{From: "zmina", Task: t.ID}); qerr == nil {
				s.MessageStage(marker, on.ID)
				s.log(t.Role, "execution-held", t.ID, "dependency "+on.ID+" closed")
			} else if s.Warn != nil {
				s.Warn(qerr)
			}
		}
		return
	}
	s.ForgetMessage(marker)
	t.State, t.On, t.Updated = task.Open, "", s.Now()
	if err := s.Tasks.Put(t); err != nil {
		if s.Warn != nil {
			s.Warn(err)
		}

		return
	}

	s.log(t.Role, "task", t.ID, fmt.Sprintf("open, %s it waited on is %s", on.ID, on.State))

	if _, err := s.QueueTrackedFrom(t.Role, ResumeLine(t, on), Facts{From: "zmina", Task: t.ID}); err != nil && s.Warn != nil {
		s.Warn(fmt.Errorf("%s was not told %s is open again: %w", t.Role, t.ID, err))
	}

	if t.Role == s.Crew.Dispatcher {
		return
	}

	text := fmt.Sprintf("%s is open again: %s it waited on is %s; %s is told to go on with it", t.ID, on.ID, on.State, t.Role)
	if lead := s.LeadOf(t.Role); lead != "" {
		if err := s.tellLead(lead, "zmina", t.ID, text); err != nil && s.Warn != nil {
			s.Warn(err)
		}

		return
	}

	if _, err := s.Note("zmina", text, false); err != nil && s.Warn != nil {
		s.Warn(err)
	}
}

// ResumeLine is the line that tells the seat holding t that the task t waited on is closed and t is its to go on with.
func ResumeLine(t, on task.Task) string {
	return "[zmina] " + on.ID + " is " + string(on.State) + ", so " + t.ID + " waits on nothing now and is open again: go on " +
		"with it (zmina task show " + t.ID + " for its latest note), and close it when its criteria hold."
}

// idleHolding notes a seat idle past idle_task_minutes while it holds an open task that waits on nothing, once per idle
// stretch: work that stalls with no one at it. Not for the dispatcher, a seat with lines queued for it (they are about to
// reach it), one that was told to go on and is watched for it (stalled), or one the ticker releases on its own.
func (s *Shift) idleHolding(name string, r *crew.Role, now time.Time, held []string) string {
	rs := s.State.Role(name)
	if name == s.Crew.Dispatcher || len(held) == 0 || len(rs.Inbox) > 0 || rs.GoOn != nil || s.releases(r) ||
		s.Crew.IdleTaskMinutes <= 0 {
		return ""
	}

	sess := s.session(name)
	if sess == nil || sess.Status != "idle" || rs.IdleAt == sess.StatusUpdatedAt {
		return ""
	}

	idle := now.Sub(sess.StatusSince())
	if idle < time.Duration(s.Crew.IdleTaskMinutes)*time.Minute {
		return ""
	}

	open, err := s.openHeld(name)
	if err != nil || len(open) == 0 {
		return ""
	}

	rs.IdleAt = sess.StatusUpdatedAt
	note := fmt.Sprintf("%s: idle for %d min, holds %s%s", name, int(idle.Minutes()), strings.Join(open, ", "), idleHoldingTail)
	s.log(name, "idle-holding", strings.Join(open, ","), note)

	return note
}

// idleHoldingTail ends the note of idleHolding: it tells that note from idle's, which also starts "idle for" (noticeMeta).
const idleHoldingTail = " open, waiting on nothing"
