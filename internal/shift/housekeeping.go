package shift

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
)

// zmina's own housekeeping (a clone behind its remote, a login about to expire, hooks left from an older zmina) is the owner's
// to fix or zmina's: it never goes to the dispatcher, whose model would decide the same thing again and again. Each such
// condition is one item on the owner's todo, made by zmina, carrying the command that fixes it:
//
//   - Raise makes it, or updates its words when it is open already: one open item for each condition.
//   - Settle closes the items of conditions that no longer hold, and forgets them, so that one that comes back is raised again.
//   - An item the owner closes while the condition lasts is not raised again: it was said once.
//
// The condition's key stays while the same thing lasts (never a count, a time or its words); RecordNotified keeps which
// conditions were raised, as for a note told once.

const (
	// housekeepingBy is who files these items: with Role "zmina" it marks them as zmina's own.
	housekeepingBy = "zmina housekeeping"
	// housekeepingRole is the Role of such an item.
	housekeepingRole = "zmina"
	// housekeepingMark prefixes the RecordNotified key of a raised condition.
	housekeepingMark = "housekeeping/"
	// housekeepingClosed ends the answer of an item zmina closed because its condition cleared.
	housekeepingClosed = "zmina closed it"
)

// Condition is something zmina found that waits on the owner.
type Condition struct {
	// Key is the condition: the same while the same thing lasts, whatever the words say.
	Key string
	// Title is the item in a few words, Text what is going on in plain words, Fix the command that fixes it.
	Title, Text, Fix string
	// Claim names a duty that the crews of one machine share, when they all see the same thing: a clone their files lie in, a
	// folder of settings two of them use, a login their roles run under, the node's certificates. Only the crew holding it
	// (Shift.Duties) raises the item; another that has one of its own closes it. Empty: the crew's own. The key tells what the
	// condition is about (the clone, the folder), so that one crew's item is never taken for another's.
	Claim string
	// Class makes the item a decide when only the owner can settle it and it cannot wait for him to read his todo: it reaches
	// him at once, and is told again. Empty: unclassed, as every item zmina makes itself was. An open item is raised to the
	// class when the condition takes one while it lasts, and never lowered: the owner may have classed it by hand.
	Class asks.Class
}

// Duties is the machine's: which of its crews holds a duty, what the owner closed while a condition lasts, and the items a crew that
// held a duty before left in its own todo. The ticker's is internal/duty over ~/.zmina.
type Duties interface {
	// Hold says whether this crew holds the duty, renewing its hold when it does. An error says nothing of who does.
	Hold(duty string) (kept bool, err error)
	// OwnerClosed says whether the owner closed the item of cond while the condition lasts (NoteOwnerClosed): a crew that takes
	// the duty over does not make it again.
	OwnerClosed(cond string) (bool, error)
	NoteOwnerClosed(cond string) error
	// Reopen forgets it: the condition cleared.
	Reopen(cond string) error
	// Release closes the open items of cond that another crew of this machine made while it held the duty, and forgets its
	// mark. It leaves a crew it cannot reach without waiting (its state is locked): that crew's own beat closes its item.
	Release(cond string)
}

// text is the item's words: what is going on, then the command.
func (c Condition) text() string {
	if c.Fix == "" {
		return c.Text
	}

	return c.Text + "\n\nTo fix it, run: " + c.Fix
}

// HasTodo says whether housekeeping can reach the owner's todo; a shift without one says it to the dispatcher instead.
func (s *Shift) HasTodo() bool { return s.Asks != nil }

// Raise puts c on the owner's todo: made when no item of its key is open and none was made while the condition lasts, its words
// updated when the open one says something else. It reports whether an item was made. A todo that cannot be read or written
// is warned of and returned: the condition is raised again by the next beat, and a caller that tells it only once says it another way.
func (s *Shift) Raise(c Condition) (made bool, err error) {
	if s.Asks == nil || c.Key == "" {
		return false, nil
	}

	// A duty the machine's crews share has one holder; whether this is it is asked first, so that a crew that cannot tell raises
	// nothing and closes nothing.
	shared := c.Claim != "" && s.Duties != nil

	if shared {
		kept, err := s.Duties.Hold(c.Claim)
		if err != nil {
			s.warnHousekeeping("who keeps "+c.Claim+" is not known", err)

			return false, err
		}

		if !kept {
			all, _, err := s.Asks.Scan()
			if err != nil {
				s.warnHousekeeping("the todo does not read", err)

				return false, err
			}

			s.closeKept(all, c)

			return false, nil
		}
	}

	all, _, err := s.Asks.Scan()
	if err != nil {
		s.warnHousekeeping("the todo does not read", err)

		return false, err
	}

	mark := housekeepingMark + c.Key
	text := c.text()

	var open []asks.Ask

	for _, a := range all {
		if a.By == housekeepingBy && a.Cond == c.Key && a.Open() {
			open = append(open, a)
		}
	}

	if len(open) > 0 {
		keep := open[0]

		class := keep.Class
		if c.Class != "" {
			class = c.Class
		}

		if keep.Title != c.Title || keep.Text != text || keep.Class != class {
			keep.Title, keep.Text, keep.Class, keep.Updated = c.Title, text, class, s.Now()
			if err := s.Asks.Put(keep); err != nil {
				s.warnHousekeeping("the item "+keep.ID+" was not updated", err)

				return false, err
			}
		}

		// One open item for a condition: a second one (two beats raced) is closed.
		for _, extra := range open[1:] {
			_, _ = s.Asks.Close(extra.ID, asks.Done, "the same as "+keep.ID+"; "+housekeepingClosed, s.Now())
		}

		s.MarkNoted(mark)

		return false, nil
	}

	if s.State.RecordNotified[mark] {
		// Told, and nothing open: the owner closed it while the condition lasts. A crew that takes the duty over is told so.
		if shared {
			if err := s.Duties.NoteOwnerClosed(c.Key); err != nil {
				s.warnHousekeeping("what the owner closed is not kept for "+c.Key, err)
			}
		}

		return false, nil
	}

	if shared {
		// The first time this crew has this condition: what a crew that held the duty before left in its own todo is closed, and
		// what the owner closed of it stays closed.
		s.Duties.Release(c.Key)

		closed, err := s.Duties.OwnerClosed(c.Key)
		if err != nil {
			s.warnHousekeeping("what the owner closed is not known for "+c.Key, err)

			return false, err
		}

		if closed {
			s.MarkNoted(mark)

			return false, nil
		}
	}

	// The mark is written after the item: a beat that dies between the two finds the item next time and marks it.
	item, err := s.Asks.Add(asks.Ask{Kind: asks.Check, Role: housekeepingRole, By: housekeepingBy, Cond: c.Key,
		Title: c.Title, Text: text, Class: c.Class}, s.Now())
	if err != nil {
		s.warnHousekeeping("the item for "+c.Key+" was not written", err)

		return false, err
	}

	s.MarkNoted(mark)
	s.log("", "housekeeping", "", item.ID+": "+c.Title)

	return true, nil
}

