package limits

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// agySample is a recorded `agy usage --json`: the Gemini pool part spent, the third-party pool untouched (no reset times).
func agySample(t *testing.T) []byte {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join("testdata", "agy-usage.json"))
	require.NoError(t, err)

	return raw
}

// stubAgy stands in for agy: each call counts and answers out, or fails with err.
func stubAgy(t *testing.T, out []byte, err error) *int {
	t.Helper()

	calls := 0
	old := runAgy
	runAgy = func(context.Context, string) ([]byte, error) {
		calls++

		return out, err
	}

	t.Cleanup(func() { runAgy = old })

	return &calls
}

func TestParseAntigravityUsageReadsBothPools(t *testing.T) {
	gemini, thirdParty, err := ParseAntigravityUsage(agySample(t), noon)
	require.NoError(t, err)

	require.NotNil(t, gemini)
	assert.InDelta(t, 45.17, gemini.FiveHour.Used, 0.01)
	assert.InDelta(t, 11.29, gemini.Week.Used, 0.01)
	assert.Equal(t, time.Date(2026, 12, 9, 17, 35, 14, 0, time.UTC), *gemini.FiveHour.Resets)
	assert.Equal(t, time.Date(2026, 12, 16, 12, 35, 14, 0, time.UTC), *gemini.Week.Resets)
	assert.Equal(t, noon, gemini.At)
	assert.Equal(t, "agy usage", gemini.Source)

	// A window nothing was spent of: 0%, and agy gives no reset.
	require.NotNil(t, thirdParty)
	assert.Equal(t, 0.0, thirdParty.FiveHour.Used)
	assert.Nil(t, thirdParty.FiveHour.Resets)
	assert.Equal(t, 0.0, thirdParty.Week.Used)
}

func TestParseAntigravityUsageRefusesWhatIsNotAReading(t *testing.T) {
	cases := map[string]string{
		"not json":    `agy: not logged in`,
		"a failure":   `{"status": "ERROR"}`,
		"no buckets":  `{"status": "SUCCESS", "command": {"data": {"groups": []}}}`,
		"no fraction": `{"status": "SUCCESS", "command": {"data": {"groups": [{"buckets": [{"id": "gemini-5h"}]}]}}}`,
		"other ids":   `{"status": "SUCCESS", "command": {"data": {"groups": [{"buckets": [{"id": "x", "remaining_fraction": 1}]}]}}}`,
	}

	for name, raw := range cases {
		g, p, err := ParseAntigravityUsage([]byte(raw), noon)
		assert.Error(t, err, name)
		assert.Nil(t, g, name)
		assert.Nil(t, p, name)
	}
}

func TestParseAntigravityUsageKeepsOnePoolWhenOnlyItIsNamed(t *testing.T) {
	raw := `{"status": "SUCCESS", "command": {"data": {"groups": [{"buckets": [
		{"id": "3p-weekly", "remaining_fraction": 0.25, "reset_time": "not a time"},
		{"id": "3p-5h", "remaining_fraction": 1.5}]}]}}}`

	g, p, err := ParseAntigravityUsage([]byte(raw), noon)
	require.NoError(t, err)
	assert.Nil(t, g)
	require.NotNil(t, p)
	assert.Equal(t, 75.0, p.Week.Used)
	assert.Nil(t, p.Week.Resets, "a reset that does not parse is none")
	assert.Equal(t, 0.0, p.FiveHour.Used, "a fraction above one is clamped")
}

func TestReadAntigravityAsksNothingWithoutABinary(t *testing.T) {
	calls := stubAgy(t, agySample(t), nil)

	g, p, err := ReadAntigravity("", noon)
	assert.NoError(t, err)
	assert.Nil(t, g)
	assert.Nil(t, p)
	assert.Zero(t, *calls)

	g, p, err = ReadAntigravityCached(t.TempDir(), "", noon)
	assert.NoError(t, err)
	assert.Nil(t, g)
	assert.Nil(t, p)
	assert.Zero(t, *calls)
}

