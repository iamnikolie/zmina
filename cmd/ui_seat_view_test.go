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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTheViewRouteWantsAPageThatNamesItself(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	mux := http.NewServeMux()
	(&app{}).uiSeatViewRoute(mux)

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
