package cmd

import (
	"fmt"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/iamnikolie/zmina/internal/workops"
)

// The work beat moves the works by their steps, with no model: a work whose steps and parts are all done is closed as done,
// a date waited on that came is cleared, an answer from outside that did not come by its follow-up date gets a reminder step
// (the owner's yes sends it), and after RemindersMax reminders, or past its budget, or when its review did not agree, the
// work goes to the owner.

// workStuckAfter is how long an open work may go with nothing moving (no step made, changed or closed, nothing said of it)
// before the owner is asked about it, once for each stall.
const workStuckAfter = 3 * 24 * time.Hour

// workBeat runs the work beat on this crew's works.
func (a *app) workBeat(now time.Time) {
	var c *crew.Crew

	if a.readState(func(s *shift.Shift) error { c = s.Crew; return nil }) != nil {
		return
	}

	works, _, _ := workStore(c).Scan()
	if work.HasOpenWork(works) {
		_ = a.withState(func(s *shift.Shift) error {
			a.moveWorks(s, now)

			return nil
		})
	}

	// A work closed as done, by this pass or since the last, takes its branches with it; outside the lock.
	a.printTick(a.workTrees(now, ""))
}

// moveWorks is one pass of the work beat, under the state lock.
func (a *app) moveWorks(s *shift.Shift, now time.Time) {
	b, err := a.workBook(s)
	if err != nil {
		return
	}

	b.Owner = ownerQuestions(s.Crew)
	store := workStore(s.Crew)

	var costs map[string]cost.Row

	for _, w := range b.Works {
		if !w.State.Open() {
			continue
		}

		changed := false

		if w.Wait != nil && w.Wait.On == work.OnDate && !w.Wait.Until.IsZero() && !now.Before(w.Wait.Until) {
			s.Log("", "work", w.ID, "the date it waited on came: "+at(s, w.Wait.Until))
			w.Wait, changed = nil, true
		}

		if w.Wait != nil && w.Wait.On == work.OnOutside && !w.Wait.Until.IsZero() && !now.Before(w.Wait.Until) {
			a.followUp(s, b, &w, now)
			changed = true
		}

		if w.Budget > 0 && !w.WasTold("budget") {
			if costs == nil {
				costs = workops.Costs(s, b, now, a.crewKey)
			}

			if spent := costs[w.ID]; spent.Cost > w.Budget {
				workops.LimitAskFor(s, w, "budget", fmt.Sprintf("%q has cost $%.2f, over its budget of $%.2f", w.Title, spent.Cost, w.Budget),
					"go on (raise the budget with zmina work set "+w.ID+" --budget), or stop it (zmina work drop "+w.ID+")")
				w.Tell("budget")
				changed = true
			}
		}

		st := b.Status(w.ID, now)

		if key := work.StuckKey(w, st); key != "" && now.Sub(work.LastMove(w, st)) > workStuckAfter && !w.WasTold(key) {
			workops.LimitAskFor(s, w, "stuck", fmt.Sprintf("%q has not moved for %s: go on, or drop it?", w.Title, txt.Age(now.Sub(work.LastMove(w, st)))),
				"Now: "+st.Now+"\n\nGo on: say what comes next (zmina work set "+w.ID+" --now). Drop it: zmina work drop "+w.ID+".")
			w.Tell(key)
			changed = true
		}

		switch {
		case st.Ready:
			w.State, w.Wait = work.Done, nil
			w.Closed = &work.Closure{By: "zmina", At: now, State: work.Done, Note: "every step and part is done"}
			s.Log("", "work", w.ID, "done: every step and part is done")
			workops.Delivered(s, b, w)

			changed = true
		case st.State != w.State && (st.State == work.Going || st.State == work.Waiting):
			w.State, changed = st.State, true
		}

		if changed {
			w.Updated = now
			if err := store.Put(w); err != nil {
				s.Log("", "work-failed", w.ID, err.Error())
			}
		}
	}
}

// ownerQuestions are the open asks to the owner that name a work, the first of each work's.
func ownerQuestions(c *crew.Crew) map[string]string {
	all, _, _ := askStore(c).Scan()
	out := map[string]string{}

	for _, it := range all {
		if it.Work == "" || it.To != "" || !it.Open() || it.Looks() {
			continue
		}

		if _, ok := out[it.Work]; !ok {
			out[it.Work] = strings.TrimSpace(orText(it.Title, it.Text))
		}
	}

	return out
}

func orText(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}

	return b
}

// followUp deals with an answer from outside that did not come by its follow-up date: a reminder step for the role that
// worked on the work last, up to RemindersMax; then the owner.
func (a *app) followUp(s *shift.Shift, b *work.Book, w *work.Work, now time.Time) {
	wt := w.Wait
	what := orText(wt.What, "the answer from outside")

	if wt.Reminders >= work.RemindersMax {
		workops.LimitAskFor(s, *w, "outside", fmt.Sprintf("No answer from %s after %d reminders: what now?", what, wt.Reminders),
			fmt.Sprintf("%q has waited on %s since %s.", w.Title, what, at(s, wt.Since)))
		w.Wait = nil // the open ask holds it waiting on the owner; his answer lets it go on

		return
	}

	role := work.LastRole(b.Steps(w.ID))
	if _, err := s.Crew.Role(role); role == "" || err != nil {
		workops.LimitAskFor(s, *w, "outside", fmt.Sprintf("No answer from %s by %s: remind, or wait longer?", what, at(s, wt.Until)),
			fmt.Sprintf("%q waits on %s; no role worked on it to draft the reminder.", w.Title, what))
		w.Wait = nil

		return
	}

	asked := fmt.Sprintf("No answer yet from %s for the work %q (%s), waited on since %s. Draft a short reminder. It goes out only "+
		"with the owner's yes: put the draft to him with zmina todo add --decide --work %s, send it once he says yes, and record it "+
		"with zmina work out %s --what \"the reminder\" --to \"<whom>\" --yes <A-n>. Close this step with your handoff.", what, w.Title,
		w.ID, at(s, wt.Since), w.ID, w.ID)

	t, pane, err := a.openTask(s, rolePick{role: role, asked: asked}, ledger.NewTask{
		Title: "Reminder: " + what, Project: w.Project, Works: []string{w.ID}})
	if err != nil {
		s.Log("", "work-failed", w.ID, "reminder step not made: "+err.Error())

		return
	}

	a.assignTo(s, t, pane)

	every := wt.Every
	if every < 24*time.Hour {
		every = 24 * time.Hour
	}

	wt.Reminders++
	wt.Until = now.Add(every)
	s.Log(role, "work", w.ID, fmt.Sprintf("no answer from %s: reminder %d, %s", what, wt.Reminders, t.ID))
}

// workLimitAsk puts a task's works before the owner when a limit stops it (kind: review, budget, outside): one decision for
// each of its works, about that work.
func (a *app) workLimitAsk(s *shift.Shift, t task.Task, kind, title, text string) {
	for _, ref := range t.Works {
		r, err := work.ParseRef(ref)
		if err != nil || !r.Local(nodeHere(), a.crewKey()) {
			continue
		}

		w, err := workStore(s.Crew).Get(r.ID)
		if err != nil || !w.State.Open() {
			continue
		}

		workops.LimitAskFor(s, w, kind, title, text)
	}
}
