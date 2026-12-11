package usage

import (
	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/task"
)

type formerKey struct{ group, session string }

// A role once called dev-2 and today's dev#2 can have the same Claude session name. The event log keeps
// dev-2 while the task store reads its conversations under was: as dev. Folding all old holds into dev would
// charge unrelated copies for each other's work. Join only a recorded conversation observed within that hold.
func formerHolds(c *crew.Crew, node string, tasks []task.Task, ledger cost.Ledger) map[formerKey][]cost.Hold {
	if len(c.Was()) == 0 {
		return nil
	}
	if node == "" {
		node = c.Here
	}
	home := realDir(c.Namespace)
	byTask := map[string][]task.Conversation{}
	for _, t := range tasks {
		byTask[t.ID] = t.Conversations
	}

	out := map[formerKey][]cost.Hold{}
	for _, h := range ledger.Holds {
		role := c.Canonical(h.Role)
		if role == h.Role || h.To.IsZero() {
			continue
		}
		for _, ref := range byTask[h.Task] {
			if ref.Runtime != "claude" || ref.Session == "" || ref.Role != role || ref.Crew != c.Name ||
				ref.CrewPath != c.Path || ref.Home != home || node != "" && ref.Node != node || !h.Covers(ref.LastObservedWork) {
				continue
			}
			k := formerKey{route.Base(role), ref.Session}
			out[k] = append(out[k], h)
		}
	}
	return out
}