func TestReadAntigravityCachedAsksOnceEveryFiveMinutes(t *testing.T) {
	dir := t.TempDir()
	calls := stubAgy(t, agySample(t), nil)

	g, _, err := ReadAntigravityCached(dir, "agy", noon)
	require.NoError(t, err)
	require.NotNil(t, g)
	assert.Equal(t, 1, *calls)

	// Within five minutes the kept reading stands, as read then.
	g, _, err = ReadAntigravityCached(dir, "agy", noon.Add(4*time.Minute))
	require.NoError(t, err)
	assert.Equal(t, 1, *calls)
	assert.True(t, g.At.Equal(noon))

	// After them agy is asked again.
	g, _, err = ReadAntigravityCached(dir, "agy", noon.Add(5*time.Minute))
	require.NoError(t, err)
	assert.Equal(t, 2, *calls)
	assert.True(t, g.At.Equal(noon.Add(5*time.Minute)))

	// A clock that went back does not trust the file.
	_, _, err = ReadAntigravityCached(dir, "agy", noon)
	require.NoError(t, err)
	assert.Equal(t, 3, *calls)
}

func TestAFailedAskKeepsTheLastReadingAndWaitsToo(t *testing.T) {
	dir := t.TempDir()
	stubAgy(t, agySample(t), nil)

	_, _, err := ReadAntigravityCached(dir, "agy", noon)
	require.NoError(t, err)

	calls := stubAgy(t, nil, errors.New("signal: killed"))

	g, _, err := ReadAntigravityCached(dir, "agy", noon.Add(10*time.Minute))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "agy usage")
	require.NotNil(t, g)
	assert.True(t, g.At.Equal(noon), "the last reading stands")
	assert.Equal(t, 1, *calls)

	// Not asked again sooner than five minutes after the failure.
	_, _, err = ReadAntigravityCached(dir, "agy", noon.Add(12*time.Minute))
	require.NoError(t, err)
	assert.Equal(t, 1, *calls)

	var c agyCache
	raw, err := os.ReadFile(filepath.Join(dir, AntigravityCacheFile))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &c))
	assert.True(t, c.Asked.Equal(noon.Add(10*time.Minute)))
}

func TestReadAntigravityGivesUpAfterTheTimeout(t *testing.T) {
	old := runAgy
	t.Cleanup(func() { runAgy = old })

	var deadline time.Time

	runAgy = func(ctx context.Context, _ string) ([]byte, error) {
		deadline, _ = ctx.Deadline()

		return nil, context.DeadlineExceeded
	}

	start := time.Now()
	_, _, err := ReadAntigravity("agy", noon)
	require.Error(t, err)
	assert.WithinDuration(t, start.Add(agyTimeout), deadline, time.Second)
}

// sampleAt is a moment the recorded sample was fresh at: within its 5-hour window.
var sampleAt = time.Date(2026, 12, 9, 13, 0, 0, 0, time.UTC)

func TestAddAntigravityFreshAsksDespiteTheCache(t *testing.T) {
	dir := t.TempDir()
	calls := stubAgy(t, agySample(t), nil)

	var r Report
	require.NoError(t, r.AddAntigravity(dir, "agy", false, sampleAt))
	require.NoError(t, r.AddAntigravity(dir, "agy", false, sampleAt.Add(time.Minute)))
	assert.Equal(t, 1, *calls)

	require.NoError(t, r.AddAntigravity(dir, "agy", true, sampleAt.Add(2*time.Minute)))
	assert.Equal(t, 2, *calls)

	require.NotNil(t, r.AntigravityGemini)
	require.NotNil(t, r.Antigravity3P)

	// Judged, and the week's pace read.
	assert.False(t, r.AntigravityGemini.FiveHour.Stale)

	p, ok := r.PaceOf(PlanAntigravityGemini)
	require.True(t, ok)
	assert.Equal(t, WindowWeek, p.Window)

	_, ok = r.PaceOf(PlanAntigravity3P)
	assert.False(t, ok, "a week with no reset has no pace")

	// Not paced by the policy: nothing waits.
	_, waits := r.PaceWaits(PlanAntigravityGemini)
	assert.Equal(t, Waits{}, waits)

	// No binary: the pools are left out.
	require.NoError(t, r.AddAntigravity(dir, "", true, sampleAt))
	assert.Nil(t, r.AntigravityGemini)
	assert.Nil(t, r.Antigravity3P)
}

