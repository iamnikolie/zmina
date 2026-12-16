package shift

import (
	"crypto/rand"
	"fmt"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/task"
)

// scheduleAskBy marks the owner's todo item zmina puts up for a schedule whose runs were skipped twice in a row; its Cond
// is the schedule's key.
const scheduleAskBy = "zmina schedule"

// ScheduleKey is what a role's schedule is known by on the runs it records (task.Task.Schedule) and on the owner's todo:
// the role and the schedule as the beat reads it, its timezone with it. Never the prompt: a reworded prompt is the same
// schedule, and a role runs one schedule.
func ScheduleKey(role, spec string) string {
	return role + " " + strings.Join(strings.Fields(spec), " ")
}

// A role renamed with was: still owns its old runs.
func (s *Shift) scheduleKey(key string) string {
	name, spec, ok := strings.Cut(key, " ")
	if !ok {
		return key
	}
	return ScheduleKey(s.Crew.Canonical(name), spec)
}

// A waiting task can also wait for another task, the pace or another seat. Only a person (the owner
// by default) leaves the role available for a scheduled run.
func (s *Shift) waitsOnPerson(t task.Task) bool {
	if t.State != task.Waiting || task.ValidID(t.On) || t.On == task.PacedOn {
		return false
	}
	if !s.Crew.OnOthers(t.On) {
		// Once answered or set aside, this wait is off the owner's todo until the task changes.
		return !t.Answered.After(t.Updated) && !t.Ignored.After(t.Updated)
	}

	_, err := s.Role(t.On)
	return err != nil
}

type scheduledWork struct {
	run      task.Task
	earlier  []task.Task
	blockers []string
	waiting  bool
}

// Legacy runs have no key. When a role can also file ordinary tasks under
// the name "schedule", an unkeyed task is ambiguous and must stay open.
func (s *Shift) scheduledTask(t task.Task) bool {
	return t.By == "schedule" && (t.Schedule != "" || s.Crew.Roles[s.Crew.Canonical("schedule")] == nil)
}

// Read the beat's ledger under the state lock. A run recorded before the key was kept counts as
// the role's one schedule. Only open runs can be superseded, even for an unknown active state.
func (s *Shift) scheduleBlockers(name, key, run string) (scheduledWork, error) {
	var work scheduledWork
	if s.Tasks == nil {
		return work, nil
	}

	all, err := s.Tasks.All()
	if err != nil {
		return work, err
	}
	for _, t := range all {
		if t.By == "schedule" && t.ScheduleRun == run && run != "" {
			// Even a task moved or settled between an interrupted write and the retry
			// has consumed this run. Never overwrite the intervening decision.
			work.run = t
			continue
		}
		if t.Role != name || !t.State.Active() {
			continue
		}

		switch {
		case s.waitsOnPerson(t):
			work.waiting = true
		case t.State == task.Open && s.scheduledTask(t) && (t.Schedule == "" || s.scheduleKey(t.Schedule) == key):
			work.earlier = append(work.earlier, t)
		default:
			work.blockers = append(work.blockers, t.ID)
		}
	}
	return work, nil
}

// supersedeRuns drops the role's earlier runs, each with the note that run now superseded it; their scheduled lines that still
// wait in the role's queue are taken out, so the role does not begin on a run called off. A failed write leaves this
// run due. The next beat resumes the same run and retries the remaining drops.
func (s *Shift) supersedeRuns(name string, earlier []task.Task, run string, at time.Time) (dropped []string, err error) {
	if len(earlier) == 0 || run == "" {
		return nil, nil
	}

	note := "superseded by " + run

	for _, was := range earlier {
		t := was
		t.State, t.StateAt, t.Updated = task.Dropped, at, at
		t.On, t.Paced, t.CheckEnv, t.CheckEnvTold = "", nil, nil, nil
		t.Closed = &task.Closure{By: "schedule", At: at, State: task.Dropped, Note: note}
		if t.Delivery != nil {
			t.Closed.Gen = t.Delivery.Gen
		}

		if t.Note = note; strings.TrimSpace(was.Note) != "" {
			t.Note = strings.TrimSpace(was.Note) + " · " + note
		}

		if err := s.Tasks.Put(t); err != nil {
			return dropped, fmt.Errorf("%s not superseded: %w", t.ID, err)
		}

		if _, err := s.TaskDropped(was, t); err != nil && s.Warn != nil {
			s.Warn(err)
		}

		s.log(name, "superseded", t.ID, note)
		dropped = append(dropped, t.ID)
	}

	return dropped, nil
}

const skipPending = "pending"

// A second skip owes a look until the ask is durable. The receipt also finds a closed look
// if zmina died before saving its ID. A saved ID outlasts retention of the ask itself.
func (s *Shift) tellScheduleSkipped(name string, rs *RoleState, now time.Time) string {
	if s.Asks == nil || rs.SkipAsk != skipPending {
		return ""
	}

	all, _, err := s.Asks.Scan()
	if err != nil {
		return "not on the owner's todo: " + err.Error()
	}

	key := ScheduleKey(name, rs.NextSpec)
	for _, a := range all {
		if a.By == scheduleAskBy && s.scheduleKey(a.Cond) == key && (a.Receipt == rs.ScheduleRun || a.Open() && a.Receipt == "") {
			rs.SkipAsk = a.ID
			return ""
		}
	}

	text := fmt.Sprintf("The scheduled run of %s was skipped twice in a row. It still holds %s. "+
		"Close or park the blocking work, or confirm that the schedule should wait.", name, rs.SkipNoted)
	ask, err := s.Asks.Add(asks.Ask{Kind: asks.Check, Class: asks.Look, Title: name + ": scheduled run skipped again",
		Text: text, Role: "ticker", By: scheduleAskBy, Cond: key, Receipt: rs.ScheduleRun}, now)
	if err != nil {
		return "not on the owner's todo: " + err.Error()
	}

	rs.SkipAsk = ask.ID
	s.log(name, "schedule-skipped-told", ask.ID, text)

	return "told the owner (" + ask.ID + ")"
}

// The next run gets a new identity only when the old one enters the queue or its schedule changes.
func (s *Shift) nextScheduleRun(name string, rs *RoleState, why string, now time.Time) {
	rs.ScheduleRun = rand.Text()
	if rs.SkipNoted != "" {
		if rs.SkipClose == nil {
			rs.SkipClose = make(map[string]string)
		}
		rs.SkipClose[ScheduleKey(name, rs.NextSpec)] = why
		rs.SkipNoted, rs.SkipAsk = "", ""
		s.closeScheduleSkipped(rs, now)
	}
}

// A failed close is retried on the next beat, even before the next run. A later stretch
// may have started in the meantime, so leave the current receipt alone.
func (s *Shift) closeScheduleSkipped(rs *RoleState, now time.Time) {
	if s.Asks == nil || len(rs.SkipClose) == 0 {
		return
	}

	all, problems, err := s.Asks.Scan()
	if err != nil {
		if s.Warn != nil {
			s.Warn(err)
		}
		return
	}

	for key, why := range rs.SkipClose {
		retry := len(problems) > 0
		for _, a := range all {
			if a.By != scheduleAskBy || !a.Open() || s.scheduleKey(a.Cond) != s.scheduleKey(key) ||
				a.Receipt != "" && a.Receipt == rs.ScheduleRun {
				continue
			}
			if _, err := s.Asks.Close(a.ID, asks.Done, why, now); err != nil {
				retry = true
				if s.Warn != nil {
					s.Warn(err)
				}
			}
		}
		if !retry {
			delete(rs.SkipClose, key)
		}
	}
}
