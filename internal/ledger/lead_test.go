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
			assert.ErrorContains(t, err, tk.ID+" is research-lead's to close (researcher works under research-lead): save your result, "+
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

// A worker's task handed out (a hand-out with a number) is closed by whoever filed it, the lead, from any session: its close is
// not the late report of the worker's, which another copy of the worker still is. The dispatcher, another role and another
// copy of the lead are refused, delivered or not; the owner closes it; a task the owner filed is the lead's to close too.
func TestOnlyTheFilerOrTheOwnerClosesAWorkersTaskHandedOut(t *testing.T) {
	l, _ := fixture(t, "")
	l.Dispatcher, l.Lead = "boss", leads

	handed := func(by string) task.Task {
		tk, err := l.New(NewTask{Role: "researcher#2", Asked: "read the papers", By: by})
		require.NoError(t, err)

		tk.Delivery = &task.Delivery{ID: "pkt-a", Role: "researcher#2", Gen: 1, Session: "sess-w", QueuedAt: handedAt}
		require.NoError(t, l.Store.Put(tk))

		return tk
	}

	closing := func(by string, st task.State) Change {
		return Change{State: st, By: by, Force: true, Caller: &Caller{By: by, Session: "sess-" + by, Work: true, Close: true}}
	}

	tk := handed("research-lead")

	for _, by := range []string{"boss", "dev", "research-lead#2", "research-lead@node1"} {
		for _, st := range []task.State{task.Done, task.Dropped} {
			_, err := l.Set(tk.ID, closing(by, st))
			require.ErrorIs(t, err, ErrNotFiler, by, st)
			assert.ErrorContains(t, err, tk.ID+" is research-lead's to close (researcher works under research-lead), and "+by+
				" is not who filed it: only research-lead or the owner closes it", by, st)
		}

		_, err := l.Set(tk.ID, Change{State: task.Done, By: by, Force: true})
		require.ErrorIs(t, err, ErrNotFiler, "undelivered or not, with no session: %s", by)
	}

	_, err := l.Set(tk.ID, closing("researcher#3", task.Done))
	require.ErrorIs(t, err, ErrLate, "another copy of the worker is late, as before")

	_, err = l.Set(tk.ID, Change{State: task.Done, By: "researcher#2", Force: true,
		Caller: &Caller{By: "researcher#2", Session: "sess-old", Work: true, Close: true}})
	require.ErrorIs(t, err, ErrLate, "a stale session of the worker is late, as before")

	_, err = l.Set(tk.ID, Change{State: task.Done, By: "researcher#2", Force: true,
		Caller: &Caller{By: "researcher#2", Session: "sess-w", Work: true, Close: true}})
	require.ErrorContains(t, err, "save your result", "the worker's own session does not close it")

	got, err := l.Set(tk.ID, closing("research-lead", task.Done))
	require.NoError(t, err, "the lead accepts its worker's result after the hand-out")
	assert.Equal(t, task.Done, got.State)
	assert.Equal(t, "research-lead", got.Closed.By)

	got, err = l.Set(handed("research-lead").ID, closing("research-lead", task.Dropped))
	require.NoError(t, err, "and drops it")
	assert.Equal(t, task.Dropped, got.State)

	got, err = l.Set(handed("research-lead").ID, Change{State: task.Done, By: Hand, Force: true})
	require.NoError(t, err, "the owner closes it")
	assert.Equal(t, task.Done, got.State)

	owners := handed(Hand)
	_, err = l.Set(owners.ID, closing("boss", task.Done))
	require.ErrorIs(t, err, ErrNotFiler, "the dispatcher does not close the owner's work for a worker")

	got, err = l.Set(owners.ID, closing("research-lead#2", task.Done))
	require.NoError(t, err, "the owner's work for a worker is its lead's to accept")
	assert.Equal(t, task.Done, got.State)

	far := handed("research-lead@node1")
	_, err = l.Set(far.ID, closing("research-lead", task.Done))
	require.ErrorIs(t, err, ErrNotFiler, "the lead here did not file what the lead on node1 did")

	got, err = l.Set(far.ID, Change{State: task.Done, By: "research-lead@node1", Force: true})
	require.NoError(t, err, "the filer on another node closes it, as its signed close does")
	assert.Equal(t, task.Done, got.State)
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
