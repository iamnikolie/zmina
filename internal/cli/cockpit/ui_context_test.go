package cockpit

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/plain"
	"github.com/iamnikolie/zmina/internal/todolist"
)

// A card's context is made once for its state, in the owner's language, counted in the day's spend and refused past the cap.
func TestACardsContextIsMadeOnceAndCountedInTheDaysSpend(t *testing.T) {
	home := t.TempDir()
	oldSettings, oldLedger, oldSeat := cli.UISettingsPath, plainLedger, contextSeat
	cli.UISettingsPath = func() string { return filepath.Join(home, "ui-settings.json") }
	plainLedger = func() plain.Ledger { return plain.Ledger{Path: filepath.Join(home, "plain-spend.json")} }

	t.Cleanup(func() { cli.UISettingsPath, plainLedger, contextSeat = oldSettings, oldLedger, oldSeat })
	require.NoError(t, writeUISettings(uiSettings{Lang: "ru"}))

	calls := 0
	contextSeat = func(string) lesson.Seat {
		return func(_ context.Context, _, prompt, _ string, _ float64) ([]byte, error) {
			calls++
			assert.Contains(t, prompt, `"ru"`)
			assert.Contains(t, prompt, "BCR notes")

			return []byte(`{"total_cost_usd":0.02,"structured_output":{"what":"Про заметки","why":"Ждёт роль","answers":["да — делаем"],"advice":""}}`), nil
		}
	}

	snap, _ := json.Marshal(board.Snapshot{Now: time.Now(), Crews: []board.CrewView{{Key: "office", Name: "office"}},
		Todo: []todolist.Item{{Crew: "office", ID: "A-1", Kind: "decision", Title: "BCR notes: whose?", Text: "who owns BCR notes"}}})

	mux := http.NewServeMux()
	(over(&cli.App{})).uiContextRoute(mux, func() []byte { return snap })

	get := func(id string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/board/context?at=office&id="+id, nil))

		return w
	}

	w := get("A-1")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "Про заметки")
	require.Equal(t, http.StatusOK, get("A-1").Code)
	assert.Equal(t, 1, calls, "made once for this state of the card")
	assert.InDelta(t, 0.02, plainLedger().Spent(time.Now().Format("2006-01-02")), 1e-9)
	assert.Equal(t, http.StatusNotFound, get("A-9").Code)

	zero := 0.0
	require.NoError(t, writeUISettings(uiSettings{Lang: "en", PlainCap: &zero}))
	w = get("A-1")
	assert.Equal(t, http.StatusBadGateway, w.Code, "another language, past the cap")
	assert.Contains(t, w.Body.String(), "cap")
}
