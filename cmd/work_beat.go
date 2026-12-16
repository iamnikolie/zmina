package cmd

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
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

	if a.ReadState(func(s *shift.Shift) error { c = s.Crew; return nil }) != nil {
		return
	}

	works, _, _ := cli.WorkStore(c).Scan()
	open := work.HasOpenWork(works)
	measure := workops.FollowUpsDue(c.StateDir(), works, now)
	if open || measure || slices.ContainsFunc(works, func(w work.Work) bool { return workops.ReceiptDue(w) || w.Retract != nil }) {
		var checked workops.Landings
		if open {
			tasks, _, err := cli.TaskStore(c).Scan()
			if err != nil {
				return
			}
			checked = workops.CheckLandings(c, &work.Book{Node: cli.NodeHere(), Crew: a.CrewKey(), Works: works, Tasks: tasks}, now)
		}
		_ = a.WithState(func(s *shift.Shift) error {
			a.settleParked(s)
			a.moveWorks(s, now, checked)
			if measure {
				current, _, err := cli.WorkStore(s.Crew).Scan()
				if err != nil {
					return err
				}
				for _, w := range current {
					if err := workops.FollowUp(s, w, now); err != nil {
						s.Log("", "work-failed", w.ID, "measurement: "+err.Error())
					}
				}
			}

			return nil
		})
	}

	// A work closed as done, by this pass or since the last, takes its branches with it; outside the lock.
	a.PrintTick(a.workTrees(now, ""))
}

// settleParked lets the works go on whose step waits on a parked item that is closed (workops.SettleParked), under the state lock.
func (a *app) settleParked(s *shift.Shift) {
	b, err := a.workBook(s)
	if err != nil {
		return
	}

	items, _, err := cli.LaterStore(s.Crew).Scan()
	if err != nil {
		return
	}

	workops.SettleParked(s, b, items, func(id, note string) (task.Task, error) {
		return a.Ledger(s).Set(id, ledger.Change{State: task.Dropped, Note: note, By: "zmina", Force: true})
	})
}

