package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/alarm"
)

// --until HH:MM is the next such time on the crew's clock at least 2 h ahead: today's while it is, else tomorrow's.
func TestAskUntilClock(t *testing.T) {
	loc := time.FixedZone("crew", 2*60*60)
	c := alarm.Clock{Loc: loc}
	day := func(d, h, m int) time.Time { return time.Date(2026, 11, d, h, m, 0, 0, loc) }

	for _, tc := range []struct {
		name string
		now  time.Time
		want time.Time
	}{
		{"morning: the same day", day(10, 9, 0), day(10, 18, 0)},
		{"15:59: still 2 h ahead", day(10, 15, 59), day(10, 18, 0)},
		{"16:00: exactly 2 h ahead", day(10, 16, 0), day(10, 18, 0)},
		{"16:01: under 2 h, the next day", day(10, 16, 1), day(11, 18, 0)},
		{"17:59: the next day", day(10, 17, 59), day(11, 18, 0)},
		{"after it: the next day", day(10, 19, 30), day(11, 18, 0)},
	} {
		got, err := askUntil("18:00", tc.now, c)
		require.NoError(t, err, tc.name)
		assert.True(t, tc.want.Equal(got), "%s: %s, want %s", tc.name, got, tc.want)
	}

	// Past midnight: 01:00 at 23:30 is only 1.5 h ahead, so the day after.
	got, err := askUntil("01:00", day(10, 23, 30), c)
	require.NoError(t, err)
	assert.True(t, day(12, 1, 0).Equal(got), got.String())
}

// Across a DST change --until HH:MM is still the next real such time at least 2 h ahead: a day that skips it has none, and
// a day that has it twice offers both.
func TestAskUntilClockAcrossDST(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	require.NoError(t, err)

	ny, err := time.LoadLocation("America/New_York")
	require.NoError(t, err)

	for _, tc := range []struct {
		name  string
		loc   *time.Location
		now   time.Time
		clock string
		want  time.Time
	}{
		// 2026-03-29 has no 02:30 in Berlin (02:00 CET goes to 03:00 CEST): the next one is the day after.
		{"gap", berlin, time.Date(2026, 3, 28, 1, 0, 0, 0, berlin), "02:30", time.Date(2026, 3, 30, 0, 30, 0, 0, time.UTC)},
		// 2026-11-01 has 01:30 twice in New York (EDT, then EST at 06:30 UTC): at 00:15 EDT the first is 1h15m ahead,
		// the second 2h15m.
		{"fold, second", ny, time.Date(2026, 11, 1, 0, 15, 0, 0, ny), "01:30", time.Date(2026, 11, 1, 6, 30, 0, 0, time.UTC)},
		// Earlier on the day before, the first 01:30 of the fold is the next one.
		{"fold, first", ny, time.Date(2026, 10, 31, 22, 0, 0, 0, ny), "01:30", time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC)},
		// An ordinary time on the day of a change is that day's.
		{"change day", berlin, time.Date(2026, 3, 29, 9, 0, 0, 0, berlin), "18:00", time.Date(2026, 3, 29, 16, 0, 0, 0, time.UTC)},
	} {
		got, err := askUntil(tc.clock, tc.now, alarm.Clock{Loc: tc.loc})
		require.NoError(t, err, tc.name)
		assert.True(t, tc.want.Equal(got), "%s: %s, want %s", tc.name, got.UTC(), tc.want)
	}
}

// A DST change at midnight moves no candidate day back: the next day's date comes from the calendar, not from the
// current wall time a day on, which can fall into the gap and read as the day before.
//
// The dates are Havana's changes of 2025, settled history: a future year's change is a rule of the machine's tzdata,
// and Cuba's rules for 2026 differ between tzdata releases (2026f has no November fall-back).
func TestAskUntilAcrossAMidnightGap(t *testing.T) {
	havana, err := time.LoadLocation("America/Havana")
	require.NoError(t, err)

	for _, tc := range []struct {
		name  string
		now   time.Time
		clock string
		want  time.Time
	}{
		// 2025-03-09 has no 00:00-01:00 (00:00 CST, UTC-5, goes to 01:00 CDT, UTC-4, at 05:00 UTC); 00:30 a day on
		// from the 8th is in that gap. 01:00 CDT on the 9th is 05:00 UTC.
		{"gap", time.Date(2025, 3, 8, 0, 30, 0, 0, havana), "01:00", time.Date(2025, 3, 9, 5, 0, 0, 0, time.UTC)},
		// 2025-11-02 has 00:00-01:00 twice (CDT, then CST from 05:00 UTC, when 01:00 CDT goes back to 00:00 CST): at
		// 23:30 CDT the day before (03:30 UTC), 00:30 is 2 h ahead only on its second pass (05:30 UTC; the first is
		// 04:30 UTC).
		{"fold, second", time.Date(2025, 11, 1, 23, 30, 0, 0, havana), "00:30", time.Date(2025, 11, 2, 5, 30, 0, 0, time.UTC)},
		// Just after the first pass, in the second (00:10 CST), neither 00:30 is 2 h ahead: the next day's, 00:30 CST.
		{"fold, next day", time.Date(2025, 11, 2, 5, 10, 0, 0, time.UTC), "00:30", time.Date(2025, 11, 3, 5, 30, 0, 0, time.UTC)},
	} {
		got, err := askUntil(tc.clock, tc.now, alarm.Clock{Loc: havana})
		require.NoError(t, err, tc.name)
		assert.True(t, tc.want.Equal(got), "%s: %s, want %s", tc.name, got.UTC(), tc.want)
	}
}

