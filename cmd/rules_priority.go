package cmd

import (
	"fmt"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/shift"
)

// The priority rule's facts (which crew's held seat start goes first once memory is enough), gathered by zmina for the beat: this
// crew's rank: and the other crews of this machine that hold a start, each read from its own files as any command here reads them
// (its crew file, its state.json without its lock, its tasks). Only crews under ~/.zmina of this user are read: a crew another user
// runs on the machine is none this zmina can read, and is not ranked against.

// priorityFor is the priority rule as this crew's beat runs it; nil when the crew file sets the kind off (the default).
func priorityFor(c *crew.Crew) *shift.Priority {
	mode := priorityMode(c)
	if mode == crew.RuleOff {
		return nil
	}

	return &shift.Priority{Mode: mode, Crew: crewKeyAt(c.Path), Others: func(now time.Time) ([]rule.PriorityCrew, []string) {
		return priorityOthers(c.Path, now)
	}}
}

// priorityMode is the mode the priority rule acts in. This build acts on no kind's on: until the check that the owner's hand set it
// is in, on reads as shadow (doctor's rank line says so), and nothing is held back by the rule.
func priorityMode(c *crew.Crew) crew.RuleMode {
	if m := c.Rules.Mode(rule.KindPriority); m != crew.RuleOn {
		return m
	}

	return crew.RuleShadow
}

// priorityOthers is every other crew of this machine that holds a seat start now (shift.State.HoldsStart), with its rank and oldest
// waiting task, and the crews whose state could not be read. A crew file that does not load runs no beat, so it holds no start and is
// left out; so is a retired crew.
func priorityOthers(self string, now time.Time) (held []rule.PriorityCrew, unread []string) {
	for _, uc := range uiCrews("") {
		if samePath(uc.Path, self) {
			continue
		}

		c, err := crew.Load(uc.Path)
		if err != nil || c.IsRetired() {
			continue
		}

		st, err := shift.Read(c.StateDir())
		if err != nil {
			unread = append(unread, fmt.Sprintf("%s: %v", uc.Key, err))

			continue
		}

		if !st.HoldsStart(now) {
			continue
		}

		id, since := shift.WaitingTask(taskStore(c).Active(), st)
		held = append(held, rule.PriorityCrew{Crew: uc.Key, Rank: int(c.Rank), Task: id, Since: since})
	}

	return held, unread
}
