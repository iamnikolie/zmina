package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/todoflow"
)

// The real producer: an ask is added, its event published with a yes, the same ask edited to another recommendation,
// and the old yes pressed. It must not approve what replaced what was shown; the new yes, and a yes by hand, still do.
func TestAnOldYesNeverTakesAnEditedRecommendation(t *testing.T) {
	file := pluginCrew(t, "  dev: {}\n", "  - {name: pager, quiet_when_active: off}\n")
	pager := recorder(t, file, "pager", "")
	now := time.Now()
	deliver(t, file, now)

	out, _, err := zm(t, file, "todo", "add", "Pick a region", "--rec", "blue", "--decide")
	require.NoError(t, err)
	id := askID(t, out)

	deliver(t, file, now.Add(time.Minute))
	evs := told(t, pager)
	require.Len(t, evs, 1)
	oldYes := argvOf(t, evs[0].Line["answer"].(map[string]any)["yes"])
	require.Contains(t, oldYes, "--rec-sum")

	_, _, err = zm(t, file, "todo", "edit", id, "--rec", "red")
	require.NoError(t, err)

	t.Setenv("ZMINA_PLUGIN", "pager")
	_, _, err = zm(t, file, oldYes[3:]...)
	require.Error(t, err, "the yes shown with blue is refused once the recommendation is red")
	assert.Contains(t, err.Error(), "changed since it was shown")

	c := mustCrew(t, file)
	got, err := cli.AskStore(c).Get(id)
	require.NoError(t, err)
	assert.True(t, got.Open(), "nothing was approved")
	assert.NotContains(t, strings.Join(signalsOf(t, c), "\n"), "yes: red")

	// A plugin's yes that names no recommendation (a card from an older zmina) is refused too.
	_, _, err = zm(t, file, "todo", "yes", "--by", "pager", "--", id)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "does not say which recommendation")

	// The yes of the edited ask, as its next event carries it, takes red.
	_, _, err = zm(t, file, "todo", "yes", "--by", "pager", "--rec-sum", asks.RecSum("red"), "--", id)
	require.NoError(t, err)
	assert.Contains(t, strings.Join(signalsOf(t, c), "\n"), id+" · yes: red")
}

func TestAYesByHandSeesTheAskAsItIs(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	out, _, err := zm(t, file, "todo", "add", "Pick a region", "--rec", "blue")
	require.NoError(t, err)
	id := askID(t, out)

	_, _, err = zm(t, file, "todo", "yes", id, "--rec-sum", asks.RecSum("green"))
	require.Error(t, err, "a sum given by hand is checked as well")

	_, _, err = zm(t, file, "todo", "yes", id)
	require.NoError(t, err)
}

// A yes is offered only for a recommendation the event carries whole: one cut to fit is never approved from it.
func TestAYesIsOfferedOnlyForARecommendationCarriedWhole(t *testing.T) {
	file := pluginCrew(t, "  dev: {}\n", "  - {name: pager, quiet_when_active: off}\n")
	pager := recorder(t, file, "pager", "")
	now := time.Now()
	deliver(t, file, now)

	long := strings.Repeat("keep the data and check it first, ", 20) + "then delete it for good"
	_, _, err := zm(t, file, "todo", "add", "What to do with the old data?", "--rec", long, "--decide")
	require.NoError(t, err)

	deliver(t, file, now.Add(time.Minute))
	evs := told(t, pager)
	require.Len(t, evs, 1)
	assert.NotContains(t, evs[0].Line["answer"].(map[string]any), "yes")
}

// A source scan that did not read everything is no whole list: todo ls --json says so, with what did not read.
func TestTodoJSONSaysWhetherTheListIsWhole(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	c := mustCrew(t, file)
	store := cli.AskStore(c)

	_, err := store.Add(asks.Ask{Class: asks.Decide, Kind: asks.Decision, Text: "Approve the plan", Rec: "yes"}, time.Now())
	require.NoError(t, err)

	whole := func() (bool, []string, int) {
		out, _, err := zm(t, file, "todo", "ls", "--json")
		require.NoError(t, err)

		var got struct {
			Items    []map[string]any `json:"items"`
			Complete *bool            `json:"complete"`
			Problems []string         `json:"problems"`
		}

		require.NoError(t, json.Unmarshal([]byte(out), &got))
		require.NotNil(t, got.Complete, "complete is always there")

		return *got.Complete, got.Problems, len(got.Items)
	}

	ok, problems, n := whole()
	assert.True(t, ok)
	assert.Empty(t, problems)
	assert.Equal(t, 1, n)

	second, err := store.Add(asks.Ask{Class: asks.Decide, Kind: asks.Decision, Text: "Rotate the key", Rec: "yes"}, time.Now())
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(store.Dir, second.ID+".json"), []byte("{"), 0o600))

	ok, problems, n = whole()
	assert.False(t, ok, "an ask that does not read: the list is not whole")
	assert.NotEmpty(t, problems)
	assert.Equal(t, 1, n)

	// A task or a parked item that does not read is the same.
	require.NoError(t, os.Remove(filepath.Join(store.Dir, second.ID+".json")))
	tasks := cli.TaskStore(c)
	require.NoError(t, os.MkdirAll(tasks.Dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(tasks.Dir, "T-9.json"), []byte("{"), 0o600))

	ok, _, _ = whole()
	assert.False(t, ok)
}