// --until with a span is now plus that span; anything else is refused.
func TestAskUntilSpan(t *testing.T) {
	now := time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)
	c := alarm.Clock{Loc: time.UTC}

	for in, want := range map[string]time.Time{
		"6h": now.Add(6 * time.Hour), "+6h": now.Add(6 * time.Hour), "90m": now.Add(90 * time.Minute),
		"2d": now.AddDate(0, 0, 2), "1h30m": now.Add(90 * time.Minute),
	} {
		got, err := askUntil(in, now, c)
		require.NoError(t, err, in)
		assert.True(t, want.Equal(got), "%s: %s", in, got)
	}

	for _, in := range []string{"", "soon", "25:00", "18:00 tomorrow", "tomorrow", "-6h", "0h", "30s", "0d", "6"} {
		_, err := askUntil(in, now, c)
		require.Error(t, err, "%q", in)
	}
}

// todo add --until stores an absolute time on the ask, which todo ls says in one clause and --json and the plugin item
// carry; a bad value is refused and makes no ask.
func TestTodoAddUntil(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	before := time.Now()
	out, _, err := zm(t, file, "todo", "add", "Ship the docs?", "--rec", "yes", "--until", "6h")
	require.NoError(t, err)
	assert.Equal(t, "A-1\n", out)

	ask, err := askStore(mustCrew(t, file)).Get("A-1")
	require.NoError(t, err)
	assert.WithinDuration(t, before.Add(6*time.Hour), ask.Until, time.Minute)
	assert.Contains(t, string(mustRead(t, filepath.Join(filepath.Dir(file), "asks", "A-1.json"))), `"until": "`)

	out, _, err = zm(t, file, "todo", "ls")
	require.NoError(t, err)
	assert.Regexp(t, `A-1 .* · until (\w{3} )?\d\d:\d\d`, out)

	var list struct {
		Items []todoItem `json:"items"`
	}

	out, _, err = zm(t, file, "todo", "ls", "--json")
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal([]byte(out), &list))
	require.Len(t, list.Items, 1)
	assert.True(t, ask.Until.Equal(list.Items[0].Until))
	assert.True(t, ask.Until.Equal((&pluginWorld{crew: mustCrew(t, file)}).itemFacts(list.Items[0]).Until))

	_, _, err = zm(t, file, "todo", "add", "Ship the site?", "--until", "soon")
	require.ErrorContains(t, err, `--until "soon"`)

	_, err = os.Stat(filepath.Join(filepath.Dir(file), "asks", "A-2.json"))
	require.ErrorIs(t, err, os.ErrNotExist, "a refused --until makes no ask")

	// An action ask is zmina's own words: --until is not given with it.
	_, _, err = zm(t, file, "todo", "add", "--action", "crew-push", "beta", "--until", "6h")
	require.ErrorContains(t, err, "--until is not given with it")

	// An ask given no --until has none, and says none.
	_, _, err = zm(t, file, "todo", "add", "Sign in")
	require.NoError(t, err)

	ask, _ = askStore(mustCrew(t, file)).Get("A-2")
	assert.True(t, ask.Until.IsZero())
	assert.NotContains(t, string(mustRead(t, filepath.Join(filepath.Dir(file), "asks", "A-2.json"))), `"until"`)
}

// An ask file written before until was kept reads as before and, written back, is the same file.
func TestOldAskWithoutUntilIsWrittenBackUnchanged(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	store := askStore(mustCrew(t, file))
	old := `{
  "id": "A-1",
  "kind": "decision",
  "text": "Rename the flag?",
  "rec": "keep",
  "role": "dev",
  "class": "look",
  "state": "open",
  "created": "2026-11-01T10:00:00Z",
  "updated": "2026-11-01T10:00:00Z"
}`
	path := filepath.Join(store.Dir, "A-1.json")
	require.NoError(t, os.MkdirAll(store.Dir, 0o700))
	require.NoError(t, os.WriteFile(path, []byte(old), 0o600))

	ask, err := store.Get("A-1")
	require.NoError(t, err)
	assert.True(t, ask.Until.IsZero())

	out, _, err := zm(t, file, "todo", "ls")
	require.NoError(t, err)
	assert.NotContains(t, out, "until")

	require.NoError(t, store.Put(ask))
	assert.Equal(t, old, string(mustRead(t, path)))
}
