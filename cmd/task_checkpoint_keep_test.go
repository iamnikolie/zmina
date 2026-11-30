package cmd

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/task"
)

// checkpointCurrent is what the restart reads a checkpoint by: bound to the task as it stands now.
func checkpointCurrent(tk task.Task) bool {
	return tk.Checkpoint != nil && tk.CheckpointTaskUpdated.Equal(tk.Updated)
}

// The holder saves its checkpoint and then says where it stands (task set open --note, waiting): its checkpoint stays the
// note a restart starts it from. The dispatcher's change after it voids it, as before.
func TestTaskSetByItsRoleKeepsTheCheckpoint(t *testing.T) {
	l := newLateCrew(t)

	asSession(t, "dev", "sess-new")

	_, _, err := zm(t, l.file, "task", "checkpoint", "1", "--file", l.body(t, "half the answer; next the sources"))
	require.NoError(t, err)
	require.True(t, checkpointCurrent(l.task(t)))

	saved := l.task(t).Updated

	_, _, err = zm(t, l.file, "task", "set", "1", "open", "--note", "checkpoint saved; next the sources")
	require.NoError(t, err)

	got := l.task(t)
	assert.True(t, got.Updated.After(saved))
	assert.True(t, checkpointCurrent(got), "its own note after its checkpoint")

	_, _, err = zm(t, l.file, "task", "set", "1", "waiting", "--note", "the owner's call on the sources")
	require.NoError(t, err)
	assert.True(t, checkpointCurrent(l.task(t)), "waiting, by itself")

	asSession(t, "dispatcher", "sess-dispatcher")

	_, _, err = zm(t, l.file, "task", "set", "1", "open", "--note", "go ahead with the sources")
	require.NoError(t, err)
	assert.False(t, checkpointCurrent(l.task(t)), "the dispatcher's change voids it")
}
