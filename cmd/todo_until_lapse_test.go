package cmd

import (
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
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/todoflow"
)

// untilT0 is the fixed time the until tests ask at; their asks are due three hours on.
var untilT0 = time.Date(2026, 3, 10, 15, 0, 0, 0, time.UTC)

// untilApp runs the crew in file on a fixed clock (*now), every role's pane up.
func untilApp(file string, now *time.Time) *app {
	return &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: file, ShiftSeams: func(s *shift.Shift) {
		s.Now = func() time.Time { return *now }
		s.Tmux = nowTmux{Tmux: s.Tmux}
	}}}
}

// untilBeat runs the todo beat at now, as the ticker does.
func untilBeat(a *app, now *time.Time, at time.Time) {
	*now = at
	a.wired().Beat("todo", at)
}

// untilLines is how many of the dispatcher's signals, and of role's queued lines, hold words.
func untilLines(t *testing.T, c *crew.Crew, role, words string) (notes, lines int) {
	t.Helper()

	st, err := shift.Read(c.StateDir())
	require.NoError(t, err)

	notes = strings.Count(strings.Join(st.Signals, "\n"), words)
	lines = strings.Count(strings.Join(st.Role(role).Inbox, "\n"), words)

	return notes, lines
}

// decidedOf is the decided items zmina recorded.
func decidedOf(t *testing.T, store *asks.Store) []asks.Ask {
	t.Helper()

	all, _, err := store.Scan()
	require.NoError(t, err)

	var out []asks.Ask

	for _, a := range all {
		if a.Kind == asks.Decided {
			out = append(out, a)
		}
	}

	return out
}

func readAskFile(t *testing.T, store *asks.Store, id string) string {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join(store.Dir, id+".json"))
	require.NoError(t, err)

	return string(raw)
}

// When the beat passes an open decision's until, zmina closes it with its recommendation, records that as a decided item
// taken by lapse, settles its waiting task, and tells the dispatcher and the role that asked once each; before its until
// nothing changes, and a later beat, or the lapse run again, adds nothing. The owner changes it by answering the decided
// item: an answer to the closed ask itself is refused and says so.
func TestAnAskPastItsUntilTakesItsRecommendationOnce(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	c := mustCrew(t, file)
	store := cli.AskStore(c)
	now := untilT0
	a := untilApp(file, &now)
	until := untilT0.Add(3 * time.Hour)

	tk, err := cli.TaskStore(c).Add(task.Task{Role: "dev", Asked: "pick a region", State: task.Waiting}, untilT0)
	require.NoError(t, err)

	it, err := store.Add(asks.Ask{Kind: asks.Decision, Class: asks.Look, Text: "Choose a region", Rec: "blue",
		Reason: "it is near", Role: "dev", By: "dev", Task: tk.ID, Until: until}, untilT0)
	require.NoError(t, err)

	before := readAskFile(t, store, it.ID)

	untilBeat(a, &now, until.Add(-time.Minute))
	assert.Equal(t, before, readAskFile(t, store, it.ID), "nothing changes before its until")
	assert.Empty(t, decidedOf(t, store))

	notes, lines := untilLines(t, c, "dev", "recommendation")
	assert.Zero(t, notes)
	assert.Zero(t, lines)

	untilBeat(a, &now, until)

	got, err := store.Get(it.ID)
	require.NoError(t, err)
	assert.Equal(t, asks.Yes, got.State, "closed with its recommendation")
	assert.Contains(t, got.Answer, "the recommendation is taken")
	assert.Empty(t, got.ClosedBy, "closed by zmina, not by the owner")
	assert.True(t, got.Passed.Equal(until), "the lapse is kept in the ask's file")
	assert.Nil(t, got.Lapse, "nothing is owed any more")

	d := decidedOf(t, store)
	require.Len(t, d, 1, "a decision is recorded")
	assert.Equal(t, "zmina", d[0].By)
	assert.Equal(t, "dev", d[0].Role)
	assert.Equal(t, tk.ID, d[0].Task)
	assert.Contains(t, d[0].Text, it.ID+"'s recommendation «blue»")
	assert.Contains(t, d[0].Reason, "taken by lapse, not by the owner")

	hhmm := until.In(c.Location()).Format("15:04")
	notes, lines = untilLines(t, c, "dev", "recommendation")
	assert.Equal(t, 1, notes, "the dispatcher is told once")
	assert.Equal(t, 1, lines, "the role that asked is told once")
	assert.Contains(t, strings.Join(signalsOf(t, c), "\n"),
		it.ID+" · unanswered until "+hhmm+", recommendation taken: blue; the owner can still change it — Choose a region; dev, who asked, is told")

	line, card := askerLine(t, file, "dev", "its recommendation «blue» is taken")
	assert.Contains(t, line, "Your "+it.ID+" («Choose a region») was not answered until "+hhmm)
	assert.Contains(t, line, "the owner can still change")
	assert.Equal(t, tk.ID, card.Task)

	tk, err = cli.TaskStore(c).Get(tk.ID)
	require.NoError(t, err)
	assert.False(t, tk.Answered.IsZero(), "its waiting task is answered")

	after := readAskFile(t, store, it.ID)

	untilBeat(a, &now, until.Add(time.Hour))
	require.NoError(t, a.WithState(func(s *shift.Shift) error { todoflow.PassUntil(s); return nil }))

	assert.Equal(t, after, readAskFile(t, store, it.ID))
	assert.Len(t, decidedOf(t, store), 1, "no second decision")

	notes, lines = untilLines(t, c, "dev", "recommendation")
	assert.Equal(t, 1, notes, "no new line")
	assert.Equal(t, 1, lines, "no new line")

	_, _, err = zm(t, file, "todo", "answer", it.ID, "red")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "answer the decided item")

	out, _, err := zm(t, file, "todo", "answer", d[0].ID, "red after all")
	require.NoError(t, err)
	assert.Contains(t, out, "queued for the dispatcher")
	assert.Contains(t, strings.Join(signalsOf(t, c), "\n"), d[0].ID+" · redo: red after all")
}

