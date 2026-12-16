package shift

import (
	"testing"

	"github.com/iamnikolie/zmina/internal/task"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPassDoesNotResumeOrRequeueAnOldHandoff(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	held, err := f.tk.Add(task.Task{Role: "dispatcher", Asked: "write the reply"}, *f.now)
	require.NoError(t, err)
	_, err = f.s.HandTask(held.Role, held)
	require.NoError(t, err)
	require.NoError(t, f.s.Queue(held.Role, "ordinary message"))
	rs := f.s.State.Role(held.Role)
	require.Len(t, rs.Inbox, 2)

	f.s.Crew.Roles[held.Role].Runtime = "pass"
	f.s.pruneTaskInbox(held.Role)
	assert.Equal(t, []string{"ordinary message"}, rs.Inbox)
	assert.Empty(t, f.s.heldTasks(held.Role), "no packet on a fresh start")
	require.Len(t, f.tk.Active(), 1, "the owner can still reassign the task")

	before := f.tk.list[0].Delivery
	_, err = f.s.HandTask(held.Role, held)
	require.ErrorContains(t, err, "takes no task")
	assert.Equal(t, before, f.tk.list[0].Delivery)
	assert.Equal(t, []string{"ordinary message"}, rs.Inbox)

	started, why := f.s.StartOnTask(held)
	assert.False(t, started)
	assert.Contains(t, why, "takes no task")
	assert.Empty(t, f.tm.starts)
}
