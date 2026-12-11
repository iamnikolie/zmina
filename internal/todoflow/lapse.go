package todoflow

import (
	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
)

// LapseAsks closes the looks the owner left unanswered past the crew's ask_shelf: a decision with a recommendation takes
// it (yes), any other closes as set aside (ignored); the answer says it lapsed, and the dispatcher hears it as it hears
// an answer, from zmina ("A-3 · lapsed, recommendation taken: <rec> — <text>"), to act on as on his. A waiting task
// the ask was about leaves the owner's todo either way, as by his answer or his ignore: its turn is the dispatcher's,
// who heard the note; nothing says the work was done. The plugins told of it hear it closed. The caller holds the state
// lock; an ask that cannot be closed stays, for the next beat.
//
// The close and what it owes (the task settled, the note) are written together, in the ask's file (Lapse), and done
// by SettleLapses: a note the dispatcher's full queue refused, or a task that did not write, is tried again each beat
// until it is done, though the ask is closed.
func LapseAsks(s *shift.Shift) {
	store := askStore(s.Crew)
	all, _, _ := store.Scan()
	span := txt.Age(s.Crew.AskShelfD())

	for _, a := range all {
		if !Lapsed(a, s.Crew, s.Now()) {
			continue
		}

		st, answer, note := asks.Ignored, "lapsed after "+span+" unanswered", a.ID+" · lapsed after "+span+" unanswered"
		if a.Kind == asks.Decision && a.Rec != "" {
			st, answer = asks.Yes, "lapsed after "+span+" unanswered: the recommendation is taken"
			note = a.ID + " · lapsed after " + span + ", recommendation taken: " + a.Rec
		}

		note += " — " + txt.Clip(a.Text, 120) + leadsAsk(a)

		l := asks.Lapse{Note: note, Task: a.Task, Yes: st == asks.Yes, At: s.Now()}
		if _, err := store.CloseLapsed(a.ID, st, answer, l, s.Now()); err != nil {
			s.Log("zmina", "lapse-failed", a.Task, a.ID+": "+err.Error())

			continue
		}

		s.Log("zmina", "lapsed", a.Task, note)
	}

	SettleLapses(s)
}

// leadsAsk is what a lapse's note for the dispatcher adds for a worker's question to its lead (To): whose it was, so the note
// reaches the lead through the dispatcher; nothing for the owner's.
func leadsAsk(a asks.Ask) string {
	if to := a.Addressee(); to != "" {
		return " (" + txt.IfEmpty(a.Role, "a worker") + "'s question to its lead " + to + ", which left it unanswered)"
	}

	return ""
}

// PassUntil acts once on each open decision past its Until, a decide too; what it owes is done by SettleLapses, which the
// beat runs once after it (LapseAsks). A look with a recommendation takes it, as the
// owner's yes would (state yes, its waiting task answered), recorded as a decided item of the role that asked, taken by
// lapse, which the owner answers to redo it; one without, and a decide whatever it recommends (what cannot be taken back
// is never taken by default), stays open for him. Either way the dispatcher and the role
// that asked (when it is another, and up; one that is down the dispatcher's note names) are told once, through what a
// lapse owes (Lapse, SettleLapses), and Passed in the ask's file keeps a later beat from acting again. The caller holds
// the state lock.
func PassUntil(s *shift.Shift) {
	store := askStore(s.Crew)
	all, _, _ := store.Scan()
	now := s.Now()

	for _, a := range all {
		if !UntilPassed(a, now) {
			continue
		}

		when := UntilClause(a.Until, now, s.Crew.Location())
		head := "Your " + a.ID + " («" + Quoted(a.Text, TurnHeadMax) + "») was not answered " + when
		note := a.ID + " · unanswered " + when + ", recommendation taken: " + a.Rec + "; the owner can still change it"
		line := "[zmina] " + head + ": its recommendation «" + Quoted(a.Rec, TurnAnswerMax) + "» is taken, as a decision " +
			"the owner can still change (on his decided list). It is recorded in the ledger (zmina log)."

		// A decide is never taken by default: what it settles cannot be taken back, so it waits for the owner's own answer.
		keep := a.Rec == "" || a.Decides()
		if keep {
			waits := "the owner"
			if to := a.Addressee(); to != "" {
				waits = "its lead " + to
			}

			why := "it has no recommendation to take"
			if a.Rec != "" {
				why = "it is a decide, never taken by default"
			}

			note = a.ID + " · unanswered " + when + ", and " + why + ": it stays open for " + waits
			line = "[zmina] " + head + ", and " + why + ": it stays open for " + waits + "."
		}

		note += " — " + txt.Clip(a.Text, 120) + leadsAsk(a)

		asker := AskerOf(s, a, "zmina")
		if asker != "" && !AskerUp(s, asker) {
			note += "; " + asker + ", who asked, is down: send it this"
			asker = ""
		} else if asker != "" {
			note += "; " + asker + ", who asked, is told"
		}

		l := asks.Lapse{Note: note, At: now, TaskDone: true, Asker: asker, Line: line}

		if keep {
			a.Passed, a.Lapse = now, &l
			if err := store.Put(a); err != nil {
				s.Log("zmina", "lapse-failed", a.Task, a.ID+": "+err.Error())

				continue
			}

			s.Log("zmina", "until-passed", a.Task, note)

			continue
		}

		if err := RecordPassed(s, store, all, a, when); err != nil {
			s.Log("zmina", "lapse-failed", a.Task, a.ID+": "+err.Error())

			continue
		}

		l.Task, l.Yes, l.TaskDone = a.Task, true, false
		if _, err := store.ClosePassed(a.ID, "unanswered "+when+": the recommendation is taken", l, now); err != nil {
			s.Log("zmina", "lapse-failed", a.Task, a.ID+": "+err.Error())

			continue
		}

		s.Log("zmina", "lapsed", a.Task, note)
	}
}
