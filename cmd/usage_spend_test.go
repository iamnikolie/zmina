package cmd

import (
	"encoding/json"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/usage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The page's "today" is on the clock the cells' days are: the crew's. With the machine 14 hours ahead of UTC and the crew
// 12 behind, the two are never on one date, and a reply made now is today's.
func TestUICostTodayIsTheCrewsDay(t *testing.T) {
	crewFile := usageZoneCrew(t, time.FixedZone("far east", 14*3600), "timezone: Etc/GMT+12\n", time.Now())

	got := (&app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: crewFile}}).readUICost()

	assert.InDelta(t, 0.080016, got.Today, 1e-9)
	assert.InDelta(t, 0.080016, got.Week, 1e-9)
}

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

	var report usage.Report
	require.NoError(t, json.Unmarshal([]byte(out), &report))
	require.Len(t, report.Asks, 3)
	assert.Equal(t, usage.Ask{Node: report.Asks[0].Node, Crew: report.Asks[0].Crew, Role: "dev", Asked: 2, Lapsed: 1, Budget: 3}, report.Asks[0])

	out, _, err = zm(t, file, "usage", "--all", "--local", "--cells")
	require.NoError(t, err)

	var pc usage.PeerCells
	require.NoError(t, json.Unmarshal([]byte(out), &pc))
	assert.Len(t, pc.Asks, 3, "a peer answers --all with its roles' asks too")
}

func TestMorningRunsOnlyAtHome(t *testing.T) {
	file, projects, name := usageCrew(t, "timezone: UTC\n"+spreadDecl)
	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	usageWrite(t, filepath.Join(projects, "-work", "s1.jsonl"), `{"type":"agent-name","agentName":"`+name+`"}`+"\n"+usageTurn("work", at))
	a := (&app{App: &cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard}}).wired()
	for _, node := range []string{"beta", "unknown"} {
		asNode(t, node)
		a.Beat("morning", at.Add(20*time.Hour))
		st, e := shift.Read(filepath.Dir(file))
		require.NoError(t, e)
		assert.Empty(t, st.MorningDay)
		assert.Empty(t, st.Notes)
	}
	asNode(t, "alpha")
	a.Beat("morning", at.Add(20*time.Hour))
	st, e := shift.Read(filepath.Dir(file))
	require.NoError(t, e)
	assert.Len(t, st.Notes, 1)
}