// When the dispatcher asked, it alone is told: one line, not two.
func TestAnAskPastItsUntilFromTheDispatcherTellsItOnce(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	c := mustCrew(t, file)
	store := cli.AskStore(c)
	now := untilT0
	a := untilApp(file, &now)
	until := untilT0.Add(3 * time.Hour)

	it, err := store.Add(asks.Ask{Kind: asks.Decision, Class: asks.Look, Text: "Choose a region", Rec: "blue",
		Role: c.Dispatcher, By: c.Dispatcher, Until: until}, untilT0)
	require.NoError(t, err)

	untilBeat(a, &now, until.Add(time.Minute))
	untilBeat(a, &now, until.Add(time.Hour))

	got, err := store.Get(it.ID)
	require.NoError(t, err)
	assert.Equal(t, asks.Yes, got.State)
	assert.Len(t, decidedOf(t, store), 1)

	notes, lines := untilLines(t, c, c.Dispatcher, "recommendation")
	assert.Equal(t, 1, notes, "one line")
	assert.Zero(t, lines, "not a second one in its queue")
	assert.NotContains(t, strings.Join(signalsOf(t, c), "\n"), "who asked")
}

// An ask past its until with no recommendation to take stays open for the owner; the dispatcher and the role that asked
// are told so once, and a later beat tells nobody again. The owner still answers it.
func TestAnAskPastItsUntilWithoutARecommendationStaysOpen(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	c := mustCrew(t, file)
	store := cli.AskStore(c)
	now := untilT0
	a := untilApp(file, &now)
	until := untilT0.Add(3 * time.Hour)

	it, err := store.Add(asks.Ask{Kind: asks.Decision, Class: asks.Decide, Text: "Choose a region",
		Options: []string{"blue", "red"}, Role: "dev", By: "dev", Until: until}, untilT0)
	require.NoError(t, err)

	untilBeat(a, &now, until.Add(time.Minute))

	got, err := store.Get(it.ID)
	require.NoError(t, err)
	assert.Equal(t, asks.Open, got.State, "not answered for the owner")
	assert.Empty(t, got.Answer)
	assert.False(t, got.Passed.IsZero())
	assert.Nil(t, got.Lapse)
	assert.Empty(t, decidedOf(t, store), "no decision")

	for range 2 {
		notes, lines := untilLines(t, c, "dev", "no recommendation to take")
		assert.Equal(t, 1, notes, "the dispatcher is told once")
		assert.Equal(t, 1, lines, "the role that asked is told once")

		untilBeat(a, &now, now.Add(time.Hour))
	}

	_, _, err = zm(t, file, "todo", "answer", it.ID, "red")
	require.NoError(t, err)

	got, err = store.Get(it.ID)
	require.NoError(t, err)
	assert.Equal(t, asks.Answered, got.State)
}

