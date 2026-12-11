package shift

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/task"
)

// NotifyRecords reconciles immutable revisions into the durable dispatcher queue, and a worker's into its lead's. A queue that
// refuses a line (full) holds back the rest of what goes to it this pass, in order, for the next; what goes elsewhere goes on.
// A lead's refusal is told to the dispatcher once per result, so that a worker team's full queue is seen.
func (s *Shift) NotifyRecords() {
	// Only the names are read for all of them: a revision already told costs nothing, and the files are opened, checked and
	// their task read only for what is new. The ledger keeps every result the crew ever saved; reading them all each beat
	// held the state lock for seconds on a busy machine.
	listed, err := record.Listed(s.Crew.StateDir(), "result")
	if err != nil {
		if s.Warn != nil {
			s.Warn(err)
		}
	}
	if s.State.RecordNotified == nil {
		s.State.RecordNotified = map[string]bool{}
	}
	ids := make([]string, 0, len(listed))
	for id := range listed {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	// blocked is the queues that refused a line this pass, by recipient ("" the dispatcher): later lines to them wait, unmarked.
	blocked := map[string]bool{}
	for _, id := range ids {
		var fresh []string
		for _, rev := range listed[id] {
			if !s.State.RecordNotified["result/"+id+"/"+rev] {
				fresh = append(fresh, rev)
			}
		}
		if len(fresh) == 0 {
			continue
		}
		// The short form stays apart from every revision task result <id> --revision looks among.
		srcs := []string{id}
		line := resultTold
		if t, err := s.Tasks.Get(id); err == nil {
			srcs = t.RecordSources("result")
			line = s.resultLine(t)
		}
		revs := record.Revisions(s.Crew.StateDir(), "result", srcs)
		for _, rev := range fresh {
			key := "result/" + id + "/" + rev
			if line == resultSilent {
				s.State.RecordNotified[key] = true
				continue
			}
			d, err := record.Load(s.Crew.StateDir(), "result", id, rev)
			if err != nil {
				if s.Warn != nil {
					s.Warn(fmt.Errorf("result %s of %s: %w", record.Short(revs, rev), id, err))
				}
				continue
			}
			// Held for the close, but not for ever: a worker that never closes is heard of in the end.
			if line == resultHeld && s.Now().Sub(d.At) < resultHoldMax {
				continue
			}
			text := id + resultReady
			if g := resultGist(d); g != "" {
				text += ": " + g
			}
			// The revision is in the notice itself: it is what the queue keeps and what tells two results of one
			// task apart when their gists are the same, and the command opens that one, not the latest.
			text += " (zmina task result " + id + " --revision " + record.Short(revs, rev) + ")"
			lead := s.LeadOf(d.Role)
			if blocked[lead] {
				continue
			}
			// A worker's result goes to its lead, who accepts it or sends it back: a line it acks.
			if lead != "" {
				if err := s.tellLead(lead, d.Role, id, text); err != nil {
					blocked[lead] = true
					s.leadRefused(lead, key, id, err)

					continue
				}

				s.State.RecordNotified[key] = true

				continue
			}
			// An info line: it asks for nothing. It is made whatever the role wrote of the task itself: a line of
			// its own that names the task need not be about the result.
			if _, _, err := s.note(d.Role, text, false, true); err != nil {
				blocked[lead] = true

				continue
			}
			s.State.RecordNotified[key] = true
		}
	}
}

// leadRefused tells the dispatcher, once for the result key, that lead's queue refused the line of task id's result: it waits
// there, and goes when the queue takes it. A dispatcher that cannot be told is warned of.
func (s *Shift) leadRefused(lead, key, id string, why error) {
	text := fmt.Sprintf("%s's queue did not take the line of %s's result (%v): it waits, and goes to %s when the queue takes it",
		lead, id, why, lead)
	if _, err := s.NoteOnce("lead-refused/"+key, "zmina", text, true); err != nil && s.Warn != nil {
		s.Warn(err)
	}
}

// How the dispatcher hears of the results of a task (resultLine).
type resultKind int

const (
	// resultTold: as always, a line for each result.
	resultTold resultKind = iota
	// resultHeld: none yet; the task's close tells of its outcome, or the line goes when the result is resultHoldMax old.
	resultHeld
	// resultSilent: none at all; the loop's own lines tell the outcome.
	resultSilent
)

// resultHoldMax is how long a result's line waits for the task's close when auto_review holds it.
const resultHoldMax = 30 * time.Minute

// reviewApplies reports whether the crew's auto_review reviews t when a role closes it: the key is on (with a review rule to
// pick the reviewer), and t has a worktree, is no review itself and is no worker's (its lead is its reviewer).
func (s *Shift) reviewApplies(t task.Task) bool {
	return s.Crew.AutoReviewRounds() > 0 && t.Worktree != "" && t.Review == nil && s.Crew.LeadOf(t.Role) == ""
}

// resultLine is how the dispatcher hears of the results of t. With the crew file's auto_review on, a task with a worktree
// that is being worked on (open: one waiting on the owner's answer is told) is held: the review of it comes next, and the line
// waits for the close. A review task, a verify task, and a task closed with its review due, are never told (the loop tells how the review
// went, see NoteOnce); any other is told as always, a task closed by hand included. With the key off none of it applies, a
// review task still on the ledger included.
func (s *Shift) resultLine(t task.Task) resultKind {
	if s.Crew.AutoReviewRounds() == 0 {
		return resultTold
	}

	switch {
	case t.Review != nil, t.Verify != nil, t.Closed != nil && t.Closed.Review != nil:
		return resultSilent
	case t.State == task.Open && s.reviewApplies(t):
		return resultHeld
	}

	return resultTold
}

// NoteOnce is Note, or NoteQuiet, told once for each key (RecordNotified); it reports whether this call queued it. A line the
// queue refuses is tried again by the next call.
func (s *Shift) NoteOnce(key, from, text string, quiet bool) (bool, error) {
	if s.State.RecordNotified[key] {
		return false, nil
	}

	var err error

	if quiet {
		_, err = s.NoteQuiet(from, text)
	} else {
		_, err = s.Note(from, text, false)
	}

	if err != nil {
		return false, err
	}

	s.MarkNoted(key)

	return true, nil
}

// closedKey is the key a task's closure is noted under (NotifyClosed): one for each closing.
func closedKey(t task.Task) string {
	return "closed/" + t.ID + "/" + t.Closed.At.UTC().Format(time.RFC3339Nano)
}

// MarkClosedNoted records that t's closure needs no line of NotifyClosed: whoever closed it told the dispatcher of it in a
// line of its own. A task not closed is left alone.
func (s *Shift) MarkClosedNoted(t task.Task) {
	if t.Closed != nil && !t.State.Active() {
		s.MarkNoted(closedKey(t))
	}
}

// MarkNoted records that the line for key needs no telling: what it is about was dealt with another way (NoteOnce).
func (s *Shift) MarkNoted(key string) {
	if s.State.RecordNotified == nil {
		s.State.RecordNotified = map[string]bool{}
	}

	s.State.RecordNotified[key] = true
}

// resultGist is a result's first sentence for its notice: the summary section (the first section when the shape has
// none), one line, at most 120 characters. The whole result stays one command away.
func resultGist(d record.Document) string {
	if len(d.Shape.Sections) == 0 {
		return ""
	}

	name := d.Shape.Sections[0].Name
	for _, sec := range d.Shape.Sections {
		if sec.Name == "summary" {
			name = sec.Name
		}
	}

	g := strings.Join(strings.Fields(d.Values[name]), " ")
	if i := strings.Index(g, ". "); i > 0 {
		g = g[:i+1]
	}

	if r := []rune(g); len(r) > 120 {
		g = string(r[:119]) + "…"
	}

	return g
}

// NotifyClosed reconciles the tasks a role other than the dispatcher closed into the durable dispatcher queue: one
// signal each closure, with its note (`T-1 done: <note>`), unless a result of the same assignment tells it already
// (a result saved since the task's packet was accepted, or since it was made). A closure is noted once
// (RecordNotified "closed/<id>/<time>"); one the queue refuses is tried again the next beat. Tasks closed by the
// owner's hand, by the dispatcher, or by a zmina that did not keep who closed them are left alone.
func (s *Shift) NotifyClosed() {
	if s.Tasks == nil {
		return
	}

	tasks, err := s.Tasks.All()
	if err != nil {
		if s.Warn != nil {
			s.Warn(err)
		}

		return
	}

	for _, t := range tasks {
		c := t.Closed
		if c == nil || t.State.Active() || c.By == "" || c.By == "hand" || c.By == s.Crew.Dispatcher {
			continue
		}

		key := closedKey(t)
		if s.State.RecordNotified[key] {
			continue
		}

		if s.State.RecordNotified == nil {
			s.State.RecordNotified = map[string]bool{}
		}

		// An uneventful scheduled run is already in the ledger. Only a note or result asks for attention.
		if t.By == "schedule" && c.State == task.Done && strings.TrimSpace(c.Note) == "" {
			s.State.RecordNotified[key] = true

			continue
		}

		// A review the crew's auto_review runs, and the task it is of, have lines of the loop's own (NoteOnce): not this one. With
		// the key off a review still on the ledger closes as any task does, and its line says the verdict; so does a review of a
		// whole branch, which the loop has nothing to do with.
		taskReview := t.Review != nil && t.Review.Branch == ""
		if (taskReview || t.Verify != nil || c.Review != nil) && s.Crew.AutoReviewRounds() > 0 {
			s.State.RecordNotified[key] = true

			continue
		}

		if t.Result != nil && !t.Result.At.Before(assigned(t)) {
			s.State.RecordNotified[key] = true

			continue
		}

		text := t.ID + " " + string(c.State)
		if t.Review != nil && t.Review.Verdict != "" {
			text += " (" + t.Review.Verdict + ")"
		}
		if note := strings.Join(strings.Fields(c.Note), " "); note != "" {
			text += ": " + note
		} else {
			text += ", no note"
		}

		// A worker's task closed by its lead needs telling to no one; closed by another role, its lead is told, not the
		// dispatcher.
		if lead := s.LeadOf(t.Role); lead != "" {
			if base, _, _ := SplitInstance(c.By); base != lead {
				if err := s.tellLead(lead, c.By, t.ID, text+" (zmina task show "+t.ID+")"); err != nil {
					return
				}
			}

			s.State.RecordNotified[key] = true

			continue
		}

		if _, err := s.Note(c.By, text+" (zmina task show "+t.ID+")", false); err != nil {
			return
		}

		s.State.RecordNotified[key] = true
	}
}

// assigned is when a task's current assignment began: its packet accepted, sent or queued, else the task made.
func assigned(t task.Task) time.Time {
	if d := t.Delivery; d != nil {
		for _, at := range []time.Time{d.AcceptedAt, d.SentAt, d.QueuedAt} {
			if !at.IsZero() {
				return at
			}
		}
	}

	return t.Created
}
