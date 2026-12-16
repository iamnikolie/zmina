package cmd

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/stretchr/testify/require"
)

func TestAutonomyBlocksTeamAndAllowsOwner(t *testing.T) {
	file := testCrew(t, "  dev: {}\n  qa: {}\n")
	raw := string(mustRead(t, file))
	writeLimit := func(n string) { require.NoError(t, os.WriteFile(file, []byte("autonomy_budget: "+n+"\n"+raw), 0600)) }
	writeLimit("-1")
	_, _, err := zm(t, file, "autonomy")
	require.ErrorContains(t, err, "autonomy_budget")
	writeLimit("1")
	t.Setenv("ZMINA_ROLE", "dispatcher")
	_, _, err = zm(t, file, "task", "new", "dev", "Prepare a guide")
	require.NoError(t, err)
	t.Setenv("ZMINA_ROLE", "qa")
	_, _, err = zm(t, file, "task", "new", "qa", "Check a guide")
	require.ErrorContains(t, err, "exhausted")
	t.Setenv("ZMINA_ROLE", "dev")
	_, _, err = zm(t, file, "execution", "run", "1", "write", "--", "unused")
	require.ErrorContains(t, err, "exhausted")
	t.Setenv("ZMINA_ROLE", "")
	out, _, err := zm(t, file, "autonomy")
	require.NoError(t, err)
	require.Contains(t, out, "1/1 reserved")
	require.Contains(t, out, "dispatcher  task/T-1")
	out, _, err = zm(t, file, "task", "new", "qa", "Review")
	require.NoError(t, err)
	require.True(t, strings.Contains(out, "T-2"))
	c, err := crew.Load(file)
	require.NoError(t, err)
	store := cli.TaskStore(c)
	_, err = store.AddAt(task.Task{By: "peer", Role: "dev", ID: "T-3"}, time.Now())
	require.ErrorContains(t, err, "exhausted")
	_, err = store.Add(task.Task{By: "schedule", Role: "qa"}, time.Now())
	require.ErrorContains(t, err, "exhausted")
	_, err = store.Get("T-3")
	require.Error(t, err)
}

func TestAutonomyExistingReservationPrecedesBudget(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	c, err := crew.Load(file)
	require.NoError(t, err)
	c.AutonomyBudget = 1
	store := cli.TaskStore(c)
	now := time.Now()
	x := task.Task{ID: "T-1", Role: "dev", By: "peer"}
	_, err = store.AddAt(x, now.AddDate(0, 0, -1))
	require.NoError(t, err)
	_, err = store.AddAt(x, now)
	require.ErrorIs(t, err, task.ErrExists)
	_, err = store.Add(task.Task{Role: "dev", By: "schedule"}, now)
	require.NoError(t, err)
	_, err = store.AddAt(x, now)
	require.ErrorIs(t, err, task.ErrExists)
}
