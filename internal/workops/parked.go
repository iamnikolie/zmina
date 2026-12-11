package workops

import (
	"fmt"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/work"
)

// NoteSaved queues text for the dispatcher, from zmina, and saves the state it waits in at once, so that a mark of it as told
// written after it (in a work or a task file) never stands for a line a crash lost. A line still queued, or delivered and not
// acked yet, is not queued again: a crash after the save and before the mark tells it once. It reports whether the line is
// saved; one refused is tried again by the next beat.
func NoteSaved(s *shift.Shift, about, text string) bool {
	if !s.Noted("zmina", text) {
		if _, err := s.Note("zmina", text, false); err != nil {
			s.Log("", "work-failed", about, "line to the dispatcher not queued: "+err.Error())

			return false
		}
	}

	if s.Flush == nil {
		return true
	}

	if err := s.Flush(); err != nil {
		s.Log("", "work-failed", about, "line to the dispatcher not saved: "+err.Error())

		return false
	}

	return true
}

// SettleParked lets the works go on whose step waits on a parked item that is closed, whichever command closed it (later done,
// later drop, later take, the owner's answer on his todo): the step is dropped, the task the item was taken as is made a step
// of the same works, and the dispatcher hears which works and why, before the step is dropped. A parked step of no open work
// here is left as it was, and so is one whose item a move took to another node. items is the whole parked list, closed items
// too; drop closes a task as dropped, by zmina, with the note given. It runs under the state lock.
func SettleParked(s *shift.Shift, b *work.Book, items []later.Item, drop func(id, note string) (task.Task, error)) {
	for _, st := range later.SettledTasks(b.Tasks, items) {
		ws := openWorksOf(b, st.Task)
		if len(ws) == 0 {
			continue
		}

		taken := st.TakenAs()
		if taken != "" && !joinWorks(s, taken, ws) {
			continue
		}

		if !NoteSaved(s, st.Task.ID, settleLine(b, st, ws)) {
			continue
		}

		got, err := drop(st.Task.ID, settleNote(st))
		if err != nil {
			s.Log("", "work-failed", st.Task.ID, "parked step not dropped: "+err.Error())

			continue
		}

		// The line above told the dispatcher of this close: the close's own line would say it twice.
		s.MarkClosedNoted(got)

		for _, w := range ws {
			s.Log("", "work", w.ID, fmt.Sprintf("waits on %s no more (%s): step %s dropped", st.Item.ID, later.StateText(st.Item),
				st.Task.ID))
		}
	}
}

// openWorksOf is the open works of this book t is a step of.
func openWorksOf(b *work.Book, t task.Task) []work.Work {
	var out []work.Work

	for _, ref := range t.Works {
		r, err := work.ParseRef(ref)
		if err != nil || !r.Local(b.Node, b.Crew) {
			continue
		}

		if w, ok := b.Get(r.ID); ok && w.State.Open() && !slices.ContainsFunc(out, func(o work.Work) bool { return o.ID == w.ID }) {
			out = append(out, w)
		}
	}

	return out
}

// joinWorks makes task id a step of each of ws it is not a step of yet, and reports whether it is now (true too when the task
// is gone from the ledger: nothing to join).
func joinWorks(s *shift.Shift, id string, ws []work.Work) bool {
	t, err := s.Tasks.Get(id)
	if err != nil {
		return true
	}

	added := false

	for _, w := range ws {
		if !slices.ContainsFunc(t.Works, func(ref string) bool { return work.SameRef(ref, w.ID) }) {
			t.Works = append(t.Works, w.ID)
			added = true
		}
	}

	if !added {
		return true
	}

	t.Updated = s.Now()
	if err := s.Tasks.Put(t); err != nil {
		s.Log("", "work-failed", id, "not made a step of its parked task's works: "+err.Error())

		return false
	}

	s.Log(t.Role, "task", id, "a step of "+strings.Join(t.Works, ", ")+", as the parked task it was taken from")

	return true
}

// settleNote is the note the parked step is dropped with.
func settleNote(st later.Settled) string {
	if taken := st.TakenAs(); taken != "" {
		return fmt.Sprintf("%s it was parked as was taken as %s, which goes on with it", st.Item.ID, taken)
	}

	return fmt.Sprintf("%s it was parked as was %s", st.Item.ID, st.Item.State)
}

// settleLine is what the dispatcher hears of a settled parked step: which works waited on the item, what became of it, and,
// for a work with no other step at work, what to do. Nothing in it changes between two beats, so a line a crash left unmarked is
// known when it is tried again (shift.Noted).
func settleLine(b *work.Book, st later.Settled, ws []work.Work) string {
	names := make([]string, 0, len(ws))
	for _, w := range ws {
		names = append(names, workName(b, w))
	}

	verb := "waits"
	if len(ws) > 1 {
		verb = "wait"
	}

	line := fmt.Sprintf("%s %s on %s no more: it was %s", strings.Join(names, ", "), verb, st.Item.ID, later.StateText(st.Item))
	if note := strings.Join(strings.Fields(st.Item.Note), " "); note != "" {
		line += " (" + txt.ClipRunes(note, 120) + ")"
	}

	line += fmt.Sprintf("; its parked step %s is dropped", st.Task.ID)

	if taken := st.TakenAs(); taken != "" {
		return line + fmt.Sprintf(" and %s is the step that goes on.", taken)
	}

	var bare []string

	for _, w := range ws {
		if !hasOtherStep(b, w.ID, st.Task.ID) {
			bare = append(bare, w.ID)
		}
	}

	if len(bare) == 0 {
		return line + "; its other steps go on."
	}

	return line + fmt.Sprintf(". %s %s no step at work now: give it one (zmina task new <role> --work %s \"…\"), or close it "+
		"(zmina work done %s, or work drop).", strings.Join(bare, ", "), txt.Plural(len(bare), "has", "have"), bare[0], bare[0])
}

// workName is a work's id, with the work it is a part of here.
func workName(b *work.Book, w work.Work) string {
	for _, ref := range w.Parents {
		if r, err := work.ParseRef(ref); err == nil && r.Local(b.Node, b.Crew) {
			return w.ID + " (part of " + r.ID + ")"
		}
	}

	return w.ID
}

// hasOtherStep reports whether the work id has a step other than skip still at work, or a part still open.
func hasOtherStep(b *work.Book, id, skip string) bool {
	for _, t := range b.Steps(id) {
		if t.ID != skip && (t.State.Active() || work.ReviewPending(t)) {
			return true
		}
	}

	for _, p := range b.Parts(id) {
		if p.State.Open() {
			return true
		}
	}

	return false
}