// A decide past its until is never taken by default, whatever it recommends: what it settles cannot be taken back, so it
// stays open for the owner, and the dispatcher and the role that asked are told once that it waits.
func TestADecidePastItsUntilKeepsItsRecommendationForTheOwner(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	c := mustCrew(t, file)
	store := cli.AskStore(c)
	now := untilT0
	a := untilApp(file, &now)
	until := untilT0.Add(3 * time.Hour)

	it, err := store.Add(asks.Ask{Kind: asks.Decision, Class: asks.Decide, Text: "Delete the old copies", Rec: "delete",
		Options: []string{"delete", "keep"}, Role: "dev", By: "dev", Until: until}, untilT0)
	require.NoError(t, err)

	untilBeat(a, &now, until.Add(time.Minute))

	got, err := store.Get(it.ID)
	require.NoError(t, err)
	assert.Equal(t, asks.Open, got.State, "a decide is not answered for the owner")
	assert.Empty(t, got.Answer)
	assert.False(t, got.Passed.IsZero())
	assert.Empty(t, decidedOf(t, store), "no decision taken for him")

	for range 2 {
		notes, lines := untilLines(t, c, "dev", "never taken by default")
		assert.Equal(t, 1, notes, "the dispatcher is told once")
		assert.Equal(t, 1, lines, "the role that asked is told once")

		untilBeat(a, &now, now.Add(time.Hour))
	}
}

// An ask with no until, and a check with one, are left as they were by the beat; so is an older ask file without the new
// field, which reads as before and is written back unchanged.
func TestAsksWithoutAnUntilToLapseAreUnchanged(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	c := mustCrew(t, file)
	store := cli.AskStore(c)
	now := untilT0
	a := untilApp(file, &now)

	plain, err := store.Add(asks.Ask{Kind: asks.Decision, Class: asks.Decide, Text: "Choose a region", Rec: "blue",
		Role: "dev", By: "dev"}, untilT0)
	require.NoError(t, err)

	check, err := store.Add(asks.Ask{Kind: asks.Check, Class: asks.Decide, Text: "Rotate the key by hand", Role: "dev",
		By: "dev", Until: untilT0.Add(3 * time.Hour)}, untilT0)
	require.NoError(t, err)

	old := `{
  "id": "A-3",
  "kind": "decision",
  "text": "Keep the old name?",
  "rec": "yes",
  "role": "dev",
  "class": "decide",
  "state": "open",
  "by": "dev",
  "created": "2026-03-10T15:00:00Z",
  "updated": "2026-03-10T15:00:00Z"
}`
	require.NoError(t, os.WriteFile(filepath.Join(store.Dir, "A-3.json"), []byte(old), 0o600))

	before := map[string]string{}
	for _, id := range []string{plain.ID, check.ID, "A-3"} {
		before[id] = readAskFile(t, store, id)
	}

	untilBeat(a, &now, untilT0.Add(30*24*time.Hour))

	for id, raw := range before {
		assert.Equal(t, raw, readAskFile(t, store, id), id+" is unchanged")
	}

	got, err := store.Get("A-3")
	require.NoError(t, err)
	assert.True(t, got.Until.IsZero())
	assert.True(t, got.Passed.IsZero())
	require.NoError(t, store.Put(got))
	assert.Equal(t, old, readAskFile(t, store, "A-3"), "written back unchanged")

	assert.Empty(t, decidedOf(t, store))
	assert.NotContains(t, strings.Join(signalsOf(t, c), "\n"), "unanswered")
	assert.Empty(t, inboxOf(t, file, "dev"))
}

// A look with an until is its own time's, never the shelf's: with ask_shelf shorter than the wait, it stays open before
// its until and then lapses as an until does (a decided item, the asker told); one with no recommendation stays open
// after it, on any later beat.
func TestALookWithAnUntilIsNotTakenByTheShelf(t *testing.T) {
	for _, rec := range []string{"blue", ""} {
		t.Run("rec="+rec, func(t *testing.T) {
			file := testCrew(t, "  dev: {}\n")
			withTop(t, file, "ask_shelf: 1h\n")
			c := mustCrew(t, file)
			store := cli.AskStore(c)
			now := untilT0
			a := untilApp(file, &now)
			until := untilT0.Add(3 * time.Hour)

			it, err := store.Add(asks.Ask{Kind: asks.Decision, Class: asks.Look, Text: "Choose a region", Rec: rec,
				Role: "dev", By: "dev", Until: until}, untilT0)
			require.NoError(t, err)

			untilBeat(a, &now, until.Add(-time.Hour))

			got, err := store.Get(it.ID)
			require.NoError(t, err)
			assert.True(t, got.Open(), "past the shelf, before its until: open (%s, %s)", got.State, got.Answer)

			untilBeat(a, &now, until)
			untilBeat(a, &now, until.Add(2*24*time.Hour))

			got, err = store.Get(it.ID)
			require.NoError(t, err)

			if rec == "" {
				assert.True(t, got.Open(), "no recommendation: open for the owner (%s, %s)", got.State, got.Answer)
				assert.Empty(t, decidedOf(t, store))

				return
			}

			assert.Equal(t, asks.Yes, got.State)
			assert.Contains(t, got.Answer, "unanswered until")
			assert.Len(t, decidedOf(t, store), 1)

			_, lines := untilLines(t, c, "dev", "its recommendation «blue» is taken")
			assert.Equal(t, 1, lines)
		})
	}
}

