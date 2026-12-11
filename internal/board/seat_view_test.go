package board

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var screenNow = time.Date(2026, 12, 9, 13, 12, 0, 0, time.UTC)

func screenAt(tab string, seen, idle time.Duration, v ScreenView) ScreenEntry {
	v.Tab = tab
	at := screenNow.Add(-seen)

	return ScreenEntry{View: v, Seen: at, Active: at.Add(-idle)}
}

func TestTheSessionIsToldOfThePageHeUsedLast(t *testing.T) {
	tabs := map[string]ScreenEntry{
		"a": screenAt("a", 10*time.Second, 3*time.Minute, ScreenView{View: "board"}),
		"b": screenAt("b", 20*time.Second, 5*time.Second, ScreenView{View: "todo"}),
		"c": screenAt("c", 5*time.Second, 0, ScreenView{View: "today", Hidden: true}),
		"d": screenAt("d", 2*time.Minute, 0, ScreenView{View: "board"}),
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

	_, _, ok = pickScreen(map[string]ScreenEntry{}, screenNow)
	assert.False(t, ok)
}

func TestTheScreenSaysWhereHeIsAndWhatIsInSight(t *testing.T) {
	v := ScreenView{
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

	head, _ = screenText(screenAt("a", 0, 0, ScreenView{View: "todo", Narrow: true,
		Todo: &screenTodo{At: 3, Of: 26, Card: screenCard{ID: "T-5"}}}), true, screenNow, time.UTC)
	assert.Contains(t, head, "Todo, all organizations, narrow screen")
	assert.Contains(t, head, "Todo card in front of him: 3 of 26, T-5")

	head, _ = screenText(screenAt("a", 0, 7*time.Minute, ScreenView{View: "board"}), true, screenNow, time.UTC)
	assert.Contains(t, head, "No move on the page for 7 min.")

	head, _ = screenText(screenAt("a", 3*time.Minute, 0, ScreenView{View: "board", Closed: true}), false, screenNow, time.UTC)
	assert.Contains(t, head, "The page is closed (since 13:09)")
}

func TestWhatIsInSightIsToldOnlyWhenItChanged(t *testing.T) {
	tabs := map[string]ScreenEntry{"a": screenAt("a", 0, 0, ScreenView{View: "board",
		Columns: []screenColumn{{Name: "Queued", Count: 1, Shown: []screenCard{{ID: "T-1"}}}}})}

	first, sent := SeatScreenPrompt(tabs, ScreenSent{}, "s1", screenNow, time.UTC)
	assert.Contains(t, first, "- Queued: 1, in sight 1:")
	assert.True(t, strings.HasPrefix(first, "<owner-screen>\n"))

	again, _ := SeatScreenPrompt(tabs, sent, "s1", screenNow, time.UTC)
	assert.Contains(t, again, "Where: Board")
	assert.NotContains(t, again, "in sight 1")
	assert.Contains(t, again, "as told with an earlier message")

	fresh, _ := SeatScreenPrompt(tabs, sent, "s2", screenNow, time.UTC)
	assert.Contains(t, fresh, "in sight 1", "a new conversation is told it all")

	none, _ := SeatScreenPrompt(map[string]ScreenEntry{}, sent, "s1", screenNow, time.UTC)
	assert.Empty(t, none)
}

func TestAPageSaysWhatItShows(t *testing.T) {
	dir := t.TempDir()
	sc := NewScreens(dir)

	long := strings.Repeat("я", screenSelMax+50)
	shown := make([]screenCard, 40)
	require.NoError(t, sc.Put(ScreenView{Tab: "x", View: "board"}, screenNow))

	v := ScreenView{Tab: "y", View: "todo", Selection: long, Columns: []screenColumn{{Name: "Queued", Shown: shown}}}
	v.Tidy()
	require.NoError(t, sc.Put(v, screenNow))

	raw, err := os.ReadFile(ScreenFile(dir))
	require.NoError(t, err)

	var tabs map[string]ScreenEntry
	require.NoError(t, json.Unmarshal(raw, &tabs))
	assert.Len(t, tabs, 2)
	assert.Len(t, []rune(tabs["y"].View.Selection), screenSelMax)
	assert.Len(t, tabs["y"].View.Columns[0].Shown, screenShownMax)

	require.NoError(t, sc.Put(ScreenView{Tab: "z"}, screenNow.Add(2*time.Hour)))
	raw, _ = os.ReadFile(ScreenFile(dir))
	tabs = nil
	require.NoError(t, json.Unmarshal(raw, &tabs))
	assert.Len(t, tabs, 1, "pages quiet past screenKeep are dropped")
}

func TestTheScreenNamesTheOpenDocument(t *testing.T) {
	v := ScreenView{View: "docs", Doc: &screenDoc{Crew: "acme", Name: "plan", Title: "The  plan", Rev: 2, Of: 3},
		Selection: "this paragraph"}
	head, rest := screenText(ScreenEntry{View: v, Seen: screenNow, Active: screenNow}, true, screenNow, time.UTC)

	assert.Contains(t, head, "Where: Docs, all organizations")
	assert.Contains(t, head, `Open document: "The plan" (zmina acme doc show plan, revision 2 of 3)`)
	assert.Contains(t, rest, `Text he selected on the page: "this paragraph"`)

	long := ScreenView{Tab: "t", Doc: &screenDoc{Crew: "acme", Name: "plan", Title: strings.Repeat("x", 500)}}
	long.Tidy()
	assert.LessOrEqual(t, len([]rune(long.Doc.Title)), screenTitleMax+1)
}
