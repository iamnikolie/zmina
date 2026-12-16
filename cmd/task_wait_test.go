package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/task"
)

// waitClock is the time of a wait that spends none: each pause moves the clock on and runs onPause with its number, from one,
// where a test does what another process does while the command waits.
type waitClock struct {
	now     time.Time
	pauses  []time.Duration
	onPause func(n int)
}

func newWaitClock() *waitClock {
	return &waitClock{now: time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)}
}

func (w *waitClock) clock() *cli.PollClock {
	return &cli.PollClock{
		NowFunc: func() time.Time { return w.now },
		SleepFunc: func(d time.Duration) {
			w.pauses = append(w.pauses, d)
			w.now = w.now.Add(d)

			if w.onPause != nil {
				w.onPause(len(w.pauses))
			}
		},
	}
}

// runWaiting runs a command line on a crew file as $ZMINA_ROLE, over clk and ctx.
func runWaiting(t *testing.T, ctx context.Context, file string, clk *waitClock, args ...string) (string, string, error) {
	t.Helper()

	var out, errb bytes.Buffer

	root := newRoot(&app{App: &cli.App{Out: &out, Err: &errb, Clock: clk.clock()}})
	root.SetArgs(append([]string{"--crew", file}, args...))
	err := root.ExecuteContext(ctx)

	return out.String(), errb.String(), err
}

// waitResultFile is a result's JSON with the crew's default sections, summary and done as given.
func waitResultFile(t *testing.T, summary, done string) string {
	t.Helper()

	raw, err := json.Marshal(map[string]string{"summary": summary, "done": done, "remaining": "none", "open_questions": "none",
		"artifacts": "none", "next_step": "none"})
	require.NoError(t, err)

	path := filepath.Join(t.TempDir(), "result.json")
	require.NoError(t, os.WriteFile(path, raw, 0o600))

	return path
}

// closeWaited closes task id on file as role ("" the owner's hand), with a result when summary is set, and goes back to being
// asker.
func closeWaited(t *testing.T, file, role, asker, id, summary, note string, state task.State) {
	t.Helper()

	as(t, role)
	defer as(t, asker)

	if summary != "" {
		_, errOut, err := zm(t, file, "task", "result", id, "--file", waitResultFile(t, summary, "looked it up"))
		require.NoError(t, err, errOut)
	}

	verb := "done"
	if state == task.Dropped {
		verb = "drop"
	}

	args := []string{"task", verb, id}
	if note != "" {
		args = append(args, "--note", note)
	}

	_, errOut, err := zm(t, file, args...)
	require.NoError(t, err, errOut)
}

// TestTaskNewWaitPrintsTheResultOfATaskClosedMeanwhile: alex asks dev and waits; while it sleeps another run (dev's) saves the
// result and closes the task, taking the state lock the wait must not hold. The answer is all stdout holds, and the wait is said
// once on stderr, with the pace 2s, 4s, 8s.
func TestTaskNewWaitPrintsTheResultOfATaskClosedMeanwhile(t *testing.T) {
	file := testCrew(t, "  alex: {}\n  dev: {}\n")
	as(t, "alex")

	clk := newWaitClock()
	clk.onPause = func(n int) {
		if n == 3 {
			closeWaited(t, file, "dev", "alex", "T-1", "The table has 12 rows.", "", task.Done)
		}
	}

	out, errOut, err := runWaiting(t, context.Background(), file, clk, "task", "new", "dev", "How", "many", "rows?", "--wait", "5m")
	require.NoError(t, err, errOut)

	assert.Equal(t, "summary:\nThe table has 12 rows.\n\ndone:\nlooked it up\n\nremaining:\nnone\n\nopen_questions:\nnone\n\nartifacts:\nnone\n\n"+
		"next_step:\nnone\n", out, "the result, each section that says something, whole and named, in the order of the role's shape")
	assert.Equal(t, []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second}, clk.pauses)
	assert.Equal(t, 1, strings.Count(errOut, "waiting up to 5m0s for T-1 to close"), errOut)
	assert.Contains(t, errOut, "T-1 · dev", "what the command says of the task it files goes to stderr")
	assert.Contains(t, errOut, "Ctrl-C stops the wait, the task stays as it is")
	assert.Equal(t, task.Done, readTask(t, file, "T-1").State)
}

