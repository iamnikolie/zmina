package cmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTheViewRouteWantsAPageThatNamesItself(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	mux := http.NewServeMux()
	(&app{App: &cli.App{}}).uiSeatViewRoute(mux)

	post := func(body string) int {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/seat/view", bytes.NewBufferString(body)))

		return w.Code
	}

	assert.Equal(t, http.StatusBadRequest, post(`{"view":"board"}`))
	assert.Equal(t, http.StatusOK, post(`{"tab":"t1","view":"board","org":"acme"}`))

	_, err := os.Stat(board.ScreenFile(seatDir()))
	assert.NoError(t, err)
}

func TestTheSeatStartsWithItsScreenHook(t *testing.T) {
	var set struct {
		Hooks map[string][]struct {
			Hooks []struct{ Type, Command string } `json:"hooks"`
		} `json:"hooks"`
	}

	require.NoError(t, json.Unmarshal([]byte(seatSettings()), &set))
	require.Len(t, set.Hooks["UserPromptSubmit"], 1)
	assert.True(t, strings.HasSuffix(set.Hooks["UserPromptSubmit"][0].Hooks[0].Command, " _seat-screen"))
}

func TestTheCockpitOpensAndClosesSessions(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	assert.Equal(t, []int{1}, openSeats(), "never written: session 1")

	n, err := newSeat(nil)
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	assert.Equal(t, "ui-2", seatName(n))
	assert.NotEqual(t, seatDirOf(1), seatDirOf(2), "a folder of its own: its own conversation")

	n, err = newSeat(nil)
	require.NoError(t, err)
	assert.Equal(t, 3, n)
	assert.Equal(t, []int{1, 2, 3}, openSeats())

	require.NoError(t, closeSeat(nil, 2))
	assert.Equal(t, []int{1, 3}, openSeats())

	n, err = newSeat(nil)
	require.NoError(t, err)
	assert.Equal(t, 2, n, "the lowest number free")

	require.NoError(t, closeSeat(nil, 1))
	require.NoError(t, closeSeat(nil, 2))
	assert.Error(t, closeSeat(nil, 3), "the last session stays open")
	assert.Error(t, closeSeat(nil, 5), "not open")
	assert.Equal(t, []int{3}, openSeats())

	for range seatMax - 1 {
		_, err = newSeat(nil)
		require.NoError(t, err)
	}

	_, err = newSeat(nil)
	assert.Error(t, err, "at most seatMax")
}

func TestASessionRequestNamesAnOpenSession(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	n, err := seatOf(httptest.NewRequest(http.MethodGet, "/api/seat/connect", nil))
	require.NoError(t, err)
	assert.Equal(t, 1, n, "no n: the first")

	_, err = seatOf(httptest.NewRequest(http.MethodGet, "/api/seat/connect?n=2", nil))
	assert.Error(t, err, "not open")

	_, err = seatOf(httptest.NewRequest(http.MethodGet, "/api/seat/connect?n=x", nil))
	assert.Error(t, err)

	_, _ = newSeat(nil)
	n, err = seatOf(httptest.NewRequest(http.MethodGet, "/api/seat/connect?n=2", nil))
	require.NoError(t, err)
	assert.Equal(t, 2, n)
}
