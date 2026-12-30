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
	assert.Equal(t, "a source tracker, from outside the crew", SetterWords(SourceBy("tracker"), "dev", "lead"))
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