// A state that fails to save keeps what a lapse owes: the ask is closed, its lines are not counted told, and the next
// beat tells the dispatcher and the asker once each.
func TestAnUntilLapseWhoseStateDidNotSaveTellsOnTheNextBeat(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes into a read-only directory")
	}

	file := testCrew(t, "  dev: {}\n")
	c := mustCrew(t, file)
	store := cli.AskStore(c)
	now := untilT0.Add(4 * time.Hour)
	a := untilApp(file, &now)

	it, err := store.Add(asks.Ask{Kind: asks.Decision, Class: asks.Look, Text: "Choose a region", Rec: "blue",
		Role: "dev", By: "dev", Until: untilT0.Add(3 * time.Hour)}, untilT0)
	require.NoError(t, err)

	require.NoError(t, a.WithState(func(*shift.Shift) error { return nil }))

	dir := c.StateDir()
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	// The lock is held, then the state's directory refuses writes; the asks' own directory still writes. The beat's
	// whole run: every step it takes under the lock.
	err = a.WithState(func(s *shift.Shift) error {
		require.NoError(t, os.Chmod(dir, 0o500))
		todoflow.ExpireDecided(s)
		todoflow.CloseTwins(s)
		todoflow.MoveLessonQuestions(s)
		todoflow.PassUntil(s)
		todoflow.LapseAsks(s)

		return nil
	})
	require.Error(t, err, "the state is not saved")
	require.NoError(t, os.Chmod(dir, 0o700))

	got, err := store.Get(it.ID)
	require.NoError(t, err)
	assert.Equal(t, asks.Yes, got.State, "it lapsed")
	require.NotNil(t, got.Lapse, "the lines it owes are kept")
	assert.False(t, got.Lapse.NoteDone)
	assert.False(t, got.Lapse.AskerDone)

	untilBeat(a, &now, now.Add(time.Minute))
	untilBeat(a, &now, now.Add(time.Minute))

	notes, lines := untilLines(t, c, "dev", "recommendation")
	assert.Equal(t, 1, notes, "the dispatcher is told once")
	assert.Equal(t, 1, lines, "the role that asked is told once")

	got, err = store.Get(it.ID)
	require.NoError(t, err)
	assert.Nil(t, got.Lapse)
}

// A decided item recorded before a crash kept the ask from closing is not recorded again by a beat on a later day, whose
// clause for the same until reads otherwise.
func TestAnUntilLapseAfterACrashRecordsOneDecisionAcrossMidnight(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	withTop(t, file, "timezone: UTC\n")
	c := mustCrew(t, file)
	store := cli.AskStore(c)
	now := untilT0.Add(4 * time.Hour)
	a := untilApp(file, &now)

	it, err := store.Add(asks.Ask{Kind: asks.Decision, Class: asks.Look, Text: "Choose a region", Rec: "blue",
		Role: "dev", By: "dev", Until: untilT0.Add(3 * time.Hour)}, untilT0)
	require.NoError(t, err)

	// The crash: the decided item is written, the ask is not closed yet.
	require.NoError(t, a.WithState(func(s *shift.Shift) error {
		all, _, err := store.Scan()
		require.NoError(t, err)

		return todoflow.RecordPassed(s, store, all, it, todoflow.UntilClause(it.Until, now, c.Location()))
	}))
	require.Len(t, decidedOf(t, store), 1)

	untilBeat(a, &now, untilT0.Add(24*time.Hour))

	assert.Len(t, decidedOf(t, store), 1, "one decision")

	got, err := store.Get(it.ID)
	require.NoError(t, err)
	assert.Equal(t, asks.Yes, got.State)
}
