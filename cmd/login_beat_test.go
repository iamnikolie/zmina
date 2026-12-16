package cmd

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/doctor"
)

// zminaItems is the open items zmina made for the owner.
func zminaItems(t *testing.T, file string) []asks.Ask {
	t.Helper()

	var out []asks.Ask

	for _, it := range cli.AskStore(mustCrew(t, file)).Pending() {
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
	a := &app{App: &cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard}}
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

	// While the item waits it is asked every few minutes, not every few hours, so that it closes soon after the owner logs in;
	// a login that still expires adds nothing.
	a.loginBeat(now.Add(loginRecheck - time.Minute))
	assert.Equal(t, 1, asked, "not before the quarter hour")

	a.loginBeat(now.Add(loginRecheck + time.Minute))
	assert.Equal(t, 2, asked)
	require.Len(t, zminaItems(t, file), 1, "one open item for the condition")
	assert.Equal(t, items[0].ID, zminaItems(t, file)[0].ID)

	// A claude that cannot tell changes nothing, and does not slow the asking down.
	loginRead = func(string, string) (doctor.Login, error) { asked++; return doctor.Login{}, assert.AnError }

	a.loginBeat(now.Add(2*loginRecheck + 2*time.Minute))
	assert.Equal(t, 3, asked)
	require.Len(t, zminaItems(t, file), 1)

	// Logged in again, a month ahead: asked a quarter hour after, zmina closes the item.
	login = doctor.Login{LoggedIn: true, LoginExpiresAt: now.Add(30 * 24 * time.Hour)}
	loginRead = func(string, string) (doctor.Login, error) { asked++; return login, nil }

	a.loginBeat(now.Add(3*loginRecheck + 3*time.Minute))
	assert.Equal(t, 4, asked)
	assert.Empty(t, zminaItems(t, file))

	closed, err := cli.AskStore(mustCrew(t, file)).Get(items[0].ID)
	require.NoError(t, err)
	assert.Equal(t, asks.Done, closed.State)
	assert.Empty(t, closed.ClosedBy, "closed by zmina itself")

	// Nothing waits on the login any more: back to a few times a day.
	done := now.Add(3*loginRecheck + 3*time.Minute)

	a.loginBeat(done.Add(time.Hour))
	assert.Equal(t, 4, asked)

	a.loginBeat(done.Add(loginEvery + time.Minute))
	assert.Equal(t, 5, asked)
}

// Crews of one machine that run under one login see one condition: one item on the owner's todo, from the crew that took it first; it
// closes once the login holds, and a crew with another login has its own.
func TestLoginBeatOfCrewsUnderOneLoginMakesOneItem(t *testing.T) {
	file := testCrew(t, "")
	c := mustCrew(t, file)

	second := filepath.Join(os.Getenv("HOME"), ".zmina", "second", "crew.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(second), 0o700))
	require.NoError(t, os.WriteFile(second, []byte("name: second\nnamespace: "+c.Namespace+"\ndir: "+filepath.Dir(second)+
		"\nclaude: "+c.Claude+"\nremote_control: false\nroles:\n  dispatcher:\n    boot: hello\n"), 0o600))

	other := filepath.Join(os.Getenv("HOME"), ".zmina", "other", "crew.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(other), 0o700))
	require.NoError(t, os.WriteFile(other, []byte("name: other\nnamespace: "+c.Namespace+"-other\ndir: "+filepath.Dir(other)+
		"\nclaude: "+c.Claude+"\nremote_control: false\nroles:\n  dispatcher:\n    boot: hello\n"), 0o600))

	crews := []*app{
		{App: &cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard}},
		{App: &cli.App{CrewFile: second, Out: io.Discard, Err: io.Discard}},
		{App: &cli.App{CrewFile: other, Out: io.Discard, Err: io.Discard}},
	}
	files := []string{file, second, other}

	now := time.Now()
	login := doctor.Login{LoggedIn: true, LoginExpiresAt: now.Add(2 * 24 * time.Hour)}
	loginRead = func(string, string) (doctor.Login, error) { return login, nil }

	for i := range 3 {
		for _, a := range crews {
			a.loginBeat(now.Add(time.Duration(i) * (loginRecheck + time.Minute)))
		}
	}

	assert.Len(t, zminaItems(t, file), 1, "the crew that came first has it")
	assert.Empty(t, zminaItems(t, second), "the other under the same login has none")
	assert.Len(t, zminaItems(t, other), 1, "a crew under another login has its own")

	login = doctor.Login{LoggedIn: true, LoginExpiresAt: now.Add(60 * 24 * time.Hour)}

	for _, a := range crews {
		a.loginBeat(now.Add(4 * (loginRecheck + time.Minute)))
	}

	for _, f := range files {
		assert.Empty(t, zminaItems(t, f))
	}
}

// No login at all is the same item, in its own words.
func TestLoginBeatSaysWhenThereIsNoLogin(t *testing.T) {
	file := testCrew(t, "")
	a := &app{App: &cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard}}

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
	a := &app{App: &cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard}}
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

// crewUnderHome writes the crew file of a crew of this machine (~/.zmina/<name>/crew.yaml) that runs under the namespace.
func crewUnderHome(t *testing.T, name, namespace, claude string) string {
	t.Helper()

	file := filepath.Join(os.Getenv("HOME"), ".zmina", name, "crew.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o700))
	require.NoError(t, os.WriteFile(file, []byte("name: "+name+"\nnamespace: "+namespace+"\ndir: "+filepath.Dir(file)+
		"\nclaude: "+claude+"\nremote_control: false\nroles:\n  dispatcher:\n    boot: hello\n"), 0o600))

	return file
}

// The crew that holds the login's item stops: a crew under the same login that finds its own answer still fresh (its item waits for
// the next recheck) takes the duty over at once, raises it in the same beat, and closes the item the stopped crew left.
func TestLoginBeatRaisesAtOnceWhenTheDutyComesToACrewInItsSkippedBeat(t *testing.T) {
	probe := testCrew(t, "")
	c := mustCrew(t, probe)
	first := crewUnderHome(t, "first", c.Namespace, c.Claude)
	second := crewUnderHome(t, "second", c.Namespace, c.Claude)
	one, two := &app{App: &cli.App{CrewFile: first, Out: io.Discard, Err: io.Discard}}, &app{App: &cli.App{CrewFile: second, Out: io.Discard, Err: io.Discard}}

	now := time.Now()
	asked := 0
	loginRead = func(string, string) (doctor.Login, error) {
		asked++

		return doctor.Login{LoggedIn: true, LoginExpiresAt: now.Add(2 * 24 * time.Hour)}, nil
	}

	// Both ask; the first holds the item, the second knows the login is bad and has no item of its own.
	one.loginBeat(now)
	two.loginBeat(now)
	require.Len(t, zminaItems(t, first), 1)
	require.Empty(t, zminaItems(t, second))
	require.Equal(t, 2, asked)

	// The first stops. A few minutes on, the second's beat is inside its recheck: it still finds the duty come to it.
	ageDuties(t, cli.ClaimTTL+time.Minute)
	two.loginBeat(now.Add(5 * time.Minute))

	assert.Equal(t, 3, asked, "asked again, not left for the quarter hour")
	assert.Len(t, zminaItems(t, second), 1, "raised in that beat")
	assert.Empty(t, zminaItems(t, first), "and what the stopped crew left is closed")

	// Held now: its next beats within the recheck ask nothing and make nothing.
	two.loginBeat(now.Add(6 * time.Minute))
	assert.Equal(t, 3, asked)
	assert.Len(t, zminaItems(t, second), 1)
}
