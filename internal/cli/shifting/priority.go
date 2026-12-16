package shifting

import (
	"fmt"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/shift"
)

// PriorityFor is the priority rule as this crew's beat runs it; nil when the crew file sets the kind off (the default).
func PriorityFor(c *crew.Crew) *shift.Priority {
	mode := cli.PriorityMode(c)
	if mode == crew.RuleOff {
		return nil
	}

	return &shift.Priority{Mode: mode, Crew: cli.CrewKeyAt(c.Path), Others: func(now time.Time) ([]rule.PriorityCrew, []string) {
		return PriorityOthers(c.Path, now)
	}}
}

// PriorityOthers is every other crew of this machine that holds a seat start now (shift.State.HoldsStart), with its rank and oldest
// waiting task, and the crews whose state could not be read. A crew file that does not load runs no beat, so it holds no start and is
// left out; so is a retired crew.
func PriorityOthers(self string, now time.Time) (held []rule.PriorityCrew, unread []string) {
	for _, uc := range localnode.LocalCrews("") {
		if cli.SamePath(uc.Path, self) {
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

		id, since := shift.WaitingTask(cli.TaskStore(c).Active(), st)
		held = append(held, rule.PriorityCrew{Crew: uc.Key, Rank: int(c.Rank), Task: id, Since: since})
	}

	return held, unread
}
