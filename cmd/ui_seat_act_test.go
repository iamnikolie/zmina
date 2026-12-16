package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/cockpit"
	"github.com/iamnikolie/zmina/internal/shift"
)

// seatActCrew is a crew file with dev, three instances of it, and ops, an ordinary role, served by a cockpit; call posts a body to
// api/seat the way the page does and answers the status and the text.
func seatActCrew(t *testing.T) (file string, call func(body string) (int, string)) {
	t.Helper()

	file = testCrew(t, "  dev:\n    instances: 3\n  ops: {}\n")
	t.Setenv("ZMINA_CREW", file)

	srv, _ := uiServer(t, true, "")

	return file, func(body string) (int, string) {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/seat", strings.NewReader(body))
		req.Header.Set("X-Zmina", "1")

		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)

		defer func() { _ = resp.Body.Close() }()

		raw, err := io.ReadAll(resp.Body)
		require.NoError(t, err)

		return resp.StatusCode, strings.TrimSpace(string(raw))
	}
}

// seatCall posts one call for the crew's seat role and answers what the page reads: the status, and the answer when it is a 200.
func seatCall(t *testing.T, call func(string) (int, string), role, action string, as int) (int, cockpit.SeatDone, string) {
	t.Helper()

	code, body := call(fmt.Sprintf(`{"crew":"crew","role":%q,"action":%q,"as":%d}`, role, action, as))

	var done cockpit.SeatDone
	if code == http.StatusOK {
		require.NoError(t, json.Unmarshal([]byte(body), &done))
	}

	return code, done, body
}

// seatIsUp reads whether the seat's session runs, as the crew's own state says it.
func seatIsUp(t *testing.T, file, seat string) (up bool) {
	t.Helper()

	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: file}}
	require.NoError(t, a.ReadState(func(s *shift.Shift) error {
		up = s.IsUp(seat)

		return nil
	}))

	return up
}

func seatPID(t *testing.T, file, seat string) (pid int) {
	t.Helper()

	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: file}}
	require.NoError(t, a.ReadState(func(s *shift.Shift) error {
		for _, v := range s.Views() {
			if v.Role == seat {
				pid = v.PID
			}
		}

		return nil
	}))

	return pid
}

// «+ session» on a role with instances: starts the lowest copy that is down, the role itself first; with every copy up it is a 409
// and says so, and a role without instances: that is up is the same.
func TestSeatActStartsTheNextFreeCopy(t *testing.T) {
	file, call := seatActCrew(t)

	for _, want := range []string{"dev", "dev#2", "dev#3"} {
		code, done, body := seatCall(t, call, "dev", "up", 0)
		require.Equal(t, http.StatusOK, code, body)
		assert.Equal(t, cockpit.SeatDone{Line: "Started " + want + ".", Seat: want}, done)
		assert.True(t, seatIsUp(t, file, want), want)
		awaitPrompt(t, file, want) // a click comes after the seat has booted
	}

	code, _, body := seatCall(t, call, "dev", "up", 0)
	assert.Equal(t, http.StatusConflict, code)
	assert.Equal(t, "all 3 copies of dev are up", body)

	// The lowest one that is down is the next, not the one after the highest.
	code, _, body = seatCall(t, call, "dev", "down", 2)
	require.Equal(t, http.StatusOK, code, body)
	assert.False(t, seatIsUp(t, file, "dev#2"))

	code, done, body := seatCall(t, call, "dev", "up", 0)
	require.Equal(t, http.StatusOK, code, body)
	assert.Equal(t, "dev#2", done.Seat)

	// A copy named is that copy, and up already is a 409.
	code, _, body = seatCall(t, call, "dev#3", "up", 0)
	assert.Equal(t, http.StatusConflict, code)
	assert.Equal(t, "dev#3 is already up", body)

	// A role without instances: has one seat.
	code, done, body = seatCall(t, call, "ops", "up", 0)
	require.Equal(t, http.StatusOK, code, body)
	assert.Equal(t, "ops", done.Seat)

	code, _, body = seatCall(t, call, "ops", "up", 0)
	assert.Equal(t, http.StatusConflict, code)
	assert.Equal(t, "ops is already up", body)
}