// A lapsed look owes the dispatcher a note: a full queue does not lose it, it is told once there is room.
func TestALapsedLookIsToldOnceTheDispatchersQueueHasRoom(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	withTop(t, file, "ask_shelf: 7d\n")
	c := mustCrew(t, file)
	store := cli.AskStore(c)
	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: file}}

	it, err := store.Add(asks.Ask{Class: asks.Look, Kind: asks.Decision, Text: "Choose a region", Rec: "blue"},
		time.Now().Add(-8*24*time.Hour))
	require.NoError(t, err)

	require.NoError(t, a.WithState(func(s *shift.Shift) error {
		for i := range shift.SignalsMax {
			s.State.Signals = append(s.State.Signals, fmt.Sprintf("dev: note %d", i))
		}

		return nil
	}))

	a.wired().Beat("todo", time.Now())

	got, err := store.Get(it.ID)
	require.NoError(t, err)
	assert.Equal(t, asks.Yes, got.State, "it lapsed")
	require.NotNil(t, got.Lapse, "what it owes is kept with it")
	assert.False(t, got.Lapse.NoteDone)
	assert.NotContains(t, strings.Join(signalsOf(t, c), "\n"), "recommendation taken")

	a.wired().Beat("todo", time.Now())
	assert.NotContains(t, strings.Join(signalsOf(t, c), "\n"), "recommendation taken", "still no room")

	require.NoError(t, a.WithState(func(s *shift.Shift) error { s.State.Signals = nil; return nil }))
	a.wired().Beat("todo", time.Now())

	assert.Contains(t, strings.Join(signalsOf(t, c), "\n"), it.ID+" · lapsed after 7d, recommendation taken: blue")

	got, err = store.Get(it.ID)
	require.NoError(t, err)
	assert.Nil(t, got.Lapse, "nothing is owed any more")

	a.wired().Beat("todo", time.Now())
	assert.Equal(t, 1, strings.Count(strings.Join(signalsOf(t, c), "\n"), "recommendation taken"), "told once")
}

// A lapsed look's task that did not write is settled on a later beat.
func TestALapsedLooksTaskIsSettledOnceItWrites(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes into a read-only directory")
	}

	file := testCrew(t, "  dev: {}\n")
	withTop(t, file, "ask_shelf: 7d\n")
	c := mustCrew(t, file)
	store := cli.AskStore(c)
	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: file}}
	old := time.Now().Add(-8 * 24 * time.Hour)

	tk, err := cli.TaskStore(c).Add(task.Task{Role: "dev", Asked: "deploy", State: task.Waiting}, old)
	require.NoError(t, err)
	it, err := store.Add(asks.Ask{Kind: asks.Decision, Text: "Deploy now?", Rec: "yes", Role: "dev", Task: tk.ID, Class: asks.Look}, old)
	require.NoError(t, err)

	dir := cli.TaskStore(c).Dir
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	a.wired().Beat("todo", time.Now())

	got, err := store.Get(it.ID)
	require.NoError(t, err)
	assert.Equal(t, asks.Yes, got.State)
	require.NotNil(t, got.Lapse)
	assert.False(t, got.Lapse.TaskDone, "the task did not write")
	assert.True(t, got.Lapse.NoteDone)

	require.NoError(t, os.Chmod(dir, 0o700))
	a.wired().Beat("todo", time.Now())

	got, err = store.Get(it.ID)
	require.NoError(t, err)
	assert.Nil(t, got.Lapse)

	tk, err = cli.TaskStore(c).Get(tk.ID)
	require.NoError(t, err)
	assert.False(t, tk.Answered.IsZero(), "the task is settled as answered")
	assert.Equal(t, "zmina (lapsed)", tk.AnsweredBy)
}

func argvOf(t *testing.T, v any) []string {
	t.Helper()

	raw, ok := v.([]any)
	require.True(t, ok, "an argv")

	out := make([]string, len(raw))
	for i, x := range raw {
		out[i] = x.(string)
	}

	return out
}

