package later

import (
	"github.com/iamnikolie/zmina/internal/task"
)

// Settled is a parked task whose item is closed: the item was done, dropped, or taken as another task here, so the task waits
// on nothing any more.
type Settled struct {
	Task task.Task
	Item Item
}

// TakenAs is the task of this ledger the item was taken as, "" when it was done or dropped.
func (s Settled) TakenAs() string {
	if s.Item.State == Taken {
		return s.Item.Task
	}

	return ""
}

// SettledTasks is the parked tasks whose item is closed, in the order of tasks. An item taken by a task of another node (a
// move: "beta/T-9") leaves its task parked, as the move keeps it; an item that does not read, or is still open, leaves it too.
func SettledTasks(tasks []task.Task, items []Item) []Settled {
	byID := make(map[string]Item, len(items))
	for _, it := range items {
		byID[it.ID] = it
	}

	var out []Settled

	for _, t := range tasks {
		if t.State != task.Parked || t.Later == "" {
			continue
		}

		it, ok := byID[Normalize(t.Later)]
		if !ok || it.Open() {
			continue
		}

		if it.State == Taken && !task.ValidID(it.Task) {
			continue
		}

		out = append(out, Settled{Task: t, Item: it})
	}

	return out
}
