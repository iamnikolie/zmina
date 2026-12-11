package cmd

import (
	"io"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/doctor"
)

// zminaItems is the open items zmina made for the owner.
func zminaItems(t *testing.T, file string) []asks.Ask {
	t.Helper()

	var out []asks.Ask

	for _, it := range askStore(mustCrew(t, file)).Pending() {
		if it.By == "zmina housekeeping" {
			out = append(out, it)
		}
	}

	return out
}

// A login about to expire is one item on the owner's todo, from zmina, with the command that logs in again: not asked more than
// every few hours, never repeated while it lasts, and closed once the login holds. Never a line to the dispatcher.
func TestLoginBeatPutsAnExpiringLoginOnTheOwnersTodo(t *testing.T) {
	file := testCrew(t, "")
	a := &app{crew: file, out: io.Discard, err: io.Discard}
	c := mustCrew(t, file)

	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	login := doctor.Login{LoggedIn: true, LoginExpiresAt: now.Add(3 * 24 * time.Hour)}
	asked := 0

	loginRead = func(bin, namespace string) (doctor.Login, error) {
		asked++

		assert.Equal(t, c.Claude, bin)
		assert.Equal(t, c.Namespace, namespace)

		return login, nil
	}

	a.loginBeat(now)

	items := zminaItems(t, file)
	require.Len(t, items, 1)
	assert.Equal(t, "zmina", items[0].Role, "marked as zmina's own")
	assert.Equal(t, "login/"+c.Namespace, items[0].Cond)
	assert.Contains(t, items[0].Title, "The Claude login under ")
	assert.Contains(t, items[0].Title, " expires ")
	assert.Contains(t, items[0].Title, " Dec ")
	assert.Contains(t, items[0].Text, "To fix it, run: CLAUDE_CONFIG_DIR="+c.Namespace+" claude  (then type /login)")

	st, err := os.ReadFile(c.StateDir() + "/state.json")
	require.NoError(t, err)
	assert.NotContains(t, string(st), "the Claude login", "nothing is queued for the dispatcher")

	// Asked again only after loginEvery; a login that still expires adds nothing.
	a.loginBeat(now.Add(time.Hour))
	assert.Equal(t, 1, asked)

	a.loginBeat(now.Add(loginEvery + time.Minute))
	assert.Equal(t, 2, asked)
	require.Len(t, zminaItems(t, file), 1, "one open item for the condition")
	assert.Equal(t, items[0].ID, zminaItems(t, file)[0].ID)

	// A claude that cannot tell changes nothing.
	loginRead = func(string, string) (doctor.Login, error) { return doctor.Login{}, assert.AnError }

	a.loginBeat(now.Add(2*loginEvery + 2*time.Minute))
	require.Len(t, zminaItems(t, file), 1)

	// Logged in again, a month ahead: zmina closes the item.
	login = doctor.Login{LoggedIn: true, LoginExpiresAt: now.Add(30 * 24 * time.Hour)}
	loginRead = func(string, string) (doctor.Login, error) { return login, nil }

	a.loginBeat(now.Add(3*loginEvery + 3*time.Minute))
	assert.Empty(t, zminaItems(t, file))

	closed, err := askStore(mustCrew(t, file)).Get(items[0].ID)
	require.NoError(t, err)
	assert.Equal(t, asks.Done, closed.State)
	assert.Empty(t, closed.ClosedBy, "closed by zmina itself")
}

// No login at all is the same item, in its own words.
func TestLoginBeatSaysWhenThereIsNoLogin(t *testing.T) {
	file := testCrew(t, "")
	a := &app{crew: file, out: io.Discard, err: io.Discard}

	loginRead = func(string, string) (doctor.Login, error) { return doctor.Login{}, nil }

	a.loginBeat(time.Now())

	items := zminaItems(t, file)
	require.Len(t, items, 1)
	assert.Contains(t, items[0].Title, "Claude is not logged in under ")
	assert.Contains(t, items[0].Text, "a role of this crew starts on the login screen")
	assert.Contains(t, items[0].Text, "To fix it, run: CLAUDE_CONFIG_DIR=")
}

// A login with time left, or with no expiry, makes nothing.
func TestLoginBeatSaysNothingOfALoginThatHolds(t *testing.T) {
	file := testCrew(t, "")
	a := &app{crew: file, out: io.Discard, err: io.Discard}
	now := time.Now()

	loginRead = func(string, string) (doctor.Login, error) {
		return doctor.Login{LoggedIn: true, LoginExpiresAt: now.Add(60 * 24 * time.Hour)}, nil
	}

	a.loginBeat(now)
	assert.Empty(t, zminaItems(t, file))

	loginRead = func(string, string) (doctor.Login, error) { return doctor.Login{LoggedIn: true}, nil }

	a.loginBeat(now.Add(loginEvery + time.Minute))
	assert.Empty(t, zminaItems(t, file))
}