func TestAntigravityPlanIsTheModelsPool(t *testing.T) {
	for model, want := range map[string]Plan{
		"":                   PlanAntigravityGemini,
		"gemini-4-neon-high": PlanAntigravityGemini,
		" Gemini-4 ":         PlanAntigravityGemini,
		"claude-opus-5-5":    PlanAntigravity3P,
		"gpt-6":              PlanAntigravity3P,
	} {
		assert.Equal(t, want, AntigravityPlan(model), model)
	}
}

// agyAt is a report with agy's pools read at noon: the Gemini pool's 5-hour window at five percent, the third-party one's at three.
func agyAt(five, threeP float64) Report {
	return Report{
		AntigravityGemini: &Antigravity{FiveHour: &Window{Used: five, Resets: at(resetAt)}, Week: &Window{Used: 10, Resets: at(weekAt)}, At: noon},
		Antigravity3P:     &Antigravity{FiveHour: &Window{Used: threeP, Resets: at(resetAt)}, At: noon},
	}
}

func TestAHoldOfOnePoolHoldsThatPoolOnly(t *testing.T) {
	plans := []Plan{PlanClaude, PlanAntigravityGemini, PlanAntigravity3P}

	got := Evaluate(Input{Report: agyAt(98, 20), Thresholds: DefaultThresholds(), Plans: plans, Now: noon})
	require.Equal(t, []Kind{KindHold}, kinds(got))

	h := got.Actions[0].Hold
	assert.Equal(t, PlanAntigravityGemini, h.Plan)
	assert.Equal(t, WindowFiveHour, h.Window)

	_, held := got.Book.HeldUntil(PlanAntigravityGemini, "", noon)
	assert.True(t, held)

	_, held = got.Book.HeldUntil(PlanAntigravity3P, "", noon)
	assert.False(t, held)

	// The week is not held by default: it warns and asks for checkpoints.
	week := agyAt(10, 10)
	week.AntigravityGemini.Week.Used = 99
	got = Evaluate(Input{Report: week, Thresholds: DefaultThresholds(), Plans: plans, Now: noon})
	assert.Equal(t, []Kind{KindCheckpoint}, kinds(got))
	assert.Equal(t, WindowWeek, got.Actions[0].Window)

	// A pool no role bills is not judged.
	got = Evaluate(Input{Report: agyAt(10, 98), Thresholds: DefaultThresholds(), Plans: []Plan{PlanAntigravityGemini}, Now: noon})
	assert.Empty(t, got.Actions)

	// The crew's own shares of a pool count.
	off := DefaultShares(PlanAntigravity3P)
	off.Hold[WindowFiveHour] = 0
	marks := DefaultThresholds()
	marks.Antigravity3P = &off

	got = Evaluate(Input{Report: agyAt(10, 98), Thresholds: marks, Plans: plans, Now: noon})
	assert.Equal(t, []Kind{KindCheckpoint}, kinds(got))
	assert.Equal(t, PlanAntigravity3P, got.Actions[0].Plan)
}

func TestAntigravityThresholdsDefaultToClaudesAndShowOnlyWhenSet(t *testing.T) {
	marks := DefaultThresholds()
	assert.Nil(t, marks.AntigravityGemini)
	assert.Equal(t, Shares{Warn: 75, Checkpoint: 90, Hold: map[string]Share{WindowFiveHour: 97, WindowWeek: 0}}, marks.For(PlanAntigravityGemini))
	assert.NotContains(t, marks.String(), "antigravity")

	g := marks.For(PlanAntigravityGemini)
	marks.AntigravityGemini = &g
	assert.Contains(t, marks.String(), "antigravity-gemini: warn 75%, checkpoint 90%, hold 5h 97%, week off")
	assert.NotContains(t, marks.String(), "antigravity-3p")

	raw, err := json.Marshal(DefaultThresholds())
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "antigravity")
}

func TestReportShowsAgyTimesOnTheCallersClock(t *testing.T) {
	loc := time.FixedZone("X", 3*3600)
	r := agyAt(10, 10)
	r.Pace = r.Paces(noon)

	in := r.In(loc)
	assert.Equal(t, loc, in.AntigravityGemini.At.Location())
	assert.Equal(t, loc, in.AntigravityGemini.FiveHour.Resets.Location())
	assert.Equal(t, loc, in.Antigravity3P.FiveHour.Resets.Location())
	assert.Equal(t, time.UTC, r.AntigravityGemini.FiveHour.Resets.Location(), "the report given is not changed")
}
