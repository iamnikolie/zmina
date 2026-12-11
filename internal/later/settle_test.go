package later

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/iamnikolie/zmina/internal/task"
)

// A parked task is settled once its item is done, dropped or taken here; an open item, one taken by a move to another node,
// and one that does not read leave it parked.
func TestSettledTasks(t *testing.T) {
	parked := func(id, item string) task.Task { return task.Task{ID: id, State: task.Parked, Later: item} }

	tasks := []task.Task{
		parked("T-1", "L-1"),
		parked("T-2", "l-2"),
		parked("T-3", "L-3"),
		parked("T-4", "L-4"),
		parked("T-5", "L-5"),
		parked("T-6", "L-9"),
		{ID: "T-7", State: task.Dropped, Later: "L-1"},
		parked("T-8", ""),
	}
	items := []Item{
		{ID: "L-1", State: Done},
		{ID: "L-2", State: Dropped},
		{ID: "L-3", State: Taken, Task: "T-2"},
		{ID: "L-4", State: Parked},
		{ID: "L-5", State: Taken, Task: "beta/T-9"},
	}

	got := SettledTasks(tasks, items)

	var ids []string
	for _, s := range got {
		ids = append(ids, s.Task.ID+":"+s.TakenAs())
	}

	assert.Equal(t, []string{"T-1:", "T-2:", "T-3:T-2"}, ids)
	assert.Equal(t, Dropped, got[1].Item.State)
}
