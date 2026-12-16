package cmd

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/worklist"
	"github.com/iamnikolie/zmina/internal/cli/working"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func workBeatRun(t *testing.T, file string, now time.Time) {
	t.Helper()

	var out bytes.Buffer

	a := &app{App: &cli.App{Out: &out, Err: &out, CrewFile: file}}
	a.wired().Beat("work", now)
}

func getWork(t *testing.T, file, id string) work.Work {
	t.Helper()

	c, err := crew.Load(file)
	require.NoError(t, err)

	w, err := worklist.WorkStore(c).Get(id)
	require.NoError(t, err)

	return w
}

func newWork(t *testing.T, file string) {
	t.Helper()

	_, _, err := zm(t, file, "work", "new", "--title", "A new release of the tool is out", "--why", "alex asked",
		"--done-when", "the release page lists it")
	require.NoError(t, err)
}

// stuckWorks makes n works, each with a step at work, and runs the beat past working.StuckAfter.
func stuckWorks(t *testing.T, n int) (string, time.Time) {
	t.Helper()

	file := testCrew(t, workCrewRoles)

	for i := 1; i <= n; i++ {
		_, _, err := zm(t, file, "work", "new", "--title", fmt.Sprintf("Page %d of the acme site", i), "--why", "alex asked",
			"--done-when", "the page is up")
		require.NoError(t, err)

		_, _, err = zm(t, file, "task", "new", "dev", "--work", fmt.Sprintf("W-%d", i), "write the page")
		require.NoError(t, err)
	}

	return file, time.Now().Add(working.StuckAfter + time.Hour)
}

// stuckAsks are the open asks about stuck works.
func stuckAsks(t *testing.T, file string) []asks.Ask {
	t.Helper()

	c, err := crew.Load(file)
	require.NoError(t, err)

	all, _, err := cli.AskStore(c).Scan()
	require.NoError(t, err)

	var out []asks.Ask

	for _, it := range all {
		if len(it.Stuck) > 0 {
			out = append(out, it)
		}
	}

	return out
}

// backdate puts every work and task of the crew back by d, as if made then: the beat then runs on the real clock, the one the
// asks it writes are dated by.
func backdate(t *testing.T, file string, d time.Duration) {
	t.Helper()

	c, err := crew.Load(file)
	require.NoError(t, err)

	works, _, err := worklist.WorkStore(c).Scan()
	require.NoError(t, err)

	for _, w := range works {
		w.Created, w.Updated = w.Created.Add(-d), w.Updated.Add(-d)
		require.NoError(t, worklist.WorkStore(c).Put(w))
	}

	tasks, _, err := cli.TaskStore(c).Scan()
	require.NoError(t, err)

	for _, tk := range tasks {
		tk.Created, tk.Updated = tk.Created.Add(-d), tk.Updated.Add(-d)
		require.NoError(t, cli.TaskStore(c).Put(tk))
	}
}

// The beat closes a work as done once every step is done, and leaves a work with an open step going.
func TestWorkBeatClosesAReadyWork(t *testing.T) {
	file := testCrew(t, workCrewRoles)
	newWork(t, file)

	_, _, err := zm(t, file, "task", "new", "dev", "--work", "W-1", "build the release")
	require.NoError(t, err)

	workBeatRun(t, file, time.Now())
	assert.Equal(t, work.Going, getWork(t, file, "W-1").State)

	_, _, err = zm(t, file, "task", "done", "T-1")
	require.NoError(t, err)

	workBeatRun(t, file, time.Now())

	w := getWork(t, file, "W-1")
	assert.Equal(t, work.Done, w.State)
	require.NotNil(t, w.Closed)
	assert.Equal(t, "zmina", w.Closed.By)

	c, err := crew.Load(file)
	require.NoError(t, err)

	all, _, err := cli.AskStore(c).Scan()
	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.Equal(t, "Done: A new release of the tool is out", all[0].Title)
	assert.Contains(t, all[0].Text, "Done check: the release page lists it")
}

// An open question to the owner about a work holds it waiting on him, even with every step done.
func TestWorkWaitsOnTheOwnersAnswer(t *testing.T) {
	file := testCrew(t, workCrewRoles)
	newWork(t, file)

	_, _, err := zm(t, file, "task", "new", "dev", "--work", "W-1", "build the release")
	require.NoError(t, err)

	_, _, err = zm(t, file, "todo", "add", "--task", "T-1", "--decide", "--rec", "yes", "Publish it today?")
	require.NoError(t, err)

	_, _, err = zm(t, file, "task", "done", "T-1")
	require.NoError(t, err)

	workBeatRun(t, file, time.Now())

	w := getWork(t, file, "W-1")
	assert.Equal(t, work.Waiting, w.State)

	out, _, err := zm(t, file, "work", "show", "W-1")
	require.NoError(t, err)
	assert.Contains(t, out, "waiting on you: Publish it today?")
}

