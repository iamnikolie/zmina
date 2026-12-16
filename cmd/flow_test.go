package cmd

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/flow"
)

// flowCrew is a crew whose log tells of two tasks landed today (in the crew's zone) and one red gate: T-1 worked 10m and waited 30m, T-2
// worked 30m and waited 90m.
func flowCrew(t *testing.T) string {
	t.Helper()

	file := testCrew(t, "")

	c, err := crew.Load(file)
	require.NoError(t, err)

	mid := cli.DayStart(time.Now(), c.Location())
	at := func(m int) time.Time { return mid.Add(time.Duration(m) * time.Minute) }

	log := cli.EventLog(c)

	for _, e := range []events.Event{
		{TS: at(0), Event: "task", Task: "T-1", Detail: "new: first"},
		{TS: at(0), Event: "task", Task: "T-2", Detail: "new: second"},
		{TS: at(1), Event: "accepted", Task: "T-1"}, {TS: at(11), Event: "result", Task: "T-1"}, {TS: at(20), Event: "task", Task: "T-1", Detail: "done"},
		{TS: at(2), Event: "accepted", Task: "T-2"}, {TS: at(32), Event: "result", Task: "T-2"}, {TS: at(40), Event: "task", Task: "T-2", Detail: "done, note: ok"},
		{TS: at(43), Event: "review-reopened", Task: "T-3", Detail: "T-4 rejected it (round 1 of 2)"},
		{TS: at(44), Event: "review", Task: "T-5", Detail: "round 2 of 2: T-5 of T-3 (rule 5: review)"},
		{TS: at(45), Event: "loop-gate", Task: "T-2", Detail: "red: make verify failed"},
		{TS: at(50), Event: "loop-merged", Task: "T-1", Detail: "main 1 -> 2"}, {TS: at(130), Event: "reached", Task: "T-2", Detail: "main 3 by merge"},
	} {
		require.NoError(t, log.Add(e))
	}

	return file
}

// zmina flow prints a line for the day, and --json the same in seconds; zmina ls carries today's line.
func TestFlowPrintsTheDayAndLsCarriesIt(t *testing.T) {
	file := flowCrew(t)

	c, err := crew.Load(file)
	require.NoError(t, err)

	today := cli.DayStart(time.Now(), c.Location()).Format(time.DateOnly)
	line := "2 landed · work 20m · wait 1h (p90 1h30m) · 1 red gate · result to close 9m · lead 1h30m (p90 2h10m) · 1 repeat review (1 reject)"

	out, _, err := zm(t, file, "flow", "--since", "2d")
	require.NoError(t, err)
	assert.Equal(t, today+"  "+line+"\n", out)

	out, _, err = zm(t, file, "flow", "--json")
	require.NoError(t, err)

	var rows []flowRow

	require.NoError(t, json.Unmarshal([]byte(out), &rows))
	assert.Equal(t, []flowRow{{Date: today, Landed: 2, WorkN: 2, WorkMedianS: 1200, WaitN: 2, WaitMedianS: 3600, WaitP90S: 5400, RedGates: 1,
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
