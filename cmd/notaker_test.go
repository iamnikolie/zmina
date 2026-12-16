package cmd

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// passDispatcherCrew is a test crew whose dispatcher runs runtime: pass, beside a dev that takes tasks.
func passDispatcherCrew(t *testing.T) string {
	t.Helper()

	return testCrew(t, "    runtime: pass\n  dev:\n")
}

func switchDispatcherToPass(t *testing.T, file string) {
	t.Helper()

	raw := string(mustRead(t, file))
	require.Contains(t, raw, "    boot: hello\n")
	require.NoError(t, os.WriteFile(file, []byte(strings.Replace(raw, "    boot: hello\n", "    boot: hello\n    runtime: pass\n", 1)), 0o600))
}

// Neither a new assignment nor a transfer can leave a task with the pass.
func TestPassDispatcherIsGivenNoTaskByHand(t *testing.T) {
	file := passDispatcherCrew(t)

	_, _, err := zm(t, file, "task", "new", "dispatcher", "sort the inbox")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "dispatcher runs runtime: pass")
	assert.Contains(t, err.Error(), "takes no task")

	out, _, err := zm(t, file, "task", "ls", "--all")
	require.NoError(t, err)
	assert.NotContains(t, out, "T-1", "nothing is made")

	out, _, err = zm(t, file, "task", "new", "dev", "fix the login")
	require.NoError(t, err)
	assert.Contains(t, out, "T-1 · dev")

	_, _, err = zm(t, file, "task", "set", "T-1", "--role", "dispatcher")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "takes no task")
	assert.Equal(t, "dev", readTaskFile(t, file, "T-1")["role"], "the task stays with dev")
}

// A refused take or sweep keeps the parked item available.
func TestPassDispatcherIsGivenNoSweep(t *testing.T) {
	file := passDispatcherCrew(t)

	id := parked(t, file, "update the deployment guide", 40*day, nil)

	_, _, err := zm(t, file, "later", "take", id, "dispatcher", "--resume")
	require.ErrorContains(t, err, "takes no task")
	it, err := cli.LaterStore(mustCrew(t, file)).Get(id)
	require.NoError(t, err)
	assert.True(t, it.Open())

	_, _, err = zm(t, file, "later", "sweep", "dispatcher")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "takes no task")

	out, _, err := zm(t, file, "task", "ls", "--all")
	require.NoError(t, err)
	assert.NotContains(t, out, "T-1", "no sweep task is made")
}

// A work whose last step the dispatcher did (before it ran runtime: pass) gets no reminder step for it when its answer from
// outside is late: the owner is asked, as when no role worked on it, and no step is made to sit unaccepted.
func TestPassDispatcherDraftsNoReminder(t *testing.T) {
	file := testCrew(t, workCrewRoles)

	_, _, err := zm(t, file, "work", "new", "--title", "The client has our answer on the dates", "--why", "the client asked",
		"--done-when", "the answer is sent and he replied")
	require.NoError(t, err)

	_, _, err = zm(t, file, "task", "new", "dispatcher", "--work", "W-1", "write the answer")
	require.NoError(t, err)

	_, _, err = zm(t, file, "task", "done", "T-1")
	require.NoError(t, err)

	_, _, err = zm(t, file, "work", "wait", "W-1", "outside", "--what", "the client's reply", "--until", "2d")
	require.NoError(t, err)

	switchDispatcherToPass(t, file)

	workBeatRun(t, file, time.Now().Add(3*24*time.Hour))
	assert.Nil(t, getWork(t, file, "W-1").Wait)

	c := mustCrew(t, file)

	all, _, err := cli.TaskStore(c).Scan()
	require.NoError(t, err)
	assert.Len(t, all, 1, "no reminder step is made")

	asked, _, err := cli.AskStore(c).Scan()
	require.NoError(t, err)

	var titles []string
	for _, it := range asked {
		if it.Work == "W-1" {
			titles = append(titles, it.Title)
		}
	}

	assert.True(t, slices.ContainsFunc(titles, func(s string) bool { return strings.Contains(s, "remind, or wait longer?") }),
		"the owner is asked: %q", titles)
}

func TestPassRefusesFirstStepBeforeFilingWork(t *testing.T) {
	file := passDispatcherCrew(t)
	args := []string{"work", "new", "--title", "The letter is sent", "--why", "the client asked", "--done-when", "the client replied"}
	for _, flags := range [][]string{{"--plan", "dispatcher"}, {"--step", "dispatcher", "--asked", "draft the letter"}} {
		_, _, err := zm(t, file, append(args, flags...)...)
		require.ErrorContains(t, err, "takes no task")
	}

	out, _, err := zm(t, file, append(args, "--plan", "dev")...)
	require.NoError(t, err)
	assert.Contains(t, out, "W-1 ·")
	assert.Contains(t, out, "T-1 · dev")
}

func TestPassRefusesOldNameAndTaskStart(t *testing.T) {
	file := testCrew(t, "    runtime: pass\n    was: [old]\n  dev:\n")
	_, _, err := zm(t, file, "task", "new", "old", "sort the inbox")
	require.ErrorContains(t, err, "dispatcher runs runtime: pass")

	_, _, err = zm(t, file, "task", "new", "dev", "draft a reply")
	require.NoError(t, err)
	before := readTaskFile(t, file, "T-1")
	for _, args := range [][]string{
		{"task", "set", "T-1", "--role", "old"},
		{"up", "dispatcher", "--task", "T-1"},
		{"up", "dispatcher", "--task", "T-1", "--resume=last"},
	} {
		_, _, err := zm(t, file, args...)
		require.ErrorContains(t, err, "dispatcher runs runtime: pass", args)
		assert.Equal(t, before, readTaskFile(t, file, "T-1"))
	}
}

func TestPassDoesNotTakeContinuationOfOldTask(t *testing.T) {
	file := testCrew(t, "  dev:\nroutes:\n  - continuation: {}\n  - pool: {seats: [dev]}\n")
	_, _, err := zm(t, file, "task", "new", "dispatcher", "read the inbox")
	require.NoError(t, err)
	_, _, err = zm(t, file, "task", "done", "T-1")
	require.NoError(t, err)

	switchDispatcherToPass(t, file)
	_, _, err = zm(t, file, "task", "new", "--route", "--after", "T-1", "reply to the client")
	require.NoError(t, err)
	assert.Equal(t, "dev", readTaskFile(t, file, "T-2")["role"])
}
