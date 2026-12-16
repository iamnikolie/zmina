package cmd

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/antigravity"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/budget"
	"github.com/iamnikolie/zmina/internal/cli/spending"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/flow"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/usage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An Antigravity seat's turns come from its bridge's usage journal: priced at Gemini's rates, or Claude's for a
// claude-* model agy runs, and given to the task the role holds.
func TestAntigravityUsageIsPricedAndGivenToTheTask(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	crewFile := testCrew(t, "  dev:\n    runtime: antigravity\n    model: gemini-4-neon-high\n")
	_, _, err := zm(t, crewFile, "task", "new", "dev", "fix", "login")
	require.NoError(t, err)

	reg := antigravity.Registry{Dir: filepath.Join(filepath.Dir(crewFile), "antigravity")}
	at := time.Now().Add(time.Second)
	// $3 × 0.1 + $0.15 × 0.02 + $15 × 0.001 = $0.318
	require.NoError(t, reg.SaveUsage(antigravity.Usage{Session: "s1", Turn: "1", Role: "dev", Group: "dev", Model: "gemini-4-neon-high",
		Tokens:  antigravity.Tokens{Input: 100_000, Read: 20_000, Output: 1000, Thought: 900, Total: 121_000},
		Message: registry.Message{At: at, Cwd: "/work", Trigger: registry.TriggerHandoff}}))
	// $2 × 0.01 + $0.10 × 0.1 + $10 × 0.001 + $2.50 × 0.001 = $0.0425
	require.NoError(t, reg.SaveUsage(antigravity.Usage{Session: "s1", Turn: "2", Role: "dev", Group: "dev", Model: "claude-sonnet-5-5-low",
		Tokens:  antigravity.Tokens{Input: 10_000, Read: 100_000, Write: 1000, Output: 1000, Total: 112_000},
		Message: registry.Message{At: at.Add(time.Second), Cwd: "/work", Trigger: registry.TriggerOwner}}))

	out, _, err := zm(t, crewFile, "usage", "--json")
	require.NoError(t, err)

	var rep usage.Report
	require.NoError(t, json.Unmarshal([]byte(out), &rep))
	require.Len(t, rep.Rows, 1)
	assert.Equal(t, "dev", rep.Rows[0].Key)
	assert.Equal(t, 2, rep.Total.Turns)
	assert.InDelta(t, .3605, rep.Total.Cost, 1e-9)
	assert.Empty(t, rep.Missing, "every model agy ran is priced")

	out, _, err = zm(t, crewFile, "usage", "--by", "model")
	require.NoError(t, err)
	assert.Contains(t, out, "gemini-4-neon")
	assert.Contains(t, out, "claude-sonnet-5-5")

	out, _, err = zm(t, crewFile, "task", "show", "1")
	require.NoError(t, err)
	assert.Contains(t, out, "cost: $0.360 API-equivalent · 2 turns · gemini-4-neon 88% · sonnet-5.5 12%")
}

func TestBudgetTick(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	crewFile := testCrew(t, "  dev:\n    budget: 0.05\n")
	dir := filepath.Dir(crewFile)
	proj := filepath.Join(dir, "ns", "projects", "-work")
	require.NoError(t, os.MkdirAll(proj, 0o700))

	_, _, err := zm(t, crewFile, "task", "new", "dev", "--budget", "0.01", "fix", "the", "login")
	require.NoError(t, err)

	// The reply's time carries its fraction, as Claude Code's does: it is after the task's, whatever second the task began in.
	name := strings.TrimPrefix(strings.SplitN(string(mustRead(t, crewFile)), "\n", 2)[0], "name: ")
	body := `{"type":"agent-name","agentName":"` + name + `-dev"}` + "\n" + `{"type":"assistant","timestamp":"` +
		time.Now().UTC().Format(time.RFC3339Nano) + `","cwd":"/work","message":{"id":"m1","model":"claude-opus-5-5",` +
		`"usage":{"input_tokens":4,"cache_creation_input_tokens":0,"cache_read_input_tokens":200000,` +
		`"output_tokens":2000}}}` + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(proj, "s1.jsonl"), []byte(body), 0o600))

	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: crewFile}}
	now := time.Now()
	notes := func() []string {
		st, err := shift.Read(dir)
		require.NoError(t, err)

		return st.Notes
	}

	a.wired().Beat("budget", now)
	assert.Equal(t, []string{
		"budget: dev spent $0.080 today (API-equivalent), over its $0.050 a day",
		"budget: T-1 (dev) cost $0.080 so far (API-equivalent), over its $0.010",
	}, notes())

	shiftSaved := func(fn func(s *shift.Shift)) {
		require.NoError(t, a.WithState(func(s *shift.Shift) error { fn(s); return nil }))
	}
	shiftSaved(func(s *shift.Shift) { s.State.Notes = nil })

	a.wired().Beat("budget", now.Add(spending.BudgetEvery))
	assert.Empty(t, notes(), "each crossed budget is told once")

	out, _, err := zm(t, crewFile, "task", "show", "1")
	require.NoError(t, err)
	assert.Contains(t, out, "· over its $0.010 budget")

	_, _, err = zm(t, crewFile, "task", "set", "1", "--budget", "5")
	require.NoError(t, err)

	out, _, err = zm(t, crewFile, "task", "show", "1")
	require.NoError(t, err)
	assert.Contains(t, out, "· within its $5.00 budget")
	assert.Contains(t, out, "task  budget $5")

	_, _, err = zm(t, crewFile, "task", "set", "1", "--budget", "lots")
	assert.ErrorContains(t, err, "a number of dollars")
}

