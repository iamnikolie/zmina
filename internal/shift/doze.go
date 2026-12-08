package shift

import (
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
)

// A dispatcher with sleep_idle_minutes sleeps: once it has sat idle that long with nothing waiting for it, the ticker
// puts it down, and it starts it again (keep: always, its resume policy) the beat something waits for it that its batch
// window does not hold. So a quiet crew's dispatcher takes no turn and holds no session, and what zmina does itself (routes,
// reviews, the works) needs none.

// dispatcherSleeps reports whether the crew's dispatcher sleeps when idle (sleep_idle_minutes on its entry).
func (s *Shift) dispatcherSleeps() bool {
	if s.Crew == nil {
		return false
	}

	r, ok := s.Crew.Roles[s.Crew.Dispatcher]

	return ok && r != nil && r.SleepAfter() > 0
}

// dispatcherWanted says why a sleeping dispatcher is woken: a line, signal or note waits for it and its batch window does
// not hold them, or it holds an active task. Empty: it sleeps on.
func (s *Shift) dispatcherWanted(now time.Time) string {
	d := s.Crew.Dispatcher

	if s.Tasks != nil {
		for _, t := range s.Tasks.Active() {
			if t.Role == d {
				return "holds " + t.ID
			}
		}
	}

	rs := s.State.Roles[d]

	waiting := len(s.State.Signals) + len(s.State.Notes)
	if rs != nil {
		waiting += len(rs.Inbox)
	}

	if waiting == 0 || !s.dispatchBatchUntil(now).IsZero() {
		return ""
	}

	return "something waits for it"
}

// doze puts the dispatcher to sleep when it dozes, is up and booted, has sat idle its sleep_idle_minutes, nothing waits for
// it, it holds no task, its input line is empty and no terminal is attached. It returns a line for the log.
func (s *Shift) doze(name string, r *crew.Role, now time.Time) string {
	if name != s.Crew.Dispatcher || r.SleepAfter() <= 0 {
		return ""
	}

	rs := s.State.Role(name)
	if !rs.Up || !rs.RestartAsked.IsZero() || !rs.Downing.IsZero() || !rs.Releasing.IsZero() || !s.ready(name, now) ||
		!s.landed(name, now) {
		return ""
	}

	if len(rs.Inbox)+len(s.State.Signals)+len(s.State.Notes) > 0 || s.dispatcherWanted(now) != "" {
		return ""
	}

	sess := s.session(name)
	if sess == nil || now.Sub(sess.StatusSince()) < r.SleepAfter() {
		return ""
	}

	draft, _, ok, err := s.Tmux.Input(name)
	if err != nil || !ok || draft != "" {
		return ""
	}

	if attached, err := s.Tmux.Attached(name); err != nil || attached {
		return ""
	}

	if _, err := s.BeginDown(name, DownOptions{Force: true}); err != nil {
		return name + ": sleep: " + err.Error()
	}

	// Not held: the ticker starts it again when something waits (wantedUp).
	rs.Held = false
	s.Released = append(s.Released, name)
	rs.Pending = &PendingDown{Kind: pendingRelease, Claim: rs.Downing}

	line := "the dispatcher sleeps after " + idleFor(now.Sub(sess.StatusSince())) + " idle; a line for it wakes it"
	s.log(name, "dispatcher-sleep", "", line)

	return line
}
