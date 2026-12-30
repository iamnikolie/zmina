package plugin

import (
	"sort"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
)

// MaxPerBeat is the most events one plugin gets in one beat; the rest wait for the next.
const MaxPerBeat = 10

// ThingClass is what a thing is: an item on the owner's todo, or a question on a role's screen.
type ThingClass int

// The classes of a thing.
const (
	ItemThing ThingClass = iota
	DialogThing
)

// Thing is something open now that a plugin may be told of. Key is its name in the ledger (ItemKey, DialogKey).
type Thing struct {
	Key, ID string
	Class   ThingClass
	Opened  time.Time
	Role    string
	// Blocking: it holds a role up. Reminder: it is a reminder ringing or a parked item back.
	Blocking, Reminder bool
	// AskClass is an ask's class: decide (told again after a day and after three days while unanswered, Again), look (not
	// told again: the owner's digest shows it), or "" (unclassed, a reminder, a task, a dialog). A thing told of whose
	// class changes since is told once more at once, with its new class.
	AskClass string
	// Source is the item the thing's task was made of, nil for a task of the crew's own.
	Source *SourceRef
	// Plain: the ask's owner-language text is made. One told before it was is told once more when it is, the same id.
	Plain bool
}

// plainCame reports whether a thing told without its owner-language text has it now: it is told again at once.
func plainCame(t Thing, e *Entry) bool {
	return !e.Dropped && t.Plain && !e.Plain
}

// decides reports whether the thing is an ask of the class decide.
func (t Thing) decides() bool { return t.AskClass == "decide" }

// reclassed reports whether a thing told of has another class now than it was told with: it is told again at once.
func reclassed(t Thing, e *Entry) bool {
	return !e.Dropped && t.AskClass != "" && t.AskClass != e.Class
}

// Again is how long an unanswered decide waits after it was last told before it is told once more: a day after the
// first time, then two more days. Then it is not told again: it stays on the todo, first in the owner's digest.
var Again = [...]time.Duration{24 * time.Hour, 2 * 24 * time.Hour}

// repeatDue reports whether a thing told of is to be told once more now, as an unanswered decide is.
func repeatDue(t Thing, e *Entry, now time.Time) bool {
	return t.decides() && !e.Dropped && e.Repeats < len(Again) && !e.Told.IsZero() && now.Sub(e.Told) >= Again[e.Repeats]-Jitter
}

// Due is one event to send. A new one has no Line (the caller builds it from the thing); a retry or the answered of an
// entry that closed carries what it needs. Entry is what the ledger keeps of the thing.
type Due struct {
	Key   string
	Kind  string
	Entry Entry
	// Retry is the event as it was built and failed; nil for a new one.
	Retry *Queued
}

// QueueKey is the key the event waits under when its run fails: the thing's, or the closing's for an answered.
func (d Due) QueueKey() string {
	if d.Kind == Answered {
		return ClosingKey(d.Key)
	}

	return d.Key
}

// Inputs is what a plan is made of.
type Inputs struct {
	Plugin crew.Plugin
	State  *State
	// Things are what is open now. A thing told of that is not among them has ended, unless Gaps says the look could not see
	// it (a file did not read, a screen could not be seen): then it is neither judged ended nor forgotten.
	Things []Thing
	Gaps   Gaps
	Now    time.Time
	// OwnerActive is when the owner was last at the machine (zero: unknown), asked for only when it can matter.
	OwnerActive func() time.Time
}

// Plan is what a beat does for one plugin: events to send in order, queued events no longer wanted, and entries to close
// without an event (the plugin takes no answered).
type Plan struct {
	Send   []Due
	Cancel []string
	Settle []string
}

