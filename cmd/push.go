package cmd

import (
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/plugin"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/todolist"
	"github.com/iamnikolie/zmina/internal/txt"
)

// Pushes to the owner. Each beat the ticker reads the owner's todo and sends what is due through the crew's notify
// command, as one message: an item that holds a role up (notify_on: blocking) the first time it does and again every
// notify_again while it still does, a new ask (notify_on: ask) once — not one a reminder made, whose text went with
// the reminder. Nothing goes in quiet_hours; what is due then goes on the first beat after them, if it is still
// there. The state keeps when each item went (pushed); a send that fails leaves them due and is tried again after
// pushRetry.

// pushRetry is how long after a failed send the next one is tried.
const pushRetry = 15 * time.Minute

// pushTick sends this beat's push, outside the beat's lock.
func (a *app) pushTick(now time.Time) {
	var (
		c    *crew.Crew
		due  []todolist.Item
		prev map[string]time.Time
	)

	// A crew that pushes nothing, and has no record of pushing, takes no lock for it. A crew file that does not load
	// sends nothing: the beat goes on.
	idle := true
	if a.readState(func(s *shift.Shift) error {
		idle = !s.Crew.NotifiesOn(crew.NotifyBlocking) && !s.Crew.NotifiesOn(crew.NotifyAsk) &&
			s.State.Pushed == nil && s.State.PushFrom.IsZero()

		return nil
	}) != nil || idle {
		return
	}

	// Claimed under the lock, so a beat that overlaps this one sends nothing twice.
	err := a.withState(func(s *shift.Shift) error {
		c = s.Crew
		if !c.NotifiesOn(crew.NotifyBlocking) && !c.NotifiesOn(crew.NotifyAsk) {
			s.State.Pushed, s.State.PushFrom = nil, time.Time{}

			return nil
		}

		views := s.Views()
		items, _ := todolist.Todo(c, now, views)
		items = append(items, stuckItems(c, views, now)...)
		prev = maps.Clone(s.State.Pushed)
		due = pushDue(c, s.State, items, now)

		return nil
	})
	if err != nil || len(due) == 0 {
		return
	}

	ids := make([]string, len(due))
	event := crew.NotifyAsk

	for i, it := range due {
		ids[i] = it.ID
		if it.Blocks != "" {
			event = crew.NotifyBlocking
		}
	}

	text := pushText(due)
	sendErr := notify(c, event, strings.Join(ids, " "), text)

	_ = a.withState(func(s *shift.Shift) error {
		if sendErr != nil {
			// Not sent: each item is due again as it was, after pushRetry, so a broken command is not run every beat.
			for _, it := range due {
				if !s.State.Pushed[it.ID].Equal(now) {
					continue
				}

				if last, ok := prev[it.ID]; ok {
					s.State.Pushed[it.ID] = last
				} else {
					delete(s.State.Pushed, it.ID)
				}
			}

			s.State.PushFailed = now

			line := strings.Join(ids, " ") + ": notify: " + sendErr.Error()
			_ = s.Events.Add(events.Event{TS: now, Event: "notify-failed", By: "ticker", Detail: line})
			a.printTick([]string{"push: " + line})

			return nil
		}

		s.State.PushFailed = time.Time{}
		s.Log("", "pushed", "", text)
		a.printTick([]string{"push: " + strings.Join(ids, " ")})

		return nil
	})
}

// pushDue is what goes in this beat's push, marked as pushed now in the state. Items that left the todo leave the
// state's record; asks already open when pushing began are not new.
func pushDue(c *crew.Crew, st *shift.State, items []todolist.Item, now time.Time) []todolist.Item {
	if st.PushFrom.IsZero() {
		st.PushFrom = now
	}

	open := map[string]bool{}
	for _, it := range items {
		open[it.ID] = true
	}

	for id := range st.Pushed {
		if !open[id] {
			delete(st.Pushed, id)
		}
	}

	if quiet, _ := c.QuietAt(now); quiet {
		return nil
	}

	if !st.PushFailed.IsZero() && now.Sub(st.PushFailed) < pushRetry {
		return nil
	}

	blocking, asks, again := c.NotifiesOn(crew.NotifyBlocking), c.NotifiesOn(crew.NotifyAsk), c.NotifyAgainD()

	var due []todolist.Item

	for _, it := range items {
		// A decided item waits on nobody: it is never pushed, whatever notify_on says.
		if it.Decided() {
			continue
		}

		last, was := st.Pushed[it.ID]

		switch {
		case blocking && it.Blocks != "" && (!was || again > 0 && now.Sub(last) >= again):
		case asks && !was && (it.Kind == "decision" || it.Kind == "check") && !it.Created.Before(st.PushFrom) &&
			(!it.ByAlarm || !c.NotifiesOn(crew.NotifyReminder)):
		default:
			continue
		}

		due = append(due, it)
	}

	if len(due) > 0 && st.Pushed == nil {
		st.Pushed = map[string]time.Time{}
	}

	for _, it := range due {
		st.Pushed[it.ID] = now
	}

	return due
}

// stuckItems are the roles that have stood waiting on their screens plugin.StuckAfter or more, as items that hold them up: a
// push says so, whatever the question (a permission prompt, AskUserQuestion, any dialog), and says it again every notify_again
// while the same wait lasts. The id is the wait's (role and the moment it began), so the next wait is pushed afresh.
func stuckItems(c *crew.Crew, views []shift.View, now time.Time) []todolist.Item {
	var out []todolist.Item

	for _, v := range views {
		if v.State != shift.PresenceUp || v.Status != "waiting" || v.Since.UnixMilli() <= 0 || now.Sub(v.Since) < plugin.StuckAfter {
			continue
		}

		out = append(out, todolist.Item{ID: "dialog:" + v.Role + ":" + strconv.FormatInt(v.Since.UnixMilli(), 10), Kind: "dialog",
			Role: v.Role, Blocks: v.Role, Created: v.Since,
			Named: "waits on its screen since " + v.Since.In(c.Location()).Format("Mon 15:04")})
	}

	return out
}

// pushText is a push in plain words: each item's id with the title someone gave it, else its kind, and the role it
// holds up; several in one message. Nothing else of an item leaves the machine: not its text, not a recommendation.
func pushText(items []todolist.Item) string {
	one := func(it todolist.Item) string {
		line := it.ID
		if it.Kind == "dialog" {
			// A role on a question on its screen: its name says it; the id is the state's.
			line = it.Role
		}

		switch {
		case strings.TrimSpace(it.Named) != "":
			line += " " + txt.Clip(oneLine(it.Named), 80)
		case it.Kind == "waiting":
			line += " task"
		default:
			line += " " + it.Kind
		}

		if it.Blocks != "" && it.Kind != "dialog" {
			line += " (blocks " + it.Blocks + ")"
		}

		return line
	}

	if len(items) == 1 {
		return "waits on you: " + one(items[0])
	}

	parts := make([]string, len(items))
	for i, it := range items {
		parts[i] = one(it)
	}

	return fmt.Sprintf("%d wait on you: %s", len(items), strings.Join(parts, "; "))
}

// withPushed sets each todo item's last push from the state.
func withPushed(items []todolist.Item, st *shift.State) {
	for i := range items {
		items[i].Pushed = st.Pushed[items[i].ID]
	}
}
