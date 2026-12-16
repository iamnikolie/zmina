package ledger

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/task"
)

// passSeat is a crew whose boss runs runtime: pass and so takes no task.
func passSeat(role string) string {
	if baseOf(role) == "boss" {
		return "boss runs runtime: pass"
	}

	return ""
}

// A task is never made for a seat that takes none: nothing is written, whoever files it.
func TestNoTaskIsMadeForASeatThatTakesNone(t *testing.T) {
	l, _ := fixture(t, "")
	l.Dispatcher, l.NoTask = "boss", passSeat

	for _, by := range []string{Hand, "ticker", "dev"} {
		_, err := l.New(NewTask{Role: "boss", Asked: "sweep the parked list", By: by})
		require.ErrorIs(t, err, ErrNoTaker, by)
		assert.EqualError(t, err, "boss runs runtime: pass", by)
	}

	all, err := l.Store.All()
	require.NoError(t, err)
	assert.Empty(t, all, "nothing is made")

	_, err = l.New(NewTask{Role: "dev", Asked: "fix the login", By: "boss"})
	require.NoError(t, err, "a seat that takes tasks")

	l.NoTask = nil
	_, err = l.New(NewTask{Role: "boss", Asked: "x", By: Hand})
	require.NoError(t, err, "a ledger told of no such seat makes it as before")
}

// A task is not handed to a seat that takes none, nor reopened at it; one it holds already is still noted, handed on and closed.
func TestNoTaskIsHandedToOrReopenedAtASeatThatTakesNone(t *testing.T) {
	l, _ := fixture(t, "")
	l.Dispatcher = "boss"

	held, err := l.New(NewTask{Role: "boss", Asked: "an old record", By: Hand})
	require.NoError(t, err)

	closed, err := l.New(NewTask{Role: "boss", Asked: "another old record", By: Hand})
	require.NoError(t, err)

	dev, err := l.New(NewTask{Role: "dev", Asked: "fix the login", By: Hand})
	require.NoError(t, err)

	l.NoTask = passSeat

	_, err = l.Set(closed.ID, Change{State: task.Dropped, Note: "not wanted", By: Hand})
	require.NoError(t, err)

	_, err = l.Set(dev.ID, Change{Role: "boss", By: Hand})
	require.ErrorIs(t, err, ErrNoTaker, "handed to it")

	got, err := l.Store.Get(dev.ID)
	require.NoError(t, err)
	assert.Equal(t, "dev", got.Role, "the task stays where it was")

	_, err = l.Set(closed.ID, Change{State: task.Open, By: Hand})
	require.ErrorIs(t, err, ErrNoTaker, "reopened at it")

	got, err = l.Store.Get(closed.ID)
	require.NoError(t, err)
	assert.Equal(t, task.Dropped, got.State)
	assert.NotNil(t, got.Closed, "a refusal must preserve the closure")

	got, err = l.Set(closed.ID, Change{State: task.Open, Role: "dev", By: Hand})
	require.NoError(t, err, "reopened at a seat that takes it")
	assert.Equal(t, "dev", got.Role)

	_, err = l.Set(held.ID, Change{Role: "boss", Note: "again", By: Hand})
	require.ErrorIs(t, err, ErrNoTaker, "an explicit role hands the task back even when unchanged")

	_, err = l.Set(held.ID, Change{Note: "still here", By: Hand})
	require.NoError(t, err, "a task it holds is noted")

	got, err = l.Set(held.ID, Change{Role: "dev", By: Hand})
	require.NoError(t, err, "and handed on")
	assert.Equal(t, "dev", got.Role)
}