// moveWorks is one pass of the work beat, under the state lock.
func (a *app) moveWorks(s *shift.Shift, now time.Time, checked workops.Landings) {
	b, err := a.workBook(s)
	if err != nil {
		return
	}

	workops.ApplyLandings(s, b, checked)
	store := cli.WorkStore(s.Crew)

	if slices.ContainsFunc(b.Works, func(w work.Work) bool { return w.State.Open() && w.Budget > 0 && !w.WasTold("budget") }) {
		workops.CheckBudgets(s, b, workops.Costs(s, b, now, a.CrewKey))
	}

	var stuck []workops.Stuck
	for _, w := range b.Works {
		if err := workops.RetireReceipt(s, &w); err != nil {
			s.Log("", "work-failed", w.ID, "old result still pending: "+err.Error())
			continue
		}
		if !w.State.Open() {
			if err := workops.SendReceipt(s, w); err != nil {
				s.Log("", "work-failed", w.ID, "done not told: "+err.Error())
			}
			continue
		}

		changed := false

		if w.Wait != nil && w.Wait.On == work.OnDate && !w.Wait.Until.IsZero() && !now.Before(w.Wait.Until) {
			s.Log("", "work", w.ID, "the date it waited on came: "+cli.AlarmTime(s, w.Wait.Until))
			w.Wait, changed = nil, true
		}

		if w.Wait != nil && w.Wait.On == work.OnWork && a.awaitedClosed(s, b, w) {
			w.Wait, changed = nil, true
		}

		if w.Wait != nil && w.Wait.On == work.OnOutside && !w.Wait.Until.IsZero() && !now.Before(w.Wait.Until) {
			a.followUp(s, b, &w, now)
			changed = true
		}

		st := b.Status(w.ID, now)

		// A stuck work is told with the others of this beat, in one question, after the pass (tellStuck).
		if key := work.StuckKey(w, st); key != "" && now.Sub(work.LastMove(w, st)) > workStuckAfter && !w.WasTold(key) {
			last := work.LastMove(w, st)
			stuck = append(stuck, workops.Stuck{Work: w, Status: st, Key: key, Since: last, For: now.Sub(last)})
		}

		if a.tellIdle(s, b, &w, st, now) {
			changed = true
		}

		switch {
		case st.Ready:
			if err := workops.Complete(s, b, w, now); err != nil {
				s.Log("", "work-failed", w.ID, err.Error())
			}
			continue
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

	a.tellStuck(s, stuck)
}

// tellStuck asks the owner about the works that turned stuck in this pass, all in one question for his digest
// (workops.AskStuck), and then marks each told of its stall. A work an open question made since it last moved lists already is
// only marked: the question was made and the mark did not follow. Until the question is written no work is marked, so the next
// beat asks. The mark is no move: the work's time stays, so its stall keeps its key and is asked of once, until it moves.
func (a *app) tellStuck(s *shift.Shift, stuck []workops.Stuck) {
	if len(stuck) == 0 {
		return
	}

	asked := workops.StuckAsked(s.Crew)

	var fresh []workops.Stuck

	for _, x := range stuck {
		if at, ok := asked[x.Work.ID]; !ok || at.Before(x.Since) {
			fresh = append(fresh, x)
		}
	}

	if len(fresh) > 0 {
		if _, err := workops.AskStuck(s, fresh); err != nil {
			for _, x := range fresh {
				s.Log("", "work-failed", x.Work.ID, "stuck: ask not made: "+err.Error())
			}

			return
		}
	}

	store := cli.WorkStore(s.Crew)

	for _, x := range stuck {
		// Read again: the pass may have written it since.
		w, err := store.Get(x.Work.ID)
		if err != nil || !w.State.Open() || !w.Tell(x.Key) {
			continue
		}

		if err := store.Put(w); err != nil {
			s.Log("", "work-failed", w.ID, err.Error())
		}
	}
}

// followUp deals with an answer from outside that did not come by its follow-up date: a reminder step for the role that
// worked on the work last, up to RemindersMax; then the owner.
func (a *app) followUp(s *shift.Shift, b *work.Book, w *work.Work, now time.Time) {
	wt := w.Wait
	what := txt.Or(wt.What, "the answer from outside")

	if wt.Reminders >= work.RemindersMax {
		if workops.LimitAskFor(s, *w, "outside", fmt.Sprintf("No answer from %s after %d reminders: what now?", what, wt.Reminders),
			fmt.Sprintf("%q has waited on %s since %s.", w.Title, what, cli.AlarmTime(s, wt.Since))) {
			w.Wait = nil
		}

		return
	}

	role := work.LastRole(b.Steps(w.ID))
	if _, err := s.Crew.Role(role); role == "" || err != nil {
		if workops.LimitAskFor(s, *w, "outside", fmt.Sprintf("No answer from %s by %s: remind, or wait longer?", what, cli.AlarmTime(s, wt.Until)),
			fmt.Sprintf("%q waits on %s; no role worked on it to draft the reminder.", w.Title, what)) {
			w.Wait = nil
		}

		return
	}

	asked := fmt.Sprintf("No answer yet from %s for the work %q (%s), waited on since %s. Draft a short reminder. It goes out only "+
		"with the owner's yes: put the draft to him with zmina todo add --decide --work %s, send it once he says yes, and record it "+
		"with zmina work out %s --what \"the reminder\" --to \"<whom>\" --yes <A-n>. Close this step with your handoff.", what, w.Title,
		w.ID, cli.AlarmTime(s, wt.Since), w.ID, w.ID)

	t, pane, err := a.OpenTask(s, cli.RolePick{Role: role, Asked: asked}, ledger.NewTask{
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
		if err != nil || !r.Local(cli.NodeHere(), a.CrewKey()) {
			continue
		}

		w, err := cli.WorkStore(s.Crew).Get(r.ID)
		if err != nil || !w.State.Open() {
			continue
		}

		workops.LimitAskFor(s, w, kind, title, text)
	}
}

// awaitedClosed reports whether the work w waits on (work wait W-n) is closed here, and has told the dispatcher so: w then
// waits on it no more. A work of another crew or node is not read here, and one that does not read is waited on still.
func (a *app) awaitedClosed(s *shift.Shift, b *work.Book, w work.Work) bool {
	r, err := work.ParseRef(w.Wait.What)
	if err != nil || !r.Local(b.Node, b.Crew) {
		return false
	}

	on, ok := b.Get(r.ID)
	if !ok || on.State.Open() {
		return false
	}

	line := fmt.Sprintf("%s waited on %s, which is %s: it waits no more and goes on by its steps (zmina work show %s).", w.ID, on.ID,
		on.State, w.ID)
	if !workops.NoteSaved(s, w.ID, line) {
		return false
	}

	s.Log("", "work", w.ID, fmt.Sprintf("waits on %s no more: it is %s", on.ID, on.State))

	return true
}

// tellIdle tells the dispatcher of a work idle for longer than the crew file's work_idle_after (Status.Idle: no step yet, or its
// parts done and its own last step not made), or held open that long by its own wait with every step done (Status.Held: a wait
// on a work of another crew, or one that stays open). Once for each stretch (IdleKey), kept in the work's Told after the line is
// saved; it reports whether it marked one.
func (a *app) tellIdle(s *shift.Shift, b *work.Book, w *work.Work, st work.Status, now time.Time) bool {
	after := s.Crew.WorkIdleSpan()
	key := work.IdleKey(st, b.Steps(w.ID), b.Parts(w.ID))

	// st was derived before this beat cleared a wait (a date come, a work closed): held by a wait that is gone, it is not told.
	since := work.LastMove(*w, st)
	if after <= 0 || key == "" || w.WasTold(key) || now.Sub(since) <= after || st.Held && w.Wait == nil {
		return false
	}

	when := since.In(s.Crew.Location()).Format("Mon 2 Jan 15:04")
	name := fmt.Sprintf("%s %q", w.ID, txt.ClipRunes(w.Title, 80))

	line := fmt.Sprintf("%s has had no step at work since %s: give it one (zmina task new <role> --work %s \"…\"), or close it "+
		"(zmina work done %s, or work drop).", name, when, w.ID, w.ID)
	switch {
	case st.Held:
		line = fmt.Sprintf("%s has every step done and stays open only because it waits on %s, since %s: if that wait is over, "+
			"clear it (zmina work wait %s -) and the beat closes it as done, or close it (zmina work done %s).", name,
			strings.TrimSpace(w.Wait.On+" "+w.Wait.What), when, w.ID, w.ID)
	case st.Parts > 0 && st.PartsDone == st.Parts:
		line = fmt.Sprintf("%s has every part done and no step of its own since %s: its last step is to come (release, install, "+
			"send: zmina task new <role> --work %s \"…\"), or close it (zmina work done %s).", name, when, w.ID, w.ID)
	}

	if !workops.NoteSaved(s, w.ID, line) {
		return false
	}

	what := "idle"
	if st.Held {
		what = "held open by its wait"
	}

	s.Log("", "work", w.ID, what+" since "+when+": the dispatcher is told")

	return w.Tell(key)
}
