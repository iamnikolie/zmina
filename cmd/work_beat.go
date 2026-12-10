package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/usage"
	"github.com/iamnikolie/zmina/internal/work"
)

// The work beat moves the works by their steps, with no model: a work whose steps and parts are all done is closed as done,
// a date waited on that came is cleared, an answer from outside that did not come by its follow-up date gets a reminder step
// (the owner's yes sends it), and after RemindersMax reminders, or past its budget, or when its review did not agree, the
// work goes to the owner.

// workStuckAfter is how long an open work may go with nothing moving (no step made, changed or closed, nothing said of it)
// before the owner is asked about it, once for each stall.
const workStuckAfter = 3 * 24 * time.Hour

// workBudgetEvery is how often the beat reads what the works with a budget cost: it reads the roles' transcripts.
const workBudgetEvery = 30 * time.Minute

// workBeat runs the work beat on this crew's works.
func (a *app) workBeat(now time.Time) {
	var c *crew.Crew

	if a.readState(func(s *shift.Shift) error { c = s.Crew; return nil }) != nil {
		return
	}

	works, _, _ := workStore(c).Scan()
	if hasOpenWork(works) {
		_ = a.withState(func(s *shift.Shift) error {
			a.moveWorks(s, now)

			return nil
		})
	}

	// A work closed as done, by this pass or since the last, takes its branches with it; outside the lock.
	a.printTick(a.workTrees(now, ""))
}

