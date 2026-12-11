package board

import (
	"time"

	"github.com/iamnikolie/zmina/internal/alarm"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/plain"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/todolist"
	"github.com/iamnikolie/zmina/internal/work"
)

// ReadCrew adds one crew's roles to cv and its todo, tasks, parked list and log to snap.
func ReadCrew(s *shift.Shift, key string, cv *CrewView, snap *Snapshot) {
	now := s.Now()
	cv.OwnerLang = s.Crew.OwnerLang

	tasks, _, _ := (&task.Store{Dir: s.Crew.Layout().Tasks(), Rename: s.Crew.Canonical}).Scan()
	byID := map[string]task.Task{}
	byAny := map[string]task.Task{}

	works := WorksOf(s, key, tasks, now)
	snap.Works = append(snap.Works, works...)

	for _, t := range tasks {
		byAny[t.ID] = t

		if t.State.Active() {
			snap.Tasks = append(snap.Tasks, Task{Crew: key, Task: t})
			byID[t.ID] = t
		}
	}

	// Workers come right after their lead: the page lists them under it.
	views := shift.FoldUnderLeads(s.Views())
	up := map[string]bool{}

	for _, v := range views {
		up[v.Role] = v.State == shift.PresenceUp
	}

	for _, v := range views {
		r := Role{View: v, Icon: RoleIcon(v.Role), Booting: Booting(s, v)}
		if _, _, isCopy := shift.SplitInstance(v.Role); !isCopy {
			r.Instances = s.InstancesOf(v.Role)

			if v.Away {
				r.CanUp = v.Role + " runs on " + v.Place + ", not on this machine"
			} else {
				r.NextCopy, r.CanUp = shift.NextCopy(v.Role, r.Instances, func(seat string) bool { return up[seat] })
			}
		}

		r.Stuck = v.Status == "busy" && !v.Since.IsZero() && s.Crew.StuckMinutes > 0 &&
			now.Sub(v.Since) >= time.Duration(s.Crew.StuckMinutes)*time.Minute

		for _, id := range v.Tasks {
			if t, ok := byID[id]; ok && t.Note != "" {
				r.Milestone = &Milestone{Text: t.Note, At: t.Updated}

				break
			}
		}

		cv.Roles = append(cv.Roles, r)
	}

	items, _ := todolist.Todo(s.Crew, now, views)
	current := make([]work.Work, 0, len(works))
	for _, w := range works {
		current = append(current, w.Work)
	}
	todolist.Rank(items, current, tasks, s.Crew.Here, key, now)
	for i := range items {
		items[i].Pushed = s.State.Pushed[items[i].ID]
	}
	needs := map[string]todolist.Item{}
	ps := plain.In(s.Crew.StateDir())

	for _, it := range items {
		it.Crew, it.Plain = key, PlainOf(ps, plain.Ask, it.ID)
		snap.Todo = append(snap.Todo, it)

		// Receipts and previous decisions are available to read, with no action due.
		if !it.Waits() {
			continue
		}

		cv.Waiting++

		if it.Task != "" {
			needs[it.Task] = it
		}
	}

	byRole := map[string]shift.View{}
	for _, v := range views {
		byRole[v.Role] = v
	}

	y, m, d := now.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, now.Location())

	for _, t := range tasks {
		// Closed today, by when it closed: a later touch (a move into works, a note) does not make it today's.
		if end := EndOf(t); t.State == task.Done && !end.Before(today) {
			cv.DoneToday++
			cv.Done = append(cv.Done, Done{ID: t.ID, Title: t.Headline(), Role: t.Role, At: end, Project: t.Where(),
				Review: t.Review != nil || t.Verify != nil})
		}

		if !t.State.Active() {
			continue
		}

		v := byRole[t.Role]
		w := Work{Crew: key, ID: t.ID, Title: t.Headline(), Project: t.Where(), URL: t.URL, Why: t.Asked, Note: t.Note,
			State: t.State, Role: t.Role, RoleState: v.State, Status: v.Status, Since: v.Since, Now: v.Now,
			NowAt: v.NowAt, Prompt: v.Prompt, Worktree: t.Worktree, Created: t.Created, Updated: t.Updated,
			Answered: t.Answered, Ignored: t.Ignored}
		if t.Note != "" {
			w.Milestone = &Milestone{Text: t.Note, At: t.Updated}
		}

		if it, ok := needs[t.ID]; ok {
			w.Needs = &it
		}

		w.Lane, w.On = Lane(t, w.Needs != nil, s.Crew)
		snap.Work = append(snap.Work, w)
	}

	// The owner holds what a waiting task stands on, and an ask that holds up a role; never a decided item.
	for i := range snap.Todo {
		if it := &snap.Todo[i]; it.Crew == key && it.Waits() {
			it.Holds = it.Blocks != "" || (it.Task != "" && byID[it.Task].State == task.Waiting && !s.Crew.OnOthers(byID[it.Task].On))
		}
	}

	evs, _ := (&events.Log{Path: s.Crew.Layout().Events()}).Read(events.Filter{})

	open := map[string]bool{}

	for _, it := range (&later.Store{Dir: s.Crew.Layout().Later()}).Parked() {
		snap.Later = append(snap.Later, Later{Crew: key, Item: it})
		open[it.ID] = true
	}

	// An alarm for a parked item that was dealt with meanwhile rings for nothing: it is not shown.
	for _, al := range (&alarm.Store{Dir: s.Crew.Layout().Alarms(), Rename: s.Crew.Canonical}).Pending() {
		if al.Kind != alarm.Later || open[al.Later] {
			ua := Alarm{Crew: key, Alarm: al, For: al.For()}
			if al.Owed != "" {
				ua.Undelivered = alarm.StateWords(al)
			}

			snap.Alarms = append(snap.Alarms, ua)
		}
	}

	// One that went off and was never delivered stays in sight until it is taken off.
	for _, al := range (&alarm.Store{Dir: s.Crew.Layout().Alarms(), Rename: s.Crew.Canonical}).Failed() {
		snap.Alarms = append(snap.Alarms, Alarm{Crew: key, Alarm: al, For: al.For(), Undelivered: alarm.StateWords(al)})
	}

	// The newest of what the feed tells; a watch's every run, keys and roles going up and down stay in zmina log.
	for i, n := len(evs)-1, 0; i >= 0 && n < FeedMax; i-- {
		if e := evs[i]; FeedEvents[e.Event] {
			ev := Event{Crew: key, Event: e}
			if t, ok := byAny[e.Task]; ok {
				ev.Project, ev.Title = t.Where(), t.Headline()
			}

			snap.Log = append(snap.Log, ev)
			n++
		}
	}
}
