package shift

import (
	"strconv"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
)

// instanced reports whether the crew file gives the role of name (an instance's base) the instances: key.
func (s *Shift) instanced(name string) bool {
	base, _, _ := SplitInstance(name)
	r, ok := s.Crew.Roles[base]

	return ok && r.Instances > 0
}

// Spent is every seat of a role with instances: that is up, holds no active task and has closed one since it started, by
// name, with the newest such task. Its conversation is a past task's, so the beat puts it down (downSpent) and the routes
// never give it work: the next task goes to a fresh instance. Nil for a crew with no such role up.
func (s *Shift) Spent() map[string]string {
	if s.Tasks == nil {
		return nil
	}

	since := map[string]time.Time{}

	for name, rs := range s.State.Roles {
		if rs.Up && !rs.Started.IsZero() && s.instanced(name) {
			since[name] = rs.Started
		}
	}

	if len(since) == 0 {
		return nil
	}

	all, err := s.Tasks.All()
	if err != nil {
		return nil
	}

	held := map[string]bool{}
	closed := map[string]string{}
	at := map[string]time.Time{}

	for _, t := range all {
		started, ok := since[t.Role]
		if !ok {
			continue
		}

		if t.State.Active() {
			held[t.Role] = true

			continue
		}

		end := t.Updated
		if t.Closed != nil {
			end = t.Closed.At
		}

		if !end.Before(started) && !end.Before(at[t.Role]) {
			closed[t.Role], at[t.Role] = t.ID, end
		}
	}

	out := map[string]string{}

	for name, id := range closed {
		if !held[name] {
			out[name] = id
		}
	}

	return out
}

// downSpent puts down a spent seat (Spent: id is the task it closed) once it sits at its empty input line with nothing queued
// for it and no terminal attached, with no idle wait: its next task goes to a fresh instance, never into this conversation.
// The down is zmina's own, so the seat is not held: a task given to it later starts it again. It returns a line for the log.
func (s *Shift) downSpent(name string, r *crew.Role, id string, now time.Time) string {
	rs := s.State.Role(name)

	if id == "" || r.Instances == 0 || !rs.Up || len(rs.Inbox) > 0 || !rs.RestartAsked.IsZero() || !rs.Downing.IsZero() ||
		!rs.Releasing.IsZero() || !s.ready(name, now) || !s.landed(name, now) {
		return ""
	}

	if draft, _, ok, err := s.Tmux.Input(name); err != nil || !ok || draft != "" {
		return ""
	}

	if attached, err := s.Tmux.Attached(name); err != nil || attached {
		return ""
	}

	if _, err := s.BeginDown(name, DownOptions{}); err != nil {
		return name + ": down after " + id + ": " + err.Error()
	}

	rs.Held = false
	s.Released = append(s.Released, name)
	rs.Pending = &PendingDown{Kind: pendingRelease, Claim: rs.Downing}

	why := "down after " + id + ": its next task goes to a fresh instance (instances: " + strconv.Itoa(r.Instances) + ")"
	s.log(name, "instance-down", id, why)

	return name + ": " + why
}

// keepsInstance reports whether an instance that ended keeps its state: one of a role with instances: that still holds an
// active task, so that the beat starts it again on it (wantedUp) and zmina ls shows it down holding it. Any other instance
// is forgotten once down.
func (s *Shift) keepsInstance(name string) bool {
	if s.Tasks == nil || !s.instanced(name) {
		return false
	}

	for _, t := range s.Tasks.Active() {
		if t.Role == name {
			return true
		}
	}

	return false
}
