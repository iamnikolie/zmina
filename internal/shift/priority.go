package shift

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/task"
)

// The priority rule on held starts (see Rules in the skill reference): when the host was short of memory, every crew of the machine held its
// seat starts; the first beat memory is enough again, a crew whose rule says another crew holding a start goes first (the owner's
// rank:, then the older waiting task) lets it: it starts nothing that beat and keeps saying it holds a start, so the crew ahead
// starts first and the host's memory is read again before the next. In shadow the rule is judged and logged and starts go as
// without it. Nothing of it is a field of the state: the wait is a key of RecordNotified, as the memory shortage is.

const (
	// priorityWaitPrefix keys a row of beats this crew let other crews' starts go first, by when the row began.
	priorityWaitPrefix = "priority-wait/"
	// priorityFresh is how lately a crew's ticker must have beaten for its held start to count: a crew whose ticker stood still
	// holds nothing back.
	priorityFresh = 3 * time.Minute
)

// Priority is the priority rule as the beat runs it on a held seat start; the command layer sets it. Nil: the kind is off.
type Priority struct {
	// Mode is how the kind acts now: shadow (the rule is judged and logged, starts go as without it) or on (a yes makes this
	// crew wait). The command layer reads it from the crew file; off runs nothing.
	Mode crew.RuleMode
	// Crew is this crew's name as the other crews of the machine are named.
	Crew string
	// Others reads the other crews of this machine that hold a seat start now (HoldsStart), with their rank and oldest waiting
	// task, and names those it could not read ("name: why"). It runs only on a beat the rule is judged, under this crew's lock and
	// none of theirs.
	Others func(now time.Time) (held []rule.PriorityCrew, unread []string)
}

// priorityBeat is what one beat knows of the rule: whether the crew came into it holding its starts for memory, when its row of
// waits began (zero: none), and the verdict once judged.
type priorityBeat struct {
	wasLow  bool
	since   time.Time
	judged  bool
	said    bool
	verdict rule.Verdict
	self    rule.PriorityCrew
}

// priorityRearm is the start of every beat, before memoryRearm: it reads whether the crew held its starts for memory, and the row
// of waits the rule kept, which the beat writes again only if it waits again.
func (s *Shift) priorityRearm() {
	s.priority = priorityBeat{wasLow: s.State.RecordNotified[memoryLowKey]}

	for key := range s.State.RecordNotified {
		if rest, ok := strings.CutPrefix(key, priorityWaitPrefix); ok {
			if at, err := strconv.ParseInt(rest, 10, 64); err == nil {
				s.priority.since = time.Unix(at, 0)
			}

			delete(s.State.RecordNotified, key)
		}
	}
}

// priorityHeld reports whether the beat starts the seat name not, for the priority rule giving the next start to another crew,
// with the notes for the dispatcher. It is asked only once memory is enough (memoryHeld said no), and judges only on a beat the
// crew came into holding its starts for memory, or waiting by the rule already: any other start goes as without it.
func (s *Shift) priorityHeld(name string, now time.Time) (bool, []string) {
	p := s.Priority
	if p == nil || p.Mode != crew.RuleShadow && p.Mode != crew.RuleOn || !s.priority.wasLow && s.priority.since.IsZero() {
		return false, nil
	}

	b := &s.priority
	if !b.judged {
		b.judged = true
		b.self = rule.PriorityCrew{Crew: p.Crew, Rank: int(s.Crew.Rank)}
		b.self.Task, b.self.Since = s.priorityWaiting()

		f := rule.PriorityFacts{Self: b.self, Now: now}
		if !b.since.IsZero() {
			f.Waited = now.Sub(b.since)
		}

		if p.Others != nil {
			f.Others, f.Unread = p.Others(now)
		}

		b.verdict = rule.Priority(f)
	}

	if b.verdict.Answer != rule.Yes {
		return false, nil
	}

	ahead := priorityAhead(b.verdict)

	if p.Mode != crew.RuleOn {
		if !b.said {
			b.said = true
			s.log(name, "rule-shadow", b.self.Task, fmt.Sprintf("%s said yes, in shadow: %s would wait, %s; started as without the rule",
				b.verdict.By(), name, ahead))
		}

		return false, nil
	}

	first := b.since.IsZero()
	if first {
		b.since = now
	}

	if s.State.RecordNotified == nil {
		s.State.RecordNotified = map[string]bool{}
	}

	s.State.RecordNotified[priorityWaitPrefix+strconv.FormatInt(b.since.Unix(), 10)] = true

	if !first || b.said {
		return true, nil
	}

	b.said = true
	note := fmt.Sprintf("%s: not started yet, %s lets another crew start first: %s; started once it has, or in %s at most", name,
		b.verdict.By(), ahead, span(rule.PriorityWaitMax))
	s.log(name, "start-held", b.self.Task, note)

	return true, []string{note}
}

// priorityAhead is the verdict's ahead fact as it got it.
func priorityAhead(v rule.Verdict) string {
	for _, f := range v.Facts {
		if f.Name == "ahead" {
			return f.Got
		}
	}

	return ""
}

// priorityWaiting is this crew's oldest waiting task (WaitingTask).
func (s *Shift) priorityWaiting() (string, time.Time) {
	if s.Tasks == nil {
		return "", time.Time{}
	}

	return WaitingTask(s.Tasks.Active(), s.State)
}

// WaitingTask is a crew's oldest task waiting for a seat start: open, held by a role that is not up, waiting since its creation or
// its last state change, whichever is later (the queue's wait); "" and zero when none waits. Of two that began to wait at once, the
// lower id.
func WaitingTask(tasks []task.Task, st *State) (id string, since time.Time) {
	for _, t := range tasks {
		if t.State != task.Open || t.Role == "" {
			continue
		}

		if rs, ok := st.Roles[t.Role]; ok && rs.Up {
			continue
		}

		at := t.Created
		if t.StateAt.After(at) {
			at = t.StateAt
		}

		if id == "" || at.Before(since) || at.Equal(since) && t.ID < id {
			id, since = t.ID, at
		}
	}

	return id, since
}

// HoldsStart reports whether a crew's state, read by another crew's ticker, says it holds a seat start now: its ticker beat within
// priorityFresh of now and is not stopped, and it holds its starts for the host's memory or waits by the priority rule.
func (st *State) HoldsStart(now time.Time) bool {
	if st.LastTick.IsZero() || now.Sub(st.LastTick) > priorityFresh || !st.Stopped.IsZero() {
		return false
	}

	if st.RecordNotified[memoryLowKey] {
		return true
	}

	for key := range st.RecordNotified {
		if strings.HasPrefix(key, priorityWaitPrefix) {
			return true
		}
	}

	return false
}
