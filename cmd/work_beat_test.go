package cmd

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/work"
)

func workBeatRun(t *testing.T, file string, now time.Time) {
	t.Helper()

	var out bytes.Buffer

	a := &app{out: &out, err: &out, crew: file}
	a.workBeat(now)
}

func getWork(t *testing.T, file, id string) work.Work {
	t.Helper()

	c, err := crew.Load(file)
	require.NoError(t, err)

	w, err := workStore(c).Get(id)
	require.NoError(t, err)

	return w
}

func newWork(t *testing.T, file string) {
	t.Helper()

	_, _, err := zm(t, file, "work", "new", "--title", "A new release of the tool is out", "--why", "alex asked",
		"--done-when", "the release page lists it")
	require.NoError(t, err)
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

	all, _, err := askStore(c).Scan()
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

		all, _, err := taskStore(c).Scan()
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

	all, _, err := askStore(c).Scan()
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

// A work with nothing moving for workStuckAfter goes to the owner, once for the stall.
func TestWorkStuckGoesToTheOwnerOnce(t *testing.T) {
	file := testCrew(t, workCrewRoles)
	newWork(t, file)

	_, _, err := zm(t, file, "task", "new", "dev", "--work", "W-1", "build the release")
	require.NoError(t, err)

	later := time.Now().Add(workStuckAfter + time.Hour)
	workBeatRun(t, file, later)
	workBeatRun(t, file, later.Add(time.Hour))

	c, err := crew.Load(file)
	require.NoError(t, err)

	all, _, err := askStore(c).Scan()
	require.NoError(t, err)

	n := 0
	for _, it := range all {
		if it.Work == "W-1" && strings.Contains(it.Title, "has not moved") {
			n++
		}
	}

	assert.Equal(t, 1, n)
}
