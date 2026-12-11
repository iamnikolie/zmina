package workops

import (
	"fmt"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/acceptance"
	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/work"
)

const reminderBy = "zmina acceptance"
const pendingReminder = "pending"

// FollowUpsDue lets the beat sleep when every work is closed and no metric
// is due. Everything is read again under the lock before a write.
func FollowUpsDue(dir string, works []work.Work, now time.Time) bool {
	for _, w := range works {
		if w.Acceptance == "" {
			continue
		}
		r, err := acceptance.Load(dir, w.ID, w.Acceptance)
		if err != nil {
			continue
		}
		todo := pendingMetrics(w, r, now)
		for k := range todo {
			if r.Reminders[k] == "" || r.Reminders[k] == pendingReminder {
				return true
			}
		}
		for k := range r.Reminders {
			if _, ok := todo[k]; !ok {
				return true
			}
		}
	}
	return false
}

func pendingMetrics(w work.Work, r acceptance.Record, now time.Time) map[string]acceptance.Due {
	rep := acceptance.ReportFor(w, r, now)
	need := map[string]acceptance.Due{}
	for _, d := range rep.Checks {
		if d.Pending {
			need[acceptance.ReminderKey(rep.Approved, d.Key)] = d
		}
	}
	return need
}

// FollowUp creates a single local owner check per measurement window.
// It can recover an ask saved before its receipt reached the work file.
// A measurement or a reopened work retires only that delivery's checks.
func FollowUp(s *shift.Shift, w work.Work, now time.Time) error {
	if w.Acceptance == "" {
		return nil
	}
	dir := s.Crew.StateDir()
	r, err := acceptance.Load(dir, w.ID, w.Acceptance)
	if err != nil {
		return err
	}
	need := pendingMetrics(w, r, now)
	if len(need) == 0 && len(r.Reminders) == 0 {
		return nil
	}
	all, err := receiptScan(s)
	if err != nil {
		return err
	}
	if r.Reminders == nil {
		r.Reminders = map[string]string{}
	}
	changed := false
	for _, q := range all {
		if q.By != reminderBy || q.Work != w.ID || !strings.HasPrefix(q.Receipt, "acceptance/") {
			continue
		}
		if _, ok := need[q.Receipt]; ok {
			if r.Reminders[q.Receipt] != q.ID {
				r.Reminders[q.Receipt] = q.ID
				changed = true
			}
			continue
		}
		if q.Open() {
			state, reason := asks.Ignored, "delivery superseded"
			if w.Closed != nil && strings.HasPrefix(q.Receipt, "acceptance/"+w.Closed.Acceptance+"/") {
				state, reason = asks.Done, "measurement recorded"
			}
			store := &asks.Store{Dir: s.Crew.Layout().Asks(), Rename: s.Crew.Canonical}
			if _, err := store.CloseBy(q.ID, state, reason, reminderBy, now); err != nil {
				return err
			}
		}
	}
	for k := range r.Reminders {
		if _, ok := need[k]; !ok {
			delete(r.Reminders, k)
			changed = true
		}
	}
	// Persist the obligation first. If the process dies after Add, its
	// receipt can be recovered or withdrawn even after a concurrent reopen.
	store := &work.Store{Dir: s.Crew.Layout().Works()}
	for key := range need {
		if r.Reminders[key] == "" {
			r.Reminders[key] = pendingReminder
			changed = true
		}
	}
	if changed {
		if err := acceptance.Save(dir, &w, r); err != nil {
			return err
		}
		if err := store.Put(w); err != nil {
			return err
		}
		changed = false
	}
	for _, kind := range []string{"week", "target"} {
		if w.Closed == nil {
			break
		}
		key := acceptance.ReminderKey(w.Closed.Acceptance, kind)
		d, ok := need[key]
		if !ok || r.Reminders[key] != pendingReminder {
			continue
		}
		g := r.Plan.Goal
		q, err := s.Asks.Add(asks.Ask{Kind: asks.Check, Class: asks.Look, Role: "zmina", By: reminderBy, Receipt: key, Work: w.ID, Project: w.Project,
			Title: fmt.Sprintf("Measure %s (%s) for %s", g.Metric, kind, w.ID),
			Text:  fmt.Sprintf("%s owns %s. Baseline %g %s, target %g. Record a reading on or after %s with zmina acceptance measure %s --file reading.json.", g.Owner, g.Metric, *g.Baseline, g.Unit, *g.Target, d.Date.Format(time.RFC3339), w.ID)}, now)
		if err != nil {
			return err
		}
		r.Reminders[key] = q.ID
		changed = true
	}
	if !changed {
		return nil
	}
	if err := acceptance.Save(dir, &w, r); err != nil {
		return err
	}
	return store.Put(w)
}