// zmina flow prints a line for the day, and --json the same in seconds; zmina ls carries today's line.
func TestFlowPrintsTheDayAndLsCarriesIt(t *testing.T) {
	file := flowCrew(t)

	c, err := crew.Load(file)
	require.NoError(t, err)

	today := budget.DayStart(time.Now(), c.Location()).Format(time.DateOnly)
	line := "2 landed · work 20m · wait 1h (p90 1h30m) · 1 red gate · result to close 9m · lead 1h30m (p90 2h10m) · 1 repeat review (1 reject)"

	out, _, err := zm(t, file, "flow", "--since", "2d")
	require.NoError(t, err)
	assert.Equal(t, today+"  "+line+"\n", out)

	out, _, err = zm(t, file, "flow", "--json")
	require.NoError(t, err)

	var rows []flow.Row

	require.NoError(t, json.Unmarshal([]byte(out), &rows))
	assert.Equal(t, []flow.Row{{Date: today, Landed: 2, WorkN: 2, WorkMedianS: 1200, WaitN: 2, WaitMedianS: 3600, WaitP90S: 5400, RedGates: 1,
		ResultToCloseN: 2, ResultToCloseMedianS: 510, LeadN: 2, LeadMedianS: 5400, LeadP90S: 7800,
		RepeatReviews: []flow.RepeatReview{{Task: "T-3", Review: "T-5", Round: 2, Cause: "reject"}},
	}}, rows)

	out, _, err = zm(t, file, "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "\nflow today: "+line+"\n")

	out, _, err = zm(t, file, "ls", "--wide")
	require.NoError(t, err)
	assert.Contains(t, out, "\nflow today: "+line+"\n")
}

// No landing today: no line in ls, and flow says so in words, and an empty list in JSON.
func TestFlowSaysNothingOnADayNothingLanded(t *testing.T) {
	file := testCrew(t, "")

	out, _, err := zm(t, file, "ls")
	require.NoError(t, err)
	assert.NotContains(t, out, "flow today")

	out, _, err = zm(t, file, "flow")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(out, "no task landed since "), out)

	out, _, err = zm(t, file, "flow", "--json")
	require.NoError(t, err)
	assert.JSONEq(t, "[]", out)

	_, _, err = zm(t, file, "flow", "--since", "soon")
	require.ErrorContains(t, err, "90m, 12h or 3d")
}

func TestReportCLIRepeatCountsAndExplicitRemoval(t *testing.T) {
	crew := testCrew(t, "")
	for i := 0; i < 2; i++ {
		_, _, err := zm(t, crew, "report", "Ready", "--key", "T-1/review")
		require.NoError(t, err)
	}
	out, _, err := zm(t, crew, "report", "ls", "--json")
	require.NoError(t, err)
	assert.Contains(t, out, `"count": 2`)
	out, _, err = zm(t, crew, "queue", "ls")
	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(out, "report T-1/review: Ready"))
	_, _, err = zm(t, crew, "report", "drop", "T-1/review")
	require.NoError(t, err)
	out, _, err = zm(t, crew, "report", "ls")
	require.NoError(t, err)
	assert.Empty(t, out)
}
