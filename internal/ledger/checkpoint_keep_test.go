package ledger

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/task"
)

// checkpointed is a ledger with T-1 for dev and a checkpoint of it saved a minute ago, current (bound to the task's
// Updated, as zmina task checkpoint binds it); the clock has moved on since.
func checkpointed(t *testing.T, edit func(*task.Task)) (*Ledger, time.Time) {
	t.Helper()

	l, _ := fixture(t, "")
	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)
	l.Now = func() time.Time { return now }
	l.Dispatcher = "dispatcher"

	tk, err := l.New(NewTask{Role: "dev", Asked: "draw the logo"})
	require.NoError(t, err)

	saved := now.Add(time.Minute)
	tk.Checkpoint = &record.Ref{Task: tk.ID, Revision: "7b2b6944f4c7", At: saved}
	tk.Updated, tk.CheckpointTaskUpdated = saved, saved

	if edit != nil {
		edit(&tk)
	}

	require.NoError(t, l.Store.Put(tk))

	now = saved.Add(time.Second)

	return l, saved
}

func checkpointKept(t *testing.T, got task.Task) bool {
	t.Helper()

	return got.Checkpoint != nil && !got.CheckpointTaskUpdated.IsZero() && got.CheckpointTaskUpdated.Equal(got.Updated)
}

// The role writes its checkpoint and then, in the same breath, where it stands (task set open --note): the note is
// still the one a restart starts it from.
func TestCheckpointStaysCurrentThroughItsRolesOwnNoteOrState(t *testing.T) {
	for name, c := range map[string]Change{
		"note":                {Note: "checkpoint saved; next: the icons", By: "dev"},
		"open with a note":    {State: task.Open, Note: "checkpoint saved", By: "dev"},
		"waiting":             {State: task.Waiting, Note: "the owner's call on colours", By: "dev"},
		"waiting on a person": {State: task.Waiting, On: "alex", By: "dev"},
		"a ref added":         {Refs: []string{"acme/shop!3"}, Note: "MR opened", By: "dev"},
	} {
		t.Run(name, func(t *testing.T) {
			l, saved := checkpointed(t, nil)

			got, err := l.Set("1", c)
			require.NoError(t, err)
			assert.True(t, got.Updated.After(saved))
			assert.True(t, checkpointKept(t, got), "%+v", got)
		})
	}
}

// Any other change voids it as before: another role's, the dispatcher's, the owner's hand, and a change of more than the
// note and the state.
func TestCheckpointVoidedByAnyOtherChange(t *testing.T) {
	for name, c := range map[string]Change{
		"the dispatcher's note": {Note: "do the icons first", By: "dispatcher"},
		"the owner's hand":      {Note: "do the icons first", By: Hand},
		"another role":          {Note: "looked at it", By: "review"},
		"nobody named":          {Note: "x"},
		"a new role":            {Role: "review", By: "dev"},
		"a title with the note": {Note: "x", Title: "the logo, in blue", By: "dev"},
		"criteria":              {Criteria: &[]string{"blue"}, By: "dev"},
		"closed":                {State: task.Dropped, Note: "not needed", By: "dev"},
	} {
		t.Run(name, func(t *testing.T) {
			l, _ := checkpointed(t, nil)

			got, err := l.Set("1", c)
			require.NoError(t, err)
			assert.False(t, checkpointKept(t, got), "%+v", got)
		})
	}
}

// A checkpoint that was not current right before the change is not made current by it.
func TestCheckpointStaleBeforeStaysStale(t *testing.T) {
	for name, edit := range map[string]func(*task.Task){
		"changed after it":    func(tk *task.Task) { tk.Updated = tk.Updated.Add(time.Second / 2) },
		"its hand-out unread": func(tk *task.Task) { tk.HandoffIncomplete = true },
		"no checkpoint":       func(tk *task.Task) { tk.Checkpoint, tk.CheckpointTaskUpdated = nil, time.Time{} },
	} {
		t.Run(name, func(t *testing.T) {
			l, _ := checkpointed(t, edit)

			got, err := l.Set("1", Change{State: task.Open, Note: "x", By: "dev"})
			require.NoError(t, err)
			assert.False(t, checkpointKept(t, got), "%+v", got)
		})
	}
}

// A copy of a role (dev#2) that its packet went to holds the task as the role does; another copy does not.
func TestCheckpointKeptForTheCopyThatHoldsTheTask(t *testing.T) {
	handed := func(tk *task.Task) { tk.Delivery = &task.Delivery{ID: "pkt-a", Role: "dev#2", Gen: 1} }

	l, _ := checkpointed(t, handed)
	got, err := l.Set("1", Change{Note: "x", By: "dev#2"})
	require.NoError(t, err)
	assert.True(t, checkpointKept(t, got))

	l, _ = checkpointed(t, handed)
	got, err = l.Set("1", Change{Note: "x", By: "dev#3"})
	require.NoError(t, err)
	assert.False(t, checkpointKept(t, got))
}