// TestTaskNewWaitPrintsTheNoteAClosureCarries: a task closed with a note and no result answers with the note; one dropped answers
// with its note too, and says it was dropped on stderr, exit 0 as for any closed task.
func TestTaskNewWaitPrintsTheNoteAClosureCarries(t *testing.T) {
	for _, tc := range []struct {
		name   string
		state  task.State
		stderr string
	}{
		{"done", task.Done, ""},
		{"dropped", task.Dropped, "zmina: T-1 on this node was dropped by the owner's hand, not done"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := testCrew(t, "  alex: {}\n  dev: {}\n")
			as(t, "alex")

			clk := newWaitClock()
			clk.onPause = func(int) { closeWaited(t, file, "", "alex", "T-1", "", "use the archive", tc.state) }

			out, errOut, err := runWaiting(t, context.Background(), file, clk, "task", "new", "dev", "Which", "source?", "--wait", "1m")
			require.NoError(t, err, errOut)
			assert.Equal(t, "use the archive\n", out)

			if tc.stderr == "" {
				assert.NotContains(t, errOut, "not done")
			} else {
				assert.Contains(t, errOut, tc.stderr)
			}
		})
	}
}

// TestTaskNewWaitSaysAClosureWithNothingToPrint: done with no result and no note prints nothing and says so on stderr.
func TestTaskNewWaitSaysAClosureWithNothingToPrint(t *testing.T) {
	file := testCrew(t, "  alex: {}\n  dev: {}\n")
	as(t, "alex")

	clk := newWaitClock()
	clk.onPause = func(int) { closeWaited(t, file, "", "alex", "T-1", "", "", task.Done) }

	out, errOut, err := runWaiting(t, context.Background(), file, clk, "task", "new", "dev", "Ping", "--wait", "1m")
	require.NoError(t, err, errOut)
	assert.Empty(t, out)
	assert.Contains(t, errOut, "zmina: T-1 on this node is done, with no result and no note: dev said nothing to print")
}

// TestTaskNewWaitTimesOutWithTheTaskAsItWas: nothing closes the task; the wait runs out on the clock with exit code 124, the task
// open as filed, and the way to read its result later.
func TestTaskNewWaitTimesOutWithTheTaskAsItWas(t *testing.T) {
	file := testCrew(t, "  alex: {}\n  dev: {}\n")
	as(t, "alex")

	clk := newWaitClock()

	out, errOut, err := runWaiting(t, context.Background(), file, clk, "task", "new", "dev", "How", "many?", "--wait", "30s")
	require.Error(t, err)
	assert.Equal(t, 124, exitCode(err))
	assert.Empty(t, out)
	assert.Contains(t, errOut, "no answer in 30s: T-1 is still open with dev; T-1 stays as it is; read it when it closes: "+
		"zmina task result T-1 --full (zmina task show T-1 for where it is)")

	// 2s, 4s, 8s, 15s, then what is left of the 30s.
	assert.Equal(t, []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second, time.Second}, clk.pauses)
	assert.Equal(t, task.Open, readTask(t, file, "T-1").State)
}

// TestTaskNewWaitStoppedLeavesTheTaskAsItIs: Ctrl-C (the context ends) while it waits ends it with 130 and no change to the task.
func TestTaskNewWaitStoppedLeavesTheTaskAsItIs(t *testing.T) {
	file := testCrew(t, "  alex: {}\n  dev: {}\n")
	as(t, "alex")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	clk := newWaitClock()
	clk.onPause = func(n int) {
		if n == 2 {
			cancel()
		}
	}

	_, errOut, err := runWaiting(t, ctx, file, clk, "task", "new", "dev", "How", "many?", "--wait", "5m")
	require.Error(t, err)
	assert.Equal(t, 130, exitCode(err))
	assert.Contains(t, errOut, "stopped waiting: T-1 stays as it is; read it when it closes: zmina task result T-1 --full")
	assert.Equal(t, task.Open, readTask(t, file, "T-1").State)
	assert.Len(t, clk.pauses, 2)
}

