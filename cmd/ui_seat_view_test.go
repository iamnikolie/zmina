package cmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var screenNow = time.Date(2026, 12, 9, 13, 12, 0, 0, time.UTC)

func screenAt(tab string, seen, idle time.Duration, v screenView) screenEntry {
	v.Tab = tab
	at := screenNow.Add(-seen)

	return screenEntry{View: v, Seen: at, Active: at.Add(-idle)}
}

func TestTheSessionIsToldOfThePageHeUsedLast(t *testing.T) {
	tabs := map[string]screenEntry{
		"a": screenAt("a", 10*time.Second, 3*time.Minute, screenView{View: "board"}),
		"b": screenAt("b", 20*time.Second, 5*time.Second, screenView{View: "todo"}),
		"c": screenAt("c", 5*time.Second, 0, screenView{View: "today", Hidden: true}),
		"d": screenAt("d", 2*time.Minute, 0, screenView{View: "board"}),
	}

	e, live, ok := pickScreen(tabs, screenNow)
	require.True(t, ok)
	assert.True(t, live)
	assert.Equal(t, "b", e.View.Tab, "of the pages open and in front, the one he moved on last")

	delete(tabs, "a")
	delete(tabs, "b")
	e, live, _ = pickScreen(tabs, screenNow)
	assert.Equal(t, "c", e.View.Tab, "a page in the background still beats a closed one")
	assert.True(t, live)

	delete(tabs, "c")
	e, live, _ = pickScreen(tabs, screenNow)
	assert.Equal(t, "d", e.View.Tab)
	assert.False(t, live, "quiet past screenLive: no longer open")

	_, _, ok = pickScreen(map[string]screenEntry{}, screenNow)
	assert.False(t, ok)
}

func TestTheScreenSaysWhereHeIsAndWhatIsInSight(t *testing.T) {
	v := screenView{
		View: "board", Org: "acme",
		Open:      &screenCard{ID: "T-7", Kind: "task", Crew: "acme", Role: "dev", Column: "queue", Title: "Fix the export\n  button"},
		Parts:     []screenCard{{ID: "W-2", Kind: "work", Title: "Part two", Done: 1, Of: 3}},
		Columns:   []screenColumn{{Name: "At work", Count: 2, Shown: []screenCard{{ID: "W-1", Title: "Ship it"}}}, {Name: "Done today", Count: 11, Folded: true}},
		Selection: "why queued?",
		Trail:     []screenStep{{T: screenNow.Add(-time.Minute).UnixMilli(), What: "opened T-7"}},
	}

	head, rest := screenText(screenAt("a", 0, 0, v), true, screenNow, time.UTC)

	assert.Contains(t, head, "Where: Board, organization acme, wide screen.")
	assert.Contains(t, head, `T-7 · task · crew acme · role dev · queued · "Fix the export button"`)
	assert.Contains(t, head, `open part: W-2 · work · 1/3 · "Part two"`)
	assert.NotContains(t, head, "background")
	assert.Contains(t, rest, `- At work: 2, in sight 1:`)
	assert.Contains(t, rest, "- Done today: 11, folded into a strip")
	assert.Contains(t, rest, `Text he selected on the page: "why queued?"`)
	assert.Contains(t, rest, "13:11 opened T-7")

	head, _ = screenText(screenAt("a", 0, 0, screenView{View: "todo", Narrow: true,
		Todo: &screenTodo{At: 3, Of: 26, Card: screenCard{ID: "T-5"}}}), true, screenNow, time.UTC)
	assert.Contains(t, head, "Todo, all organizations, narrow screen")
	assert.Contains(t, head, "Todo card in front of him: 3 of 26, T-5")

	head, _ = screenText(screenAt("a", 0, 7*time.Minute, screenView{View: "board"}), true, screenNow, time.UTC)
	assert.Contains(t, head, "No move on the page for 7 min.")

	head, _ = screenText(screenAt("a", 3*time.Minute, 0, screenView{View: "board", Closed: true}), false, screenNow, time.UTC)
	assert.Contains(t, head, "The page is closed (since 13:09)")
}

func TestWhatIsInSightIsToldOnlyWhenItChanged(t *testing.T) {
	tabs := map[string]screenEntry{"a": screenAt("a", 0, 0, screenView{View: "board",
		Columns: []screenColumn{{Name: "Queued", Count: 1, Shown: []screenCard{{ID: "T-1"}}}}})}

	first, sent := seatScreenPrompt(tabs, screenSent{}, "s1", screenNow, time.UTC)
	assert.Contains(t, first, "- Queued: 1, in sight 1:")
	assert.True(t, strings.HasPrefix(first, "<owner-screen>\n"))

	again, _ := seatScreenPrompt(tabs, sent, "s1", screenNow, time.UTC)
	assert.Contains(t, again, "Where: Board")
	assert.NotContains(t, again, "in sight 1")
	assert.Contains(t, again, "as told with an earlier message")

	fresh, _ := seatScreenPrompt(tabs, sent, "s2", screenNow, time.UTC)
	assert.Contains(t, fresh, "in sight 1", "a new conversation is told it all")

	none, _ := seatScreenPrompt(map[string]screenEntry{}, sent, "s1", screenNow, time.UTC)
	assert.Empty(t, none)
}

func TestAPageSaysWhatItShows(t *testing.T) {
	dir := t.TempDir()
	sc := newScreens(dir)

	long := strings.Repeat("я", screenSelMax+50)
	shown := make([]screenCard, 40)
	require.NoError(t, sc.put(screenView{Tab: "x", View: "board"}, screenNow))

	v := screenView{Tab: "y", View: "todo", Selection: long, Columns: []screenColumn{{Name: "Queued", Shown: shown}}}
	v.tidy()
	require.NoError(t, sc.put(v, screenNow))

	raw, err := os.ReadFile(screenFile(dir))
	require.NoError(t, err)

	var tabs map[string]screenEntry
	require.NoError(t, json.Unmarshal(raw, &tabs))
	assert.Len(t, tabs, 2)
	assert.Len(t, []rune(tabs["y"].View.Selection), screenSelMax)
	assert.Len(t, tabs["y"].View.Columns[0].Shown, screenShownMax)

	require.NoError(t, sc.put(screenView{Tab: "z"}, screenNow.Add(2*time.Hour)))
	raw, _ = os.ReadFile(screenFile(dir))
	tabs = nil
	require.NoError(t, json.Unmarshal(raw, &tabs))
	assert.Len(t, tabs, 1, "pages quiet past screenKeep are dropped")
}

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

	_, err := os.Stat(screenFile(seatDir()))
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
