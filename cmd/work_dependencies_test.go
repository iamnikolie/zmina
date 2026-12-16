package cmd

import (
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/working"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/stretchr/testify/require"
)

func TestWorkRejectsCircularWait(t *testing.T) {
	file := testCrew(t, workCrewRoles)
	for range 3 {
		newWork(t, file)
	}
	wait := func(id, on string) error {
		_, _, err := zm(t, file, "work", "wait", id, "work", "--what", on)
		return err
	}
	require.ErrorContains(t, wait("W-1", "1"), "W-1 -> W-1")
	require.NoError(t, wait("W-1", "w-2"))
	require.NoError(t, wait("W-2", "W-3"))
	require.NoError(t, wait("W-3", "beta/office/W-1"))
	before := getWork(t, file, "W-3")
	require.ErrorContains(t, wait("W-3", "W-1"), "W-3 -> W-1 -> W-2 -> W-3")
	require.Equal(t, before, getWork(t, file, "W-3"))
	_, _, err := zm(t, file, "work", "part", "W-1", "W-3")
	require.ErrorContains(t, err, "W-3 -> W-1 -> W-2 -> W-3")
	require.Empty(t, getWork(t, file, "W-1").Parents)
	_, _, err = zm(t, file, "work", "wait", "W-1", "-")
	require.NoError(t, err)
	_, _, err = zm(t, file, "work", "part", "W-1", "W-3")
	require.NoError(t, err)
	require.ErrorContains(t, wait("W-1", "W-2"), "W-1 -> W-2 -> W-3 -> W-1")
	require.Error(t, wait("W-1", "W-99"))
}

func TestWorkStallSkipsParkedOnly(t *testing.T) {
	file := testCrew(t, workCrewRoles)
	newWork(t, file)
	_, _, err := zm(t, file, "task", "new", "dev", "--work", "W-1", "prepare a release")
	require.NoError(t, err)
	c, err := crew.Load(file)
	require.NoError(t, err)
	store := cli.TaskStore(c)
	step, err := store.Get("T-1")
	require.NoError(t, err)
	step.State, step.Later = task.Parked, "L-1"
	require.NoError(t, store.Put(step))
	later := time.Now().Add(working.StuckAfter + time.Hour)
	workBeatRun(t, file, later)
	workBeatRun(t, file, later.Add(2*working.StuckAfter))
	all, _, err := cli.AskStore(c).Scan()
	require.NoError(t, err)
	require.Empty(t, all)
}
