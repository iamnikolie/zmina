package spending

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/budget"
	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeAgy is an agy whose `usage --json` prints the recorded sample and counts its calls in a file beside it.
func fakeAgy(t *testing.T) (bin, calls string) {
	t.Helper()

	dir := t.TempDir()
	sample, err := filepath.Abs(filepath.Join("..", "..", "limits", "testdata", "agy-usage.json"))
	require.NoError(t, err)

	bin, calls = filepath.Join(dir, "agy"), filepath.Join(dir, "calls")
	script := "#!/bin/sh\n[ \"$1 $2\" = \"usage --json\" ] || exit 2\necho x >> '" + calls + "'\ncat '" + sample + "'\n"
	require.NoError(t, os.WriteFile(bin, []byte(script), 0o700))

	return bin, calls
}

func agyCalls(t *testing.T, path string) int {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return 0
	}

	require.NoError(t, err)

	return strings.Count(string(raw), "x")
}

func TestLimitsShowsAgyPoolsOfACrewWithAnAntigravitySeat(t *testing.T) {
	bin, calls := fakeAgy(t)

	// No antigravity seat: agy is not asked, and nothing of it is shown.
	crewFile := testCrew(t, "  dev:\ntimezone: UTC\nantigravity: "+bin+"\n")

	out, _, err := zm(t, crewFile, "limits")
	require.NoError(t, err)
	assert.NotContains(t, out, "antigravity")
	assert.Zero(t, agyCalls(t, calls))

	crewFile = testCrew(t, "  dev:\n  gem:\n    runtime: antigravity\n    model: gemini-4-neon-high\ntimezone: UTC\nantigravity: "+bin+"\n")

	out, _, err = zm(t, crewFile, "limits")
	require.NoError(t, err)
	assert.Contains(t, out, "antigravity-gemini   5h ")
	assert.Contains(t, out, "antigravity-3p       5h 0%  week 0%")
	assert.Contains(t, out, "antigravity-gemini: warn 75%, checkpoint 90%, hold 5h 97%, week off")
	assert.Equal(t, 1, agyCalls(t, calls))

	out, _, err = zm(t, crewFile, "limits", "--json")
	require.NoError(t, err)
	assert.Equal(t, 2, agyCalls(t, calls), "zmina limits asks afresh")

	var r limits.Report
	require.NoError(t, json.Unmarshal([]byte(out), &r))
	require.NotNil(t, r.AntigravityGemini)
	require.NotNil(t, r.Antigravity3P)
	assert.InDelta(t, 11.29, r.AntigravityGemini.Week.Used, 0.01)
	require.NotNil(t, r.Thresholds.AntigravityGemini)
	assert.Equal(t, limits.Share(97), r.Thresholds.AntigravityGemini.HoldOf(limits.WindowFiveHour))

	// The beat's snapshot takes the kept reading.
	a := over(&cli.App{Out: &strings.Builder{}, Err: &strings.Builder{}, CrewFile: crewFile})

	snap := budget.LimitsSnapshot(a.App, time.Now())
	require.NotNil(t, snap)
	require.NotNil(t, snap.AntigravityGemini)
	assert.Equal(t, 2, agyCalls(t, calls), "within five minutes the beat does not run agy")
}

func TestLimitsTextShowsAgyPoolsWhenRead(t *testing.T) {
	r := limits.Report{
		AntigravityGemini: &limits.Antigravity{
			FiveHour: &limits.Window{Used: 45, Resets: at2(limitsNow.Add(42 * time.Minute))},
			Week:     &limits.Window{Used: 11, Resets: at2(limitsNow.Add(6*24*time.Hour + 16*time.Hour))},
			At:       limitsNow, Source: "agy usage",
		},
		Antigravity3P: &limits.Antigravity{FiveHour: &limits.Window{}, Week: &limits.Window{}, At: limitsNow, Source: "agy usage"},
		Policy:        limits.DefaultPolicy(),
	}
	r.Pace = r.Paces(limitsNow)

	var out strings.Builder
	require.NoError(t, writeLimits(&out, r, limitsNow))

	assert.Contains(t, out.String(), "antigravity-gemini   5h 45%  week 11%   5h resets 21:40 · week resets 15 Jan 12:58   seen just now\n")
	assert.Contains(t, out.String(), "antigravity-3p       5h 0%  week 0%")
	assert.Contains(t, out.String(), "· antigravity-gemini off · antigravity-3p off\n", "agy's pools are not paced")
}