// Make plans a beat for one plugin: the events waiting for a retry that are due, then the answered of what ended (before the
// new ones, so that a task that waits on the owner a second time, which has the same id, is closed before it is opened
// again), then the new ones (a blocking item first, then oldest first), an unanswered decision told again among them (Again) — at
// most MaxPerBeat in all. A new event is held while the owner
// was at the machine within the plugin's quiet_when_active, and one of a question on a role's screen until it has stood
// dialog_after; it goes when the span has passed if it is still open, so what the owner answered at the keyboard never
// pages. An answered is never held.
func Make(in Inputs) Plan {
	var p Plan

	st, pl := in.State, in.Plugin
	open := map[string]Thing{}

	for _, t := range in.Things {
		open[t.Key] = t
	}

	// Events that failed and wait: due ones go again as they were built, unless what they are about has ended meanwhile
	// (then the plugin was never told, and is not to be).
	for _, q := range st.Queue {
		if q.Next.After(in.Now) {
			continue
		}

		if q.Event != Answered && !in.Gaps.Hides(q.Entry) {
			if _, ok := open[q.Key]; !ok {
				p.Cancel = append(p.Cancel, q.Key)

				continue
			}
		}

		q := q
		p.Send = append(p.Send, Due{Key: keyOf(q), Kind: q.Event, Entry: q.Entry, Retry: &q})
	}

	// What ended: the plugin is told, once, if it takes answered and was told of it. A question on a screen that was replaced by
	// another stand of the session has ended too, whatever its words.
	var ended []string

	for key, e := range st.Told {
		if e.Dropped || !e.Closed.IsZero() || in.Gaps.Hides(*e) {
			continue
		}

		if t, still := open[key]; still && sameStand(t, *e) {
			continue
		}

		if _, waiting := st.queued(ClosingKey(key)); waiting {
			continue
		}

		ended = append(ended, key)
	}

	sort.Strings(ended)

	for _, key := range ended {
		if !takes(pl, Answered, st.Told[key].Source) {
			p.Settle = append(p.Settle, key)

			continue
		}

		p.Send = append(p.Send, Due{Key: key, Kind: Answered, Entry: *st.Told[key]})
	}

	var fresh []Due

	var active time.Time

	asked := false
	quiet := pl.QuietD()

	// A push is held while the owner is at the machine, but not for ever: once it has waited the span, it goes whatever he does.
	held := func(since time.Time) bool {
		if quiet <= 0 || !since.IsZero() && in.Now.Sub(since) >= quiet {
			return false
		}

		if !asked {
			asked = true
			if in.OwnerActive != nil {
				active = in.OwnerActive()
			}
		}

		return !active.IsZero() && in.Now.Sub(active) < quiet
	}

	for _, t := range in.Things {
		// Told, and open to the plugin still: nothing more — but an ask that then holds a role up is told once more, as blocking.
		// A dropped one that has been given its one more go is told again. A question on a screen that was told and closed, and is
		// on the screen again, is a new question: the same words, another time.
		kind := KindFor(pl, t)
		revived := false
		repeats := 0

		if e, told := st.Told[t.Key]; told && e.Closed.IsZero() {
			switch {
			case e.Dropped && e.Revive:
				revived = true
			case !e.Dropped && e.Kind == Ask && kind == Blocking && !e.Escalated:
				repeats = e.Repeats
			case reclassed(t, e):
				// Made a decide (or a look) since it was told: told again now, as what it is, with the repeats it had.
				repeats = e.Repeats
			case plainCame(t, e):
				// Its text for the owner came: told again, the same id with the repeats it had.
				repeats = e.Repeats
			case repeatDue(t, e, in.Now):
				// Unanswered for a day, or a week: told once more, the same id with its repeat.
				repeats = e.Repeats + 1
			default:
				continue
			}
		}

		if _, waiting := st.queued(t.Key); waiting {
			continue
		}

		if kind == "" {
			continue
		}

		since := t.Opened

		switch {
		case t.Class == DialogThing:
			sight := st.Seen[t.Key]
			if in.Now.Sub(sight.First) < pl.DialogAfterD()-Jitter {
				continue
			}

			since = sight.First
		case kind != Blocking && t.Opened.Before(st.Since):
			// Open before the plugin was first looked at: not new to it, unless it holds a role up.
			continue
		}

		if held(since) {
			continue
		}

		fresh = append(fresh, Due{Key: t.Key, Kind: kind, Entry: Entry{ID: t.ID, Kind: kind, Role: t.Role, Opened: t.Opened,
			Revived: revived, Escalated: kind == Blocking && st.Told[t.Key] != nil, Repeats: repeats, Class: t.AskClass, Plain: t.Plain, Source: t.Source}})
	}

	byKey := map[string]Thing{}
	for _, t := range in.Things {
		byKey[t.Key] = t
	}

	sort.SliceStable(fresh, func(i, j int) bool {
		a, b := fresh[i], fresh[j]
		if (a.Kind == Blocking) != (b.Kind == Blocking) {
			return a.Kind == Blocking
		}

		return byKey[a.Key].Opened.Before(byKey[b.Key].Opened)
	})

	p.Send = append(p.Send, fresh...)

	if len(p.Send) > MaxPerBeat {
		p.Send = p.Send[:MaxPerBeat]
	}

	return p
}

// sameStand reports whether a thing is the one an entry was made for: a question on a screen is a new one when the session's
// wait began again, whatever its words.
func sameStand(t Thing, e Entry) bool {
	return t.Class != DialogThing || t.Opened.IsZero() || e.Opened.IsZero() || t.Opened.Equal(e.Opened)
}

// keyOf is the thing's key of a queued event: the closing key is the queue's name for an answered, the thing's is under it.
func keyOf(q Queued) string {
	if q.Event == Answered {
		return q.Key[len("closing:"):]
	}

	return q.Key
}

// takes reports whether the plugin is told of an event of a thing: what it takes of the whole crew, and, of the tasks its own
// source brought, what source.on names too.
func takes(p crew.Plugin, event string, src *SourceRef) bool {
	if src != nil && src.Plugin == p.Name {
		return p.TakesOwn(event)
	}

	return p.Takes(event)
}

// KindFor is the event a thing goes to the plugin as, "" for none: a reminder as reminder when the plugin takes it, an item
// that holds a role up as blocking when it takes that, else as ask; a dialog as dialog.
func KindFor(p crew.Plugin, t Thing) string {
	if t.Class == DialogThing {
		if takes(p, Dialog, t.Source) {
			return Dialog
		}

		return ""
	}

	switch {
	case t.Reminder && takes(p, Reminder, t.Source):
		return Reminder
	case t.Blocking && takes(p, Blocking, t.Source):
		return Blocking
	case takes(p, Ask, t.Source):
		return Ask
	}

	return ""
}