// An answer from outside that did not come by its date gets a reminder step for the role that worked on it last; after
// RemindersMax reminders the work goes to the owner.
func TestWorkFollowsUpAnAnswerFromOutside(t *testing.T) {
	file := testCrew(t, workCrewRoles)

	_, _, err := zm(t, file, "work", "new", "--title", "The client has our answer on the dates", "--why", "the client asked",
		"--done-when", "the answer is sent and he replied")
	require.NoError(t, err)

	_, _, err = zm(t, file, "task", "new", "dev", "--work", "W-1", "write the answer")
	require.NoError(t, err)

	_, _, err = zm(t, file, "task", "done", "T-1")
	require.NoError(t, err)

	_, _, err = zm(t, file, "work", "wait", "W-1", "outside", "--what", "the client's reply", "--until", "2d")
	require.NoError(t, err)

	now := time.Now()

	workBeatRun(t, file, now.Add(time.Hour))
	assert.Equal(t, 0, getWork(t, file, "W-1").Wait.Reminders, "not due yet")

	c, err := crew.Load(file)
	require.NoError(t, err)

	for i := 1; i <= work.RemindersMax; i++ {
		now = now.Add(3 * 24 * time.Hour)
		workBeatRun(t, file, now)

		w := getWork(t, file, "W-1")
		require.NotNil(t, w.Wait)
		assert.Equal(t, i, w.Wait.Reminders)

		steps := 0

		all, _, err := cli.TaskStore(c).Scan()
		require.NoError(t, err)

		for _, tk := range all {
			if strings.HasPrefix(tk.Title, "Reminder: ") && tk.Role == "dev" {
				steps++

				assert.Contains(t, tk.Asked, "Draft a short reminder")

				_, _, err = zm(t, file, "task", "done", tk.ID)
				require.NoError(t, err)
			}
		}

		assert.Equal(t, i, steps)
	}

	now = now.Add(3 * 24 * time.Hour)
	workBeatRun(t, file, now)

	w := getWork(t, file, "W-1")
	assert.Nil(t, w.Wait, "the open ask holds it now")
	assert.Equal(t, work.Waiting, w.State)

	all, _, err := cli.AskStore(c).Scan()
	require.NoError(t, err)

	var asked []asks.Ask
	for _, it := range all {
		if it.Work == "W-1" {
			asked = append(asked, it)
		}
	}

	require.Len(t, asked, 1)
	assert.Contains(t, asked[0].Title, "after 2 reminders")
}

// A date waited on that came is cleared, and the work goes on.
func TestWorkDateWaitComes(t *testing.T) {
	file := testCrew(t, workCrewRoles)
	newWork(t, file)

	_, _, err := zm(t, file, "task", "new", "dev", "--work", "W-1", "build the release")
	require.NoError(t, err)

	_, _, err = zm(t, file, "work", "wait", "W-1", "date", "--until", "1d")
	require.NoError(t, err)
	assert.Equal(t, work.Waiting, getWork(t, file, "W-1").State)

	workBeatRun(t, file, time.Now().Add(25*time.Hour))

	w := getWork(t, file, "W-1")
	assert.Nil(t, w.Wait)
	assert.Equal(t, work.Going, w.State)
}

// A work with nothing moving for working.StuckAfter goes to the owner, once for the stall.
func TestWorkStuckGoesToTheOwnerOnce(t *testing.T) {
	file := testCrew(t, workCrewRoles)
	newWork(t, file)

	_, _, err := zm(t, file, "task", "new", "dev", "--work", "W-1", "build the release")
	require.NoError(t, err)

	later := time.Now().Add(working.StuckAfter + time.Hour)
	workBeatRun(t, file, later)
	workBeatRun(t, file, later.Add(time.Hour))

	c, err := crew.Load(file)
	require.NoError(t, err)

	all, _, err := cli.AskStore(c).Scan()
	require.NoError(t, err)

	n := 0
	for _, it := range all {
		if it.Work == "W-1" && strings.Contains(it.Title, "has not moved") {
			n++

			assert.Equal(t, asks.Look, it.Class, "a stall is for the digest, not the phone")
			assert.Equal(t, []string{"W-1"}, it.Stuck)
		}
	}

	assert.Equal(t, 1, n)
}

