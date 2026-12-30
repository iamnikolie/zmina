package ledger

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/task"
)

// Who set a check is told against the role that does the task: its own role (or a copy of its seat) is the author, whatever else it is.
func TestSetterOf(t *testing.T) {
	for _, c := range []struct {
		by, role string
		want     Setter
	}{
		{"", "dev", SetByUnknown},
		{Hand, "dev", SetByOwner},
		{"dev", "dev", SetByAuthor},
		{"dev#2", "dev", SetByAuthor},
		{"dev", "dev#3", SetByAuthor},
		{"lead", "dev", SetByDispatcher},
		{"lead", "lead", SetByAuthor},
		{"ticker", "dev", SetByZmina},
		{"zmina", "dev", SetByZmina},
		{"scout errs", "dev", SetByCrewFile},
		{SourceBy("tracker"), "dev", SetBySource},
		{"source", "dev", SetByRole},
		{"qa", "dev", SetByRole},
		{"devops", "dev", SetByRole},
	} {
		assert.Equal(t, c.want, SetterOf(c.by, c.role, "lead"), "%s on %s", c.by, c.role)
	}

	assert.True(t, SelfSet("dev#2", "dev", "lead"))
	assert.False(t, SelfSet("lead", "dev", "lead"))
	assert.Equal(t, "the author (dev): self-set", SetterWords("dev", "dev", "lead"))
	assert.Equal(t, "the dispatcher (lead)", SetterWords("lead", "dev", "lead"))
	assert.Equal(t, "the owner", SetterWords(Hand, "dev", "lead"))
	assert.Equal(t, "the source tracker", SetterWords(SourceBy("tracker"), "dev", "lead"))
	assert.Equal(t, "nobody known (not kept)", SetterWords("", "dev", "lead"))
}

// The task keeps who set its criteria and its own check, as they stand: a new setter replaces the old, a clear takes it away.
func TestTheTaskKeepsWhoSetItsCriteriaAndCheck(t *testing.T) {
	l, _ := fixture(t, "")
	l.Dispatcher = "lead"

	tk, err := l.New(NewTask{Role: "dev", Asked: "x", Repo: "api", Worktree: true, By: "lead", Criteria: []string{"a"},
		Check: &donecheck.Spec{Run: "true"}})
	require.NoError(t, err)
	assert.Equal(t, "lead", tk.CriteriaBy)
	assert.Equal(t, "lead", tk.CheckBy)

	plain, err := l.New(NewTask{Role: "dev", Asked: "y", By: "lead"})
	require.NoError(t, err)
	assert.Empty(t, plain.CriteriaBy, "no criteria, no setter")
	assert.Empty(t, plain.CheckBy)

	scouted, err := l.New(NewTask{Role: "dev", Asked: "z", By: "ticker", Criteria: []string{"b"}, Scout: &task.Scout{Watch: "errs"}})
	require.NoError(t, err)
	assert.Equal(t, "scout errs", scouted.CriteriaBy, "a scout's criteria are the crew file's")

	mine := []string{"mine"}
	got, err := l.Set(tk.ID, Change{Criteria: &mine, By: "dev"})
	require.NoError(t, err)
	assert.Equal(t, "dev", got.CriteriaBy, "the role rewrote its own exam")
	assert.True(t, SelfSet(got.CriteriaBy, got.Role, l.Dispatcher))

	got, err = l.Set(tk.ID, Change{Check: &donecheck.Spec{Run: "make test"}, By: Hand})
	require.NoError(t, err)
	assert.Equal(t, Hand, got.CheckBy)

	none := []string{}
	got, err = l.Set(tk.ID, Change{Criteria: &none, ClearCheck: true, By: Hand})
	require.NoError(t, err)
	assert.Empty(t, got.CriteriaBy)
	assert.Empty(t, got.CheckBy)

	stored, err := l.Store.Get(tk.ID)
	require.NoError(t, err)
	assert.Empty(t, stored.CriteriaBy)
	assert.Empty(t, stored.CheckBy)
}

// Work a source brought is the lead's to close once a worker has it: the source is a plugin, and closes nothing.
func TestALeadClosesASourcesWork(t *testing.T) {
	l, _ := fixture(t, "")
	l.Lead = func(role string) string {
		if role == "dev" {
			return "boss"
		}

		return ""
	}

	tk := task.Task{ID: "T-1", Role: "dev", By: SourceBy("tracker"), State: task.Open}
	assert.True(t, l.mayClose(tk, "boss"))
	assert.False(t, l.mayClose(tk, "dev"), "never the worker itself")
	assert.False(t, l.mayClose(tk, "qa"))
	assert.True(t, l.mayClose(tk, SourceBy("tracker")), "it calls its own item off")
	assert.False(t, l.mayClose(tk, SourceBy("other")))
	assert.Equal(t, "boss", l.closerOf(tk))
}

// A source orders as the owner does: its criteria and check are taken with its task; it sets no check on a task that is there.
func TestASourceSetsItsTasksChecks(t *testing.T) {
	l, _ := fixture(t, "")

	tk, err := l.New(NewTask{Role: "dev", Asked: "x", By: SourceBy("tracker"), Criteria: []string{"a"}, Source: &task.Source{Plugin: "tracker", ID: "REC-1"}})
	require.NoError(t, err)
	assert.Equal(t, SetBySource, SetterOf(tk.CriteriaBy, tk.Role, "lead"))
	assert.Equal(t, SetBySource, SetterOf(tk.By, tk.Role, "lead"))

	_, err = l.cleanCheck(donecheck.Spec{Run: "true"}, SourceBy("tracker"), true)
	require.NoError(t, err)
	_, err = l.Set(tk.ID, Change{Check: &donecheck.Spec{Run: "true"}, By: SourceBy("tracker")})
	require.ErrorIs(t, err, ErrCheckSetter)
}