// closeKept closes the open items this crew has for c, which another crew of the machine keeps now, and forgets that it said it, so
// that this crew raises it again if the duty comes back to it. An item the owner had closed is told to the crew that keeps the duty.
func (s *Shift) closeKept(all []asks.Ask, c Condition) {
	mark := housekeepingMark + c.Key
	opened := false

	for _, a := range all {
		if a.By != housekeepingBy || a.Cond != c.Key || !a.Open() {
			continue
		}

		opened = true

		answer := "another crew of this machine keeps it; " + housekeepingClosed
		if _, err := s.Asks.Close(a.ID, asks.Done, answer, s.Now()); err != nil {
			s.warnHousekeeping("the item "+a.ID+" was not closed", err)

			continue
		}

		s.log("", "housekeeping-closed", "", a.ID+": "+a.Title+": "+answer)
	}

	// Told, and nothing was open: the owner closed it. The crew that keeps the duty now has no mark of ours.
	if !opened && s.State.RecordNotified[mark] {
		if err := s.Duties.NoteOwnerClosed(c.Key); err != nil {
			s.warnHousekeeping("what the owner closed is not kept for "+c.Key, err)
		}
	}

	delete(s.State.RecordNotified, mark)
}

// Yield closes in the todo of another crew, whose state is st, the open items of cond that crew's housekeeping made, and forgets
// its mark: the crew that holds the duty now has the condition, and its item is the owner's. It says which it closed. A crew that
// is not asked to hold the duty any more is left as it was when its todo does not read.
func Yield(store *asks.Store, st *State, cond string, now time.Time) (closed []asks.Ask, err error) {
	all, _, err := store.Scan()
	if err != nil {
		return nil, err
	}

	for _, a := range all {
		if a.By != housekeepingBy || a.Cond != cond || !a.Open() {
			continue
		}

		done, err := store.Close(a.ID, asks.Done, "another crew of this machine keeps it now; "+housekeepingClosed, now)
		if err != nil {
			return closed, err
		}

		closed = append(closed, done)
	}

	delete(st.RecordNotified, housekeepingMark+cond)

	return closed, nil
}

// Settle closes the items of the conditions under prefix that still(key) says no more to, and forgets them. A caller that could
// not tell whether a condition holds (a git that did not answer) does not call it: only a definite "no" closes an item.
func (s *Shift) Settle(prefix string, still func(key string) bool, why string) (closed []string) {
	if s.Asks == nil {
		return nil
	}

	// Nothing was raised under prefix while it lasts: the todo has nothing to close, and is not read for it every beat.
	if !slices.ContainsFunc(slices.Collect(maps.Keys(s.State.RecordNotified)), func(k string) bool {
		return strings.HasPrefix(k, housekeepingMark+prefix)
	}) {
		return nil
	}

	all, _, err := s.Asks.Scan()
	if err != nil {
		s.warnHousekeeping("the todo does not read", err)

		return nil
	}

	for _, a := range all {
		if a.By != housekeepingBy || !a.Open() || !strings.HasPrefix(a.Cond, prefix) || still(a.Cond) {
			continue
		}

		answer := housekeepingClosed
		if why != "" {
			answer = why + "; " + housekeepingClosed
		}

		if _, err := s.Asks.Close(a.ID, asks.Done, answer, s.Now()); err != nil {
			s.warnHousekeeping("the item "+a.ID+" was not closed", err)

			continue
		}

		closed = append(closed, a.ID)
		s.log("", "housekeeping-closed", "", a.ID+": "+a.Title+": "+answer)
	}

	for _, k := range slices.Sorted(maps.Keys(s.State.RecordNotified)) {
		if cond, ok := strings.CutPrefix(k, housekeepingMark); ok && strings.HasPrefix(cond, prefix) && !still(cond) {
			delete(s.State.RecordNotified, k)

			// What the owner closed while it lasted is forgotten with it: if it comes back, it is a new item.
			if s.Duties != nil {
				if err := s.Duties.Reopen(cond); err != nil {
					s.warnHousekeeping("what the owner closed is not forgotten for "+cond, err)
				}
			}
		}
	}

	return closed
}

// warnHousekeeping says that the todo could not be kept as it should.
func (s *Shift) warnHousekeeping(what string, err error) {
	if s.Warn != nil {
		s.Warn(fmt.Errorf("housekeeping: %s: %w", what, err))
	}
}