// Works that turn stuck in one beat go to the owner as one question for his digest, never one push each: it lists each work
// with what it is at, offers keep all and drop all, and is not asked again.
func TestStuckWorksMakeOneLookForTheDigest(t *testing.T) {
	file, later := stuckWorks(t, 3)

	workBeatRun(t, file, later)
	workBeatRun(t, file, later.Add(time.Hour))

	got := stuckAsks(t, file)
	require.Len(t, got, 1, "one question for every work stuck in the beat, and none again")

	a := got[0]
	assert.Equal(t, asks.Look, a.Class, "a stall waits for the digest")
	assert.False(t, a.Decides())
	assert.Equal(t, []string{"W-1", "W-2", "W-3"}, a.Stuck)
	assert.Empty(t, a.Work, "a question about several works names none of them alone")
	assert.Equal(t, []string{work.StuckKeepAll, work.StuckDropAll}, a.Options)
	assert.Equal(t, work.StuckKeepAll, a.Rec, "a lapse keeps them")
	assert.Contains(t, a.Title, "3 works have not moved")

	for i := 1; i <= 3; i++ {
		assert.Contains(t, a.Text, fmt.Sprintf("W-%d \"Page %d of the acme site\"", i, i))

		told := getWork(t, file, fmt.Sprintf("W-%d", i)).Told
		assert.True(t, slices.ContainsFunc(told, func(k string) bool { return strings.HasPrefix(k, "stuck:") }), told)
	}

	assert.Contains(t, a.Text, "dev", "what each is at")
}

// A question made whose works were not marked told after it (the beat died between the two) is not asked again: the works
// it lists are only marked.
func TestStuckWorksAskedAlreadyAreOnlyMarked(t *testing.T) {
	file, later := stuckWorks(t, 1)

	c, err := crew.Load(file)
	require.NoError(t, err)

	_, err = cli.AskStore(c).Add(asks.Ask{Kind: asks.Decision, Class: asks.Look, Text: "stuck", Stuck: []string{"W-1"}, Rec: work.StuckKeepAll},
		time.Now())
	require.NoError(t, err)

	workBeatRun(t, file, later)

	assert.Len(t, stuckAsks(t, file), 1)
	assert.NotEmpty(t, getWork(t, file, "W-1").Told)
}

// The owner's answer to a question about stuck works is applied to each work it names: by id, or all of them.
func TestStuckAnswerDropsTheWorksItNames(t *testing.T) {
	for _, tc := range []struct {
		answer  string
		dropped []string
	}{
		{"drop W-2", []string{"W-2"}},
		{"don't drop all", nil},
		{work.StuckDropAll, []string{"W-1", "W-2", "W-3"}},
		{work.StuckKeepAll, nil},
	} {
		t.Run(tc.answer, func(t *testing.T) {
			file, later := stuckWorks(t, 3)
			workBeatRun(t, file, later)

			got := stuckAsks(t, file)
			require.Len(t, got, 1)

			_, _, err := zm(t, file, "todo", "answer", got[0].ID, tc.answer)
			require.NoError(t, err)

			for i := 1; i <= 3; i++ {
				id := fmt.Sprintf("W-%d", i)
				want := work.Going
				if slices.Contains(tc.dropped, id) {
					want = work.Dropped
				}

				assert.Equal(t, want, getWork(t, file, id).State, id)
			}
		})
	}
}

// A work an open question lists that moves and stands still again is asked of again for its new stall, alone; the works
// that did not move are not.
func TestStuckWorkThatMovedIsAskedAgainWhileTheQuestionIsOpen(t *testing.T) {
	file, _ := stuckWorks(t, 2)
	backdate(t, file, working.StuckAfter+time.Hour)

	workBeatRun(t, file, time.Now())
	require.Len(t, stuckAsks(t, file), 1)

	_, _, err := zm(t, file, "work", "set", "W-1", "--now", "alex sent the copy")
	require.NoError(t, err)

	again := time.Now().Add(working.StuckAfter + time.Hour)
	workBeatRun(t, file, again)
	workBeatRun(t, file, again.Add(time.Hour))

	got := stuckAsks(t, file)
	require.Len(t, got, 2)

	slices.SortFunc(got, func(a, b asks.Ask) int { return a.Created.Compare(b.Created) })
	assert.Equal(t, []string{"W-1", "W-2"}, got[0].Stuck)
	assert.Equal(t, []string{"W-1"}, got[1].Stuck, "only the work that moved, for its new stall")
}
