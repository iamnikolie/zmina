package cockpit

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

// A login about to expire is one item on the owner's todo, from zmina, with the command that logs in again: not asked more than
// every few hours, never repeated while it lasts, and closed once the login holds. Never a line to the dispatcher.
func TestLoginBeatPutsAnExpiringLoginOnTheOwnersTodo(t *testing.T) {
	file := testCrew(t, "")
	a := over(&cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard})
	c := mustCrew(t, file)

	// The beat's clock is the real one: the shift holds the duty on its own clock (s.Now), and a fixed date a week behind it
	// would have the hold forgotten as past its retention.
	now := time.Now().UTC().Truncate(time.Minute)
	login := doctor.Login{LoggedIn: true, LoginExpiresAt: now.Add(3 * 24 * time.Hour)}
	asked := 0

	LoginRead = func(bin, namespace string) (doctor.Login, error) {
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
	assert.Contains(t, items[0].Title, login.LoginExpiresAt.Local().Format(" 2 Jan "))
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
	LoginRead = func(string, string) (doctor.Login, error) { asked++; return doctor.Login{}, assert.AnError }

	a.loginBeat(now.Add(2*loginRecheck + 2*time.Minute))
	assert.Equal(t, 3, asked)
	require.Len(t, zminaItems(t, file), 1)

	// Logged in again, a month ahead: asked a quarter hour after, zmina closes the item.
	login = doctor.Login{LoggedIn: true, LoginExpiresAt: now.Add(30 * 24 * time.Hour)}
	LoginRead = func(string, string) (doctor.Login, error) { asked++; return login, nil }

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

	crews := []*area{
		overArea(&area{App: &cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard}}),
		overArea(&area{App: &cli.App{CrewFile: second, Out: io.Discard, Err: io.Discard}}),
		overArea(&area{App: &cli.App{CrewFile: other, Out: io.Discard, Err: io.Discard}}),
	}
	files := []string{file, second, other}

	now := time.Now()
	login := doctor.Login{LoggedIn: true, LoginExpiresAt: now.Add(2 * 24 * time.Hour)}
	LoginRead = func(string, string) (doctor.Login, error) { return login, nil }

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
	a := over(&cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard})

	LoginRead = func(string, string) (doctor.Login, error) { return doctor.Login{}, nil }

	a.loginBeat(time.Now())

	items := zminaItems(t, file)
	require.Len(t, items, 1)
	assert.Contains(t, items[0].Title, "Claude is not logged in under ")
	assert.Contains(t, items[0].Text, "a role of this crew starts on the login screen")
	assert.Contains(t, items[0].Text, "To fix it, run: CLAUDE_CONFIG_DIR=")
	assert.Equal(t, asks.Decide, items[0].Class, "the crew does nothing until he logs in: it reaches him at once")
}

// A week ahead the login only stands on the owner's todo. Within two days the same item is a decide, so that it reaches him at once
// and is told again: the roles stop when it runs out, and nobody but him can log in. A class he gave the item by hand is not taken
// back by a beat that finds the login further off.
func TestLoginBeatMakesALoginAboutToRunOutADecide(t *testing.T) {
	file := testCrew(t, "")
	a := over(&cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard})

	now := time.Now().UTC().Truncate(time.Minute)
	left := 3 * 24 * time.Hour

	LoginRead = func(string, string) (doctor.Login, error) {
		return doctor.Login{LoggedIn: true, LoginExpiresAt: now.Add(left)}, nil
	}

	a.loginBeat(now)

	items := zminaItems(t, file)
	require.Len(t, items, 1)
	assert.Empty(t, items[0].Class, "three days ahead it waits on the todo, as before")

	left = doctor.LoginSoon - time.Hour

	a.loginBeat(now.Add(loginRecheck + time.Minute))

	soon := zminaItems(t, file)
	require.Len(t, soon, 1)
	assert.Equal(t, items[0].ID, soon[0].ID, "the same item, not a second one")
	assert.Equal(t, asks.Decide, soon[0].Class)

	// The answer comes back with more time left (a clock that jumped, a login read late): the item keeps its class.
	left = 4 * 24 * time.Hour

	a.loginBeat(now.Add(2*loginRecheck + 2*time.Minute))

	kept := zminaItems(t, file)
	require.Len(t, kept, 1)
	assert.Equal(t, asks.Decide, kept[0].Class, "never lowered")
}

// A login with time left, or with no expiry, makes nothing.
func TestLoginBeatSaysNothingOfALoginThatHolds(t *testing.T) {
	file := testCrew(t, "")
	a := over(&cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard})
	now := time.Now()

	LoginRead = func(string, string) (doctor.Login, error) {
		return doctor.Login{LoggedIn: true, LoginExpiresAt: now.Add(60 * 24 * time.Hour)}, nil
	}

	a.loginBeat(now)
	assert.Empty(t, zminaItems(t, file))

	LoginRead = func(string, string) (doctor.Login, error) { return doctor.Login{LoggedIn: true}, nil }

	a.loginBeat(now.Add(loginEvery + time.Minute))
	assert.Empty(t, zminaItems(t, file))
}

// The crew that holds the login's item stops: a crew under the same login that finds its own answer still fresh (its item waits for
// the next recheck) takes the duty over at once, raises it in the same beat, and closes the item the stopped crew left.
func TestLoginBeatRaisesAtOnceWhenTheDutyComesToACrewInItsSkippedBeat(t *testing.T) {
	probe := testCrew(t, "")
	c := mustCrew(t, probe)
	first := crewUnderHome(t, "first", c.Namespace, c.Claude)
	second := crewUnderHome(t, "second", c.Namespace, c.Claude)
	one, two := over(&cli.App{CrewFile: first, Out: io.Discard, Err: io.Discard}), over(&cli.App{CrewFile: second, Out: io.Discard, Err: io.Discard})

	now := time.Now()
	asked := 0
	LoginRead = func(string, string) (doctor.Login, error) {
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
