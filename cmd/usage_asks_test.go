package cmd

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/usage"
)

// zmina usage says each role's questions to the owner of the last 7 days against its ask_budget, and how many lapsed
// unanswered; a role with a budget that asked nothing shows at 0; --role, --json and a peer's cells carry it.
func TestUsageShowsAsks(t *testing.T) {
	file := testCrew(t, "  dev:\n    ask_budget: 3\n  planner:\n  devops:\n    ask_budget: 2\n")

	for role, qs := range map[string][]string{"dev": {"Rename the flag?", "Which region?"}, "planner": {"Split the epic?"}} {
		t.Setenv("ZMINA_ROLE", role)

		for _, q := range qs {
			_, _, err := zm(t, file, "todo", "add", "--option", "yes", "--option", "no", "--rec", "yes", q)
			require.NoError(t, err)
		}
	}

	ids := map[string]string{}

	for _, a := range mustScan(t, file) {
		ids[a.Text] = a.ID
	}

	// Closed past its until, its recommendation taken: a lapse in the week (one at the default shelf: TestAskBudgetCountsLapsedForAWeek).
	putAsk(t, file, ids["Which region?"], func(a *asks.Ask) {
		a.State, a.Passed = asks.Yes, a.Created.Add(time.Hour)
	})

	out, _, err := zm(t, file, "usage")
	require.NoError(t, err)
	assert.Contains(t, out, "\nAsks to the owner, last 7 days: dev 2 of 3 (1 lapsed unanswered), planner 1, devops 0 of 2.\n")

	out, _, err = zm(t, file, "usage", "--role", "dev#2")
	require.NoError(t, err)
	assert.Contains(t, out, "Asks to the owner, last 7 days: dev 2 of 3 (1 lapsed unanswered).", "an instance's role")

	out, _, err = zm(t, file, "usage", "--json")
	require.NoError(t, err)

	var report usageReport
	require.NoError(t, json.Unmarshal([]byte(out), &report))
	require.Len(t, report.Asks, 3)
	assert.Equal(t, usage.Ask{Node: report.Asks[0].Node, Crew: report.Asks[0].Crew, Role: "dev", Asked: 2, Lapsed: 1, Budget: 3}, report.Asks[0])

	out, _, err = zm(t, file, "usage", "--all", "--local", "--cells")
	require.NoError(t, err)

	var pc peerCells
	require.NoError(t, json.Unmarshal([]byte(out), &pc))
	assert.Len(t, pc.Asks, 3, "a peer answers --all with its roles' asks too")
}

// A crew where no role asked and none has a budget says nothing of asks.
func TestUsageSaysNoAsksWhenNone(t *testing.T) {
	file := testCrew(t, "  dev:\n")

	out, _, err := zm(t, file, "usage")
	require.NoError(t, err)
	assert.NotContains(t, out, "Asks to the owner")
}

// mustScan is every ask of the crew in file.
func mustScan(t *testing.T, file string) []asks.Ask {
	t.Helper()

	all, _, err := cli.AskStore(mustCrew(t, file)).Scan()
	require.NoError(t, err)

	return all
}