// TestTaskNewWaitIsRefusedForATaskGivenToItsCaller: a role that waits for its own task would wait for itself. Nothing is made.
func TestTaskNewWaitIsRefusedForATaskGivenToItsCaller(t *testing.T) {
	file := testCrew(t, "  alex: {}\n  dev: {}\n")
	as(t, "dev")

	clk := newWaitClock()

	out, _, err := runWaiting(t, context.Background(), file, clk, "task", "new", "dev", "Do", "it", "--wait", "1m")
	require.ErrorContains(t, err, "--wait: dev would wait for its own task")
	assert.Empty(t, out)
	assert.Empty(t, clk.pauses)
	assert.Zero(t, taskCount(t, file), "nothing was filed")

	// Without --wait it is the task it always was.
	_, _, err = runWaiting(t, context.Background(), file, clk, "task", "new", "dev", "Do", "it")
	require.NoError(t, err)
}

// TestTaskNewWaitFlagIsChecked: a wait is a duration up to 30m, and there is nothing to wait on for --json or loop work.
func TestTaskNewWaitFlagIsChecked(t *testing.T) {
	file := testCrew(t, "  alex: {}\n  dev: {}\n")
	as(t, "alex")

	for flags, want := range map[string]string{
		"--wait=-1s":       "--wait -1s: a duration of zero or more",
		"--wait=31m":       "--wait 31m0s: at most 30m0s",
		"--wait=1m --json": "--wait prints the answer, --json the task: use one",
		"--wait=1m --loop": "--wait waits for a task now, and loop work may not be made: use one",
	} {
		_, _, err := runWaiting(t, context.Background(), file, newWaitClock(), append([]string{"task", "new", "dev", "Ping"}, strings.Fields(flags)...)...)
		require.ErrorContains(t, err, want, flags)
	}

	assert.Zero(t, taskCount(t, file), "nothing was filed")

	// --wait 0 is off: the task and its line on stdout as before.
	out, _, err := runWaiting(t, context.Background(), file, newWaitClock(), "task", "new", "dev", "Ping", "--wait", "0")
	require.NoError(t, err)
	assert.Equal(t, "T-1 · dev\n", out)
}

// TestTaskNewWaitDoesNotWaitOnATaskHeldForThePace: a task that waits for the plan's pace is in no role's hands, so no wait on it
// could end with an answer: the task stays filed, the command says so and fails at once, with no pause. Urgent work is not held.
func TestTaskNewWaitDoesNotWaitOnATaskHeldForThePace(t *testing.T) {
	file := testCrew(t, "  alex: {}\n  dev: {}\nlimits:\n  claude: {pace_normal: 10}\n")
	as(t, "alex")

	tapSevenDay(t, mustCrew(t, file), 60, 4*24*time.Hour)

	clk := newWaitClock()

	out, errOut, err := runWaiting(t, context.Background(), file, clk, "task", "new", "dev", "Fix", "the", "login", "--wait", "5m")
	require.ErrorContains(t, err, "T-1 waits for the pace (normal work waits while claude 60%")
	require.ErrorContains(t, err, "so nothing is waited for: it stays filed")
	assert.Equal(t, 1, exitCode(err))
	assert.Empty(t, out)
	assert.Contains(t, errOut, "T-1 · dev · waits for pace", "said on stderr, with the rest")
	assert.Empty(t, clk.pauses)
	assert.Equal(t, task.Waiting, readTask(t, file, "T-1").State)

	clk.onPause = func(int) { closeWaited(t, file, "", "alex", "T-2", "", "done at once", task.Done) }

	out, errOut, err = runWaiting(t, context.Background(), file, clk, "task", "new", "--class", "urgent", "dev", "The", "site",
		"is", "down", "--wait", "5m")
	require.NoError(t, err, errOut)
	assert.Equal(t, "done at once\n", out)
}