func hasOpenWork(works []work.Work) bool {
	for _, w := range works {
		if w.State.Open() {
			return true
		}
	}

	return false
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
				costs = a.workCosts(s, b, now)
			}

			if spent := costs[w.ID]; spent.Cost > w.Budget {
				a.workLimitAskFor(s, w, "budget", fmt.Sprintf("%q has cost $%.2f, over its budget of $%.2f", w.Title, spent.Cost, w.Budget),
					"go on (raise the budget with zmina work set "+w.ID+" --budget), or stop it (zmina work drop "+w.ID+")")
				w.Tell("budget")
				changed = true
			}
		}

		st := b.Status(w.ID, now)

		if key := stuckKey(w, st); key != "" && now.Sub(lastMove(w, st)) > workStuckAfter && !w.WasTold(key) {
			a.workLimitAskFor(s, w, "stuck", fmt.Sprintf("%q has not moved for %s: go on, or drop it?", w.Title, age(now.Sub(lastMove(w, st)))),
				"Now: "+st.Now+"\n\nGo on: say what comes next (zmina work set "+w.ID+" --now). Drop it: zmina work drop "+w.ID+".")
			w.Tell(key)
			changed = true
		}

		switch {
		case st.Ready:
			w.State, w.Wait = work.Done, nil
			w.Closed = &work.Closure{By: "zmina", At: now, State: work.Done, Note: "every step and part is done"}
			s.Log("", "work", w.ID, "done: every step and part is done")
			a.workDelivered(s, b, w)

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
		a.workLimitAskFor(s, *w, "outside", fmt.Sprintf("No answer from %s after %d reminders: what now?", what, wt.Reminders),
			fmt.Sprintf("%q has waited on %s since %s.", w.Title, what, at(s, wt.Since)))
		w.Wait = nil // the open ask holds it waiting on the owner; his answer lets it go on

		return
	}

	role := lastRole(b.Steps(w.ID))
	if _, err := s.Crew.Role(role); role == "" || err != nil {
		a.workLimitAskFor(s, *w, "outside", fmt.Sprintf("No answer from %s by %s: remind, or wait longer?", what, at(s, wt.Until)),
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

// lastRole is the role of the latest step made, instance marks off.
func lastRole(steps []task.Task) string {
	var last task.Task

	for _, t := range steps {
		if t.Review == nil && t.Verify == nil && !t.Created.Before(last.Created) {
			last = t
		}
	}

	role, _, _ := strings.Cut(last.Role, "#")

	return role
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

		a.workLimitAskFor(s, w, kind, title, text)
	}
}

// workLimitAskFor asks the owner about work w: a decision of the work, which holds it waiting on him until answered.
func (a *app) workLimitAskFor(s *shift.Shift, w work.Work, kind, title, text string) {
	ask, err := s.Asks.Add(asks.Ask{Kind: asks.Decision, Role: "zmina", By: "zmina work", Work: w.ID, Project: w.Project,
		Title: title, Text: text + "\n\nWork " + w.ID + ": " + w.Title + " (zmina work show " + w.ID + ")", Class: asks.Decide}, s.Now())
	if err != nil {
		s.Log("", "work-failed", w.ID, "ask not made: "+err.Error())

		return
	}

	s.Log("", "work", w.ID, fmt.Sprintf("to the owner (%s): %s, %s", kind, title, ask.ID))
}

// workCosts is what each work with a budget cost so far: the turns of its steps, read once since the oldest of them; nil when
// the prices or the transcripts cannot be read. It is read at most every workBudgetEvery (the beat's marker).
func (a *app) workCosts(s *shift.Shift, b *work.Book, now time.Time) map[string]cost.Row {
	out := map[string]cost.Row{}

	marker := filepath.Join(s.Crew.Layout().Works(), ".costs")
	if fi, err := os.Stat(marker); err == nil && now.Sub(fi.ModTime()) < workBudgetEvery {
		return out
	}

	_ = fsx.WriteFile(marker, []byte(now.UTC().Format(time.RFC3339)+"\n"), 0o600)

	prices, err := cost.Load(pricesPath())
	if err != nil {
		return out
	}

	since := now
	ids := map[string][]string{}

	for _, w := range b.Works {
		if !w.State.Open() || w.Budget <= 0 {
			continue
		}

		for _, t := range b.Steps(w.ID) {
			ids[w.ID] = append(ids[w.ID], t.ID)
			if t.Created.Before(since) {
				since = t.Created
			}
		}
	}

	if len(ids) == 0 {
		return out
	}

	cells, _ := usage.Cells([]uiCrew{{Key: a.crewKey(), Path: s.Crew.Path}}, "", since.Add(-time.Minute), prices)

	by := map[string][]cost.Cell{}
	for _, c := range cells {
		by[c.Task] = append(by[c.Task], c)
	}

	for w, tasks := range ids {
		var cs []cost.Cell
		for _, id := range tasks {
			cs = append(cs, by[id]...)
		}

		out[w] = cost.Total(cs)
	}

	return out
}

// lastMove is when a work last moved: its newest step change, or what was last said of it.
func lastMove(w work.Work, st work.Status) time.Time {
	last := st.Last
	for _, t := range []time.Time{w.Updated, w.Created, w.NowAt} {
		if t.After(last) {
			last = t
		}
	}

	return last
}

// stuckKey names a work's stall, "" when it cannot be stuck: it waits on the owner already, on a date or an answer whose
// day is to come, or on another work. A new stall is a new key: the owner is asked once for each.
func stuckKey(w work.Work, st work.Status) string {
	if !st.State.Open() || st.Ready || st.WaitsOn == work.OnOwner || w.Wait != nil {
		return ""
	}

	return "stuck:" + lastMove(w, st).UTC().Format("2006-01-02T15:04")
}

// workDelivered tells the owner a work of his is done: a look in todo with the done check and what the last step handed over
// (its summary and where the result is). A part of another work of this crew is told with that work, not on its own.
func (a *app) workDelivered(s *shift.Shift, b *work.Book, w work.Work) {
	if !b.Top(w) {
		return
	}

	text := "Done check: " + w.DoneWhen

	if last := lastHandoff(s, b.Steps(w.ID)); last != nil {
		for _, k := range []string{"summary", "artifacts", "remaining"} {
			if v := strings.TrimSpace(last.Values[k]); v != "" {
				text += "\n" + k + ": " + v
			}
		}
	}

	text += "\n\nzmina work show " + w.ID

	ask, err := s.Asks.Add(asks.Ask{Kind: asks.Check, Class: asks.Look, Role: "zmina", By: "zmina work", Work: w.ID,
		Project: w.Project, Title: "Done: " + w.Title, Text: text}, s.Now())
	if err != nil {
		s.Log("", "work-failed", w.ID, "done not told: "+err.Error())

		return
	}

	s.Log("", "work", w.ID, "told the owner it is done, "+ask.ID)
}

// lastHandoff is the result of the step closed last that saved one, nil when none did.
func lastHandoff(s *shift.Shift, steps []task.Task) *record.Document {
	var last *task.Task

	for i, t := range steps {
		if t.Result == nil || t.Closed == nil {
			continue
		}

		if last == nil || t.Closed.At.After(last.Closed.At) {
			last = &steps[i]
		}
	}

	if last == nil {
		return nil
	}

	d, err := record.Load(s.Crew.StateDir(), "result", last.ID, last.Result.Revision)
	if err != nil {
		return nil
	}

	return &d
}