// as N starts copy N, as zmina up --as N does, and a copy is a copy named either way.
func TestSeatActStartsACopyByNumber(t *testing.T) {
	file, call := seatActCrew(t)

	code, done, body := seatCall(t, call, "dev", "up", 3)
	require.Equal(t, http.StatusOK, code, body)
	assert.Equal(t, "dev#3", done.Seat)
	assert.True(t, seatIsUp(t, file, "dev#3"))
	assert.False(t, seatIsUp(t, file, "dev"), "the next free copy is not asked for")

	for _, bad := range []struct {
		role string
		as   int
		code int
	}{{"dev", 10, http.StatusBadRequest}, {"dev", -1, http.StatusBadRequest}, {"dev#2", 2, http.StatusBadRequest},
		{"dev#1", 0, http.StatusBadRequest}, {"dev#x", 0, http.StatusBadRequest}, {"", 0, http.StatusBadRequest}} {
		code, _, body := seatCall(t, call, bad.role, "up", bad.as)
		assert.Equal(t, bad.code, code, "%s as %d: %s", bad.role, bad.as, body)
	}

	assert.False(t, seatIsUp(t, file, "dev#2"))
}

// A session is stopped by its role and as, or by its copy's name; one that is not up is a 409. The dispatcher stays up.
func TestSeatActStopsASessionButNotTheDispatcher(t *testing.T) {
	file, call := seatActCrew(t)

	_, _, err := zm(t, file, "up", "dispatcher", "dev", "dev#2")
	require.NoError(t, err)

	for _, seat := range []string{"dispatcher", "dev", "dev#2"} {
		awaitPrompt(t, file, seat)
	}

	code, done, body := seatCall(t, call, "dev#2", "down", 0)
	require.Equal(t, http.StatusOK, code, body)
	assert.Equal(t, cockpit.SeatDone{Line: "Stopped dev#2.", Seat: "dev#2"}, done)
	assert.False(t, seatIsUp(t, file, "dev#2"))
	assert.True(t, seatIsUp(t, file, "dev"), "the copy goes, not the role")

	code, _, body = seatCall(t, call, "dev#2", "down", 0)
	assert.Equal(t, http.StatusConflict, code)
	assert.Equal(t, "dev#2 is not up", body)

	code, _, body = seatCall(t, call, "dispatcher", "down", 0)
	assert.Equal(t, http.StatusConflict, code)
	assert.Equal(t, "the dispatcher stays up; use zmina down --shift", body)
	assert.True(t, seatIsUp(t, file, "dispatcher"))

	code, done, body = seatCall(t, call, "dev", "down", 0)
	require.Equal(t, http.StatusOK, code, body)
	assert.Equal(t, "dev", done.Seat)
	assert.False(t, seatIsUp(t, file, "dev"))
}

// A restart ends the session and starts it again, the dispatcher's too; a seat that is down is only started.
func TestSeatActRestartsASession(t *testing.T) {
	file, call := seatActCrew(t)

	_, _, err := zm(t, file, "up", "dispatcher", "dev")
	require.NoError(t, err)

	for _, seat := range []string{"dev", "dispatcher"} {
		awaitPrompt(t, file, seat)

		before := seatPID(t, file, seat)
		require.NotZero(t, before)

		code, done, body := seatCall(t, call, seat, "restart", 0)
		require.Equal(t, http.StatusOK, code, body)
		assert.Equal(t, cockpit.SeatDone{Line: "Restarted " + seat + ".", Seat: seat}, done)
		assert.True(t, seatIsUp(t, file, seat))
		assert.NotEqual(t, before, seatPID(t, file, seat), "%s runs in a new session", seat)
	}

	code, done, body := seatCall(t, call, "ops", "restart", 0)
	require.Equal(t, http.StatusOK, code, body)
	assert.Equal(t, cockpit.SeatDone{Line: "ops was down; started it.", Seat: "ops"}, done)
	assert.True(t, seatIsUp(t, file, "ops"))
}

// A crew of another node is not started from this page yet: 501, and nothing is done.
func TestSeatActRefusesAPeersCrew(t *testing.T) {
	file, call := seatActCrew(t)

	_, _, err := zm(t, file, "node", "init", "--name", "laptop", "--owner")
	require.NoError(t, err)

	code, body := call(`{"crew":"box/crew","role":"dev","action":"up"}`)
	assert.Equal(t, http.StatusNotImplemented, code)
	assert.Equal(t, "not on this machine yet", body)

	// This node's own crew by its node's name is still this node's.
	code, _, body = seatCall(t, call, "dev", "up", 0)
	require.Equal(t, http.StatusOK, code, body)

	code, body = call(`{"crew":"laptop/crew","role":"dev#2","action":"up"}`)
	assert.Equal(t, http.StatusOK, code, body)
	assert.True(t, seatIsUp(t, file, "dev#2"))
	assert.False(t, seatIsUp(t, file, "dev#3"))
}

