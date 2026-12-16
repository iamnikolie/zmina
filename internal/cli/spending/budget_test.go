package spending

import (
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

func TestCrossed(t *testing.T) {
	cells := []cost.Cell{
		{Role: "dev", Task: "T-1", Day: "2026-10-26", Cost: 12},
		{Role: "dev", Task: "T-1", Day: "2026-10-25", Cost: 30},
		{Role: "ops", Task: "shared T-1+T-2", Day: "2026-10-26", Cost: 4},
	}

	got := crossed(cells, map[string]float64{"dev": 10, "ops": 5},
		[]task.Task{{ID: "T-1", Role: "dev", Budget: 40}, {ID: "T-2", Role: "ops", Budget: 1}}, "2026-10-26")

	assert.Equal(t, []cli.BudgetOver{
		{Key: "role:dev:2026-10-26", Note: "budget: dev spent $12.00 today (API-equivalent), over its $10.00 a day"},
		{Key: "task:T-1:40", Note: "budget: T-1 (dev) cost $42.00 so far (API-equivalent), over its $40.00"},
	}, got, "a day's spend counts for a role, a task's own turns for it — not the ones it shares")
}

func TestNoBudgetReadsNothing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	crewFile := testCrew(t, "  dev:\n")
	a := over(&cli.App{Out: io.Discard, Err: io.Discard, CrewFile: crewFile})
	a.budgetTick(time.Now())

	st, err := shift.Read(filepath.Dir(crewFile))
	require.NoError(t, err)
	assert.True(t, st.BudgetAt.IsZero(), "no budget: the check never ran")
}
