package ledger

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/task"
)

// leads is a crew where researcher (and its copies) works under research-lead.
func leads(role string) string {
	if baseOf(role) == "researcher" {
		return "research-lead"
	}

	return ""
}

// Only the lead (a copy of it, it on another node) or the owner files a worker's task; an ordinary role's tasks are filed by
// anyone, as before.
func TestOnlyTheLeadOrTheOwnerFilesAWorkersTask(t *testing.T) {
	l, _ := fixture(t, "")
	l.Dispatcher, l.Lead = "boss", leads

	for _, by := range []string{"boss", "dev", "researcher", "ticker", "zmina"} {
		_, err := l.New(NewTask{Role: "researcher#2", Asked: "read the papers", By: by})
		require.ErrorIs(t, err, ErrNotLead, by)
		assert.ErrorContains(t, err, "researcher works under research-lead, and "+by+" is not its lead: only research-lead "+
			"(or the owner) files its tasks", by)
	}

	all, err := l.Store.All()
	require.NoError(t, err)
	assert.Empty(t, all, "nothing is made")

	for _, by := range []string{"research-lead", "research-lead#2", "research-lead@node1", Hand, "ui"} {
		_, err := l.New(NewTask{Role: "researcher", Asked: "read the papers", By: by})
		require.NoError(t, err, by)
	}

	_, err = l.New(NewTask{Role: "dev", Asked: "fix the login", By: "boss"})
	require.NoError(t, err, "an ordinary role")

	l.Lead = nil
	_, err = l.New(NewTask{Role: "researcher", Asked: "read the papers", By: "boss"})
	require.NoError(t, err, "a ledger told of no leads files as before")
}

// Handing a task to a worker is filing work for it; moving it between the worker's copies is not.
func TestHandingATaskToAWorkerIsFilingIt(t *testing.T) {
	l, _ := fixture(t, "")
	l.Dispatcher, l.Lead = "boss", leads

	dev, err := l.New(NewTask{Role: "dev", Asked: "x", By: "boss"})
	require.NoError(t, err)

	_, err = l.Set(dev.ID, Change{Role: "researcher", By: "boss"})
	require.ErrorIs(t, err, ErrNotLead)

	got, err := l.Set(dev.ID, Change{Role: "researcher#2", By: "research-lead"})
	require.NoError(t, err)
	assert.Equal(t, "researcher#2", got.Role)

	got, err = l.Set(dev.ID, Change{Role: "researcher#3", By: "boss"})
	require.NoError(t, err, "from one copy to another of the same worker")
	assert.Equal(t, "researcher#3", got.Role)
}

// The worker never closes its own task, done or dropped, even forced; its lead and the owner do; any other change of the worker's
// is as before.
func TestTheWorkerDoesNotCloseItsOwnTask(t *testing.T) {
	l, _ := fixture(t, "")
	l.Dispatcher, l.Lead = "boss", leads

	tk, err := l.New(NewTask{Role: "researcher#2", Asked: "read the papers", By: "research-lead"})
	require.NoError(t, err)

	for _, by := range []string{"researcher#2", "researcher", "researcher#3"} {
		for _, st := range []task.State{task.Done, task.Dropped} {
			_, err := l.Set(tk.ID, Change{State: st, By: by, Force: true})
			assert.ErrorContains(t, err, tk.ID+" is research-lead's to close (researcher works under it): save your result, "+
				"zmina task result "+tk.ID+" --file <file>; research-lead accepts it with task done or sends it back", by, st)
		}
	}

	got, err := l.Set(tk.ID, Change{State: task.Waiting, By: "researcher#2", Note: "which year?"})
	require.NoError(t, err)
	assert.Equal(t, task.Waiting, got.State, "the worker still asks and notes")

	got, err = l.Set(tk.ID, Change{State: task.Done, By: "research-lead", Note: "accepted"})
	require.NoError(t, err)
	assert.Equal(t, task.Done, got.State)
	assert.Equal(t, "research-lead", got.Closed.By)

	got, err = l.Set(tk.ID, Change{State: task.Open, By: "research-lead", Note: "one more source"})
	require.NoError(t, err)
	assert.Equal(t, task.Open, got.State, "the lead sends it back")

	got, err = l.Set(tk.ID, Change{State: task.Dropped, By: Hand})
	require.NoError(t, err)
	assert.Equal(t, task.Dropped, got.State, "the owner's hand closes it too")

	dev, err := l.New(NewTask{Role: "dev", Asked: "x", By: "boss"})
	require.NoError(t, err)

	_, err = l.Set(dev.ID, Change{State: task.Done, By: "dev"})
	require.NoError(t, err, "an ordinary role closes its own task as before")
}

// No review is made of a worker's task: its lead judges it.
func TestNoReviewIsDueForAWorkersTask(t *testing.T) {
	l, _, _ := reviewFixture(t)
	l.Lead = leads

	tk, err := l.New(NewTask{Role: "researcher", Asked: "x", Repo: "api", Worktree: true, By: "research-lead"})
	require.NoError(t, err)

	got, err := l.Set(tk.ID, Change{State: task.Done, By: "research-lead"})
	require.NoError(t, err)
	assert.Nil(t, got.Closed.Review)
}

func TestByLead(t *testing.T) {
	for by, want := range map[string]bool{"lead": true, "lead#2": true, "lead@node1": true, "lead#2@node1": true, "leader": false,
		"dev": false, "": false, Hand: false} {
		assert.Equal(t, want, ByLead(by, "lead"), by)
	}

	assert.False(t, ByLead("", ""), "no lead: nobody acts as it")
}