// Unknown crew and role are 404, an action that is none is 400, and a write with no X-Zmina is refused before it is looked at.
func TestSeatActRefusesWhatItDoesNotKnow(t *testing.T) {
	file := testCrew(t, "  dev:\n    instances: 3\n")
	t.Setenv("ZMINA_CREW", file)

	srv, _ := uiServer(t, true, "")

	post := func(body string, header bool) int {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/seat", strings.NewReader(body))
		if header {
			req.Header.Set("X-Zmina", "1")
		}

		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()

		return resp.StatusCode
	}

	assert.Equal(t, http.StatusNotFound, post(`{"crew":"nowhere","role":"dev","action":"up"}`, true))
	assert.Equal(t, http.StatusNotFound, post(`{"crew":"../crew","role":"dev","action":"up"}`, true), "a crew is a key, never a path")
	assert.Equal(t, http.StatusNotFound, post(`{"crew":"crew","role":"nobody","action":"up"}`, true))
	assert.Equal(t, http.StatusNotFound, post(`{"crew":"crew","role":"nobody#2","action":"down"}`, true))
	assert.Equal(t, http.StatusBadRequest, post(`{"crew":"crew","role":"dev","action":"kill"}`, true))
	assert.Equal(t, http.StatusBadRequest, post(`{"crew":"crew","role":"dev"`, true))

	body := `{"crew":"crew","role":"dev","action":"up"}`
	assert.Equal(t, http.StatusForbidden, post(body, false), "a write without X-Zmina is refused")
	assert.False(t, seatIsUp(t, file, "dev"), "and nothing was started")
	assert.Equal(t, http.StatusOK, post(body, true))
	assert.True(t, seatIsUp(t, file, "dev"))
}

// The state tells the page what «+ session» would do on each role: how many seats it has, the seat that would start, and why none
// when none can; a copy's row says nothing of it. The board's seats say the same.
func TestStateOffersTheNextSession(t *testing.T) {
	file, call := seatActCrew(t)

	offer := func() map[string]board.Role {
		a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: file}}
		snap := cockpit.Snapshot(a.App)
		require.Len(t, snap.Crews, 1)

		roles := map[string]board.Role{}
		for _, r := range snap.Crews[0].Roles {
			roles[r.Role] = r
		}

		return roles
	}

	roles := offer()
	assert.Equal(t, 3, roles["dev"].Instances)
	assert.Equal(t, "dev", roles["dev"].NextCopy, "down: the role itself is copy 1")
	assert.Empty(t, roles["dev"].CanUp)
	assert.Equal(t, 1, roles["ops"].Instances, "a role without instances: is one seat")
	assert.Equal(t, "ops", roles["ops"].NextCopy)
	assert.Equal(t, 1, roles["dispatcher"].Instances)

	code, _, body := seatCall(t, call, "dev", "up", 0)
	require.Equal(t, http.StatusOK, code, body)
	code, _, body = seatCall(t, call, "dev", "up", 0)
	require.Equal(t, http.StatusOK, code, body)
	code, _, body = seatCall(t, call, "ops", "up", 0)
	require.Equal(t, http.StatusOK, code, body)

	roles = offer()
	assert.Equal(t, "dev#3", roles["dev"].NextCopy)
	assert.Empty(t, roles["dev"].CanUp)
	assert.Zero(t, roles["dev#2"].Instances, "the offer is on the role's row, not on its copy's")
	assert.Empty(t, roles["dev#2"].NextCopy)
	assert.Empty(t, roles["ops"].NextCopy)
	assert.Equal(t, "ops is already up", roles["ops"].CanUp)

	code, _, body = seatCall(t, call, "dev", "up", 0)
	require.Equal(t, http.StatusOK, code, body)

	roles = offer()
	assert.Empty(t, roles["dev"].NextCopy)
	assert.Equal(t, "all 3 copies of dev are up", roles["dev"].CanUp)

	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: file}}
	seats := map[string]board.Seat{}

	for _, s := range board.BoardOf(cockpit.Snapshot(a.App), nil).Seats {
		seats[s.Role] = s
	}

	assert.Equal(t, 3, seats["dev"].Instances)
	assert.Equal(t, "all 3 copies of dev are up", seats["dev"].CanUp)
	assert.Equal(t, "ops is already up", seats["ops"].CanUp)
}
