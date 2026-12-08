package limits

import (
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func paceAt(t time.Time) *time.Time { return &t }

// Half the week gone: 31% is under the line, 60% above it, and the line is the share of time gone, not of time left.
func TestPaceIsTheShareUsedAgainstTheShareOfTheWeekGone(t *testing.T) {
	now := time.Date(2030, 1, 8, 12, 0, 0, 0, time.UTC)
	half := now.Add(84 * time.Hour)

	r := Report{
		Claude: &Claude{SevenDay: &Window{Used: 31, Resets: paceAt(half)}, At: now},
		Codex:  &Codex{Week: &Window{Used: 60, Resets: paceAt(half)}, At: now},
		Policy: DefaultPolicy(),
	}
	r.Pace = r.Paces(now)

	require.Len(t, r.Pace, 2)

	claude, ok := r.PaceOf(PlanClaude)
	require.True(t, ok)
	assert.InDelta(t, 50, claude.Line, 0.001)
	assert.False(t, claude.Ahead())
	assert.Equal(t, "claude 31% with 50% of the week gone: under pace", claude.String())

	codex, _ := r.PaceOf(PlanCodex)
	assert.True(t, codex.Ahead())
	assert.Equal(t, "codex 60% with 50% of the week gone: ahead of pace", codex.String())

	_, waits := r.LoopWaits(PlanClaude)
	assert.False(t, waits, "under the line, loop work runs")

	p, waits := r.LoopWaits(PlanCodex)
	assert.True(t, waits, "above the line, loop work waits")
	assert.Equal(t, PlanCodex, p.Plan)

	r.Policy.Codex.Pace = false
	_, waits = r.LoopWaits(PlanCodex)
	assert.False(t, waits, "pace: off paces nothing")
}

// A stale reading is counted on the line: never ahead, so a plan whose sessions sleep (Codex, mostly) does not keep loop work back. Its
// reset, passed, is carried a week on as many times as it takes.
func TestPaceOfAStaleReadingIsCountedOnTheLine(t *testing.T) {
	now := time.Date(2030, 1, 20, 12, 0, 0, 0, time.UTC)
	// Read nine days ago at 95%, the window then ending a day later: it has reset twice since, and the one now ends in six days.
	at := now.Add(-9 * 24 * time.Hour)

	r := Report{Codex: &Codex{Week: &Window{Used: 95, Resets: paceAt(at.Add(24 * time.Hour))}, At: at}, Policy: DefaultPolicy()}
	r.Codex.Judge(now)
	require.True(t, r.Codex.Week.Stale)

	r.Pace = r.Paces(now)
	p, ok := r.PaceOf(PlanCodex)
	require.True(t, ok)
	assert.True(t, p.Estimated)
	assert.Equal(t, now.Add(6*24*time.Hour), p.Resets, "a reset that passed is carried a week on, as often as it takes")
	assert.InDelta(t, 100.0/7, p.Line, 0.001)
	assert.InDelta(t, p.Line, p.Used, 0.001, "an estimated pace stands on its line")
	assert.False(t, p.Ahead())
	assert.Equal(t, "codex unknown, 14% of the week gone: counted on pace", p.String())

	_, waits := r.LoopWaits(PlanCodex)
	assert.False(t, waits)
}

// No reading, or one with no reset time, has no line to be read against: no pace, and nothing is kept back.
func TestNoResetNoPace(t *testing.T) {
	now := time.Date(2030, 1, 8, 12, 0, 0, 0, time.UTC)

	r := Report{Claude: &Claude{SevenDay: &Window{Used: 99}, At: now}, Policy: DefaultPolicy()}
	r.Pace = r.Paces(now)

	assert.Empty(t, r.Pace)

	_, waits := r.LoopWaits(PlanClaude)
	assert.False(t, waits)

	_, waits = Report{Policy: DefaultPolicy()}.LoopWaits(PlanCodex)
	assert.False(t, waits)
}

// Collect reads the pace with the plans, and In moves its reset to the reader's clock.
func TestCollectReadsThePace(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()

	_, err := Tap(dir, []byte(`{"rate_limits":{"seven_day":{"used_percentage":70,"resets_at":`+
		strconv.FormatInt(now.Add(6*24*time.Hour).Unix(), 10)+`}}}`), now)
	require.NoError(t, err)

	r, err := Collect(dir, nil, DefaultPolicy(), now)
	require.NoError(t, err)

	p, waits := r.LoopWaits(PlanClaude)
	assert.True(t, waits, "70% with a seventh of the week gone")
	assert.InDelta(t, 100.0/7, p.Line, 0.1)

	loc := time.FixedZone("x", 2*3600)
	moved, _ := r.In(loc).PaceOf(PlanClaude)
	assert.Equal(t, loc, moved.Resets.Location())
}

// Ahead of the line, background work waits; from pace_normal points ahead normal work waits too; pace_normal 0 (off, the default) never
// keeps normal work back, and a plan under the line, unpaced or with no pace keeps nothing back.
func TestPaceWaitsByClass(t *testing.T) {
	now := time.Date(2030, 1, 8, 12, 0, 0, 0, time.UTC)
	half := now.Add(84 * time.Hour)

	at := func(used float64, policy Policy) Report {
		r := Report{Claude: &Claude{SevenDay: &Window{Used: used, Resets: paceAt(half)}, At: now}, Policy: policy}
		r.Pace = r.Paces(now)

		return r
	}

	cases := []struct {
		name   string
		used   float64
		policy func(*Policy)
		want   Waits
	}{
		{"under the line", 49, nil, Waits{}},
		{"on the line", 50, nil, Waits{}},
		{"a little ahead", 55, nil, Waits{Background: true}},
		{"just short of pace_normal", 59.9, nil, Waits{Background: true}},
		{"pace_normal ahead", 60, nil, Waits{Background: true, Normal: true}},
		{"far ahead", 90, nil, Waits{Background: true, Normal: true}},
		{"pace_normal off", 90, func(p *Policy) { p.Claude.PaceNormal = 0 }, Waits{Background: true}},
		{"pace_normal 30", 70, func(p *Policy) { p.Claude.PaceNormal = 30 }, Waits{Background: true}},
		{"pace off", 90, func(p *Policy) { p.Claude.Pace = false }, Waits{}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			policy := DefaultPolicy()
			policy.Claude.PaceNormal = SuggestedPaceNormal

			if c.policy != nil {
				c.policy(&policy)
			}

			_, got := at(c.used, policy).PaceWaits(PlanClaude)
			assert.Equal(t, c.want, got)

			_, loop := at(c.used, policy).LoopWaits(PlanClaude)
			assert.Equal(t, c.want.Background, loop, "loop work is background work")
		})
	}

	_, got := at(90, DefaultPolicy()).PaceWaits(PlanClaude)
	assert.Equal(t, Waits{Background: true}, got, "pace_normal is off by default")

	_, got = Report{Policy: DefaultPolicy()}.PaceWaits(PlanCodex)
	assert.Equal(t, Waits{}, got, "no reading, no pace: nothing waits")
}
