package shift

import (
	"fmt"
	"maps"
	"slices"
	"strings"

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
	// login their roles run under, the node's certificates. Only the crew holding it (Shift.Claim) raises the item; another that
	// has one of its own closes it. Empty: the crew's own.
	Claim string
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
	kept := true

	if c.Claim != "" && s.Claim != nil {
		var err error

		if kept, err = s.Claim(c.Claim); err != nil {
			s.warnHousekeeping("who keeps "+c.Claim+" is not known", err)

			return false, err
		}
	}

	all, _, err := s.Asks.Scan()
	if err != nil {
		s.warnHousekeeping("the todo does not read", err)

		return false, err
	}

	if !kept {
		s.closeKept(all, c)

		return false, nil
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

		if keep.Title != c.Title || keep.Text != text {
			keep.Title, keep.Text, keep.Updated = c.Title, text, s.Now()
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
		return false, nil
	}

	// The mark is written after the item: a beat that dies between the two finds the item next time and marks it.
	item, err := s.Asks.Add(asks.Ask{Kind: asks.Check, Role: housekeepingRole, By: housekeepingBy, Cond: c.Key,
		Title: c.Title, Text: text}, s.Now())
	if err != nil {
		s.warnHousekeeping("the item for "+c.Key+" was not written", err)

		return false, err
	}

	s.MarkNoted(mark)
	s.log("", "housekeeping", "", item.ID+": "+c.Title)

	return true, nil
}

// closeKept closes the open items this crew has for c, which another crew of the machine keeps now, and forgets that it said it, so
// that this crew raises it again if the duty comes back to it.
func (s *Shift) closeKept(all []asks.Ask, c Condition) {
	for _, a := range all {
		if a.By != housekeepingBy || a.Cond != c.Key || !a.Open() {
			continue
		}

		answer := "another crew of this machine keeps it; " + housekeepingClosed
		if _, err := s.Asks.Close(a.ID, asks.Done, answer, s.Now()); err != nil {
			s.warnHousekeeping("the item "+a.ID+" was not closed", err)

			continue
		}

		s.log("", "housekeeping-closed", "", a.ID+": "+a.Title+": "+answer)
	}

	delete(s.State.RecordNotified, housekeepingMark+c.Key)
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