// A lapsed look's note is told only once it is in state.json: a final save that fails leaves the debt, and the next
// beat tells it (review round 4, Q01).
func TestALapsedLooksNoteIsOwedUntilTheStateSaves(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes into a read-only directory")
	}

	file := testCrew(t, "  dev: {}\n")
	withTop(t, file, "ask_shelf: 7d\n")
	c := mustCrew(t, file)
	store := cli.AskStore(c)
	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: file}}

	it, err := store.Add(asks.Ask{Class: asks.Look, Kind: asks.Decision, Text: "Choose a region", Rec: "blue"},
		time.Now().Add(-8*24*time.Hour))
	require.NoError(t, err)

	require.NoError(t, a.WithState(func(*shift.Shift) error { return nil }))

	dir := c.StateDir()
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	// The lock is held, then the state's directory refuses writes; the asks' own directory still writes.
	err = a.WithState(func(s *shift.Shift) error {
		require.NoError(t, os.Chmod(dir, 0o500))
		todoflow.LapseAsks(s)

		return nil
	})
	require.Error(t, err, "the state is not saved")
	require.NoError(t, os.Chmod(dir, 0o700))

	got, err := store.Get(it.ID)
	require.NoError(t, err)
	assert.Equal(t, asks.Yes, got.State, "it lapsed")
	require.NotNil(t, got.Lapse, "the note it owes is kept")
	assert.False(t, got.Lapse.NoteDone)
	assert.NotContains(t, strings.Join(signalsOf(t, c), "\n"), "recommendation taken")

	a.wired().Beat("todo", time.Now())

	assert.Equal(t, 1, strings.Count(strings.Join(signalsOf(t, c), "\n"), "recommendation taken"), "told on the next beat")

	got, err = store.Get(it.ID)
	require.NoError(t, err)
	assert.Nil(t, got.Lapse)
}

// A note committed before a crash kept the ask's file from marking it is not told twice: the next beat finds it in
// the dispatcher's queue, or delivered and waiting for his ack, and marks it (review round 4, Q01).
func TestALapsedLooksNoteCommittedBeforeACrashIsToldOnce(t *testing.T) {
	for _, delivered := range []bool{false, true} {
		t.Run(map[bool]string{false: "queued", true: "delivered"}[delivered], func(t *testing.T) {
			file := testCrew(t, "  dev: {}\n")
			withTop(t, file, "ask_shelf: 7d\n")
			c := mustCrew(t, file)
			store := cli.AskStore(c)
			a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: file}}

			it, err := store.Add(asks.Ask{Class: asks.Look, Kind: asks.Decision, Text: "Choose a region", Rec: "blue"},
				time.Now().Add(-8*24*time.Hour))
			require.NoError(t, err)

			a.wired().Beat("todo", time.Now())

			// The crash: the note is in state.json, the ask's file still owes it.
			got, err := store.Get(it.ID)
			require.NoError(t, err)
			got.Lapse = &asks.Lapse{Note: it.ID + " · lapsed after 7d, recommendation taken: blue — Choose a region", Yes: true, TaskDone: true, At: time.Now()}
			require.NoError(t, store.Put(got))

			if delivered {
				require.NoError(t, a.WithState(func(s *shift.Shift) error {
					require.Len(t, s.State.Signals, 1)
					body := shift.SignalBody(s.State.Signals[0])
					s.State.Signals = nil
					s.State.Acks = map[string]*shift.Ack{"S-90": {ID: "S-90", Role: c.Dispatcher, Text: body, First: time.Now(), Last: time.Now()}}

					return nil
				}))
			}

			a.wired().Beat("todo", time.Now())

			got, err = store.Get(it.ID)
			require.NoError(t, err)
			assert.Nil(t, got.Lapse, "the note the dispatcher has is marked told")

			n := strings.Count(strings.Join(signalsOf(t, c), "\n"), "recommendation taken")
			if delivered {
				assert.Zero(t, n, "not queued again after its delivery")
			} else {
				assert.Equal(t, 1, n, "not queued twice")
			}
		})
	}
}

// A worker's question to its lead that lapses tells the dispatcher whose it was, so the note reaches the lead through it.
func TestALapsedLeadsQuestionNamesTheLead(t *testing.T) {
	file := testCrew(t, "  research-lead: {}\n  researcher: {lead: research-lead}\n")
	withTop(t, file, "ask_shelf: 7d\n")
	c := mustCrew(t, file)
	store := cli.AskStore(c)
	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: file}}

	it, err := store.Add(asks.Ask{Class: asks.Look, Kind: asks.Decision, Text: "Which source?", Rec: "the archive",
		Role: "researcher", To: "research-lead"}, time.Now().Add(-8*24*time.Hour))
	require.NoError(t, err)

	a.wired().Beat("todo", time.Now())

	assert.Contains(t, strings.Join(signalsOf(t, c), "\n"), it.ID+" · lapsed after 7d, recommendation taken: the archive — "+
		"Which source? (researcher's question to its lead research-lead, which left it unanswered)")
}
