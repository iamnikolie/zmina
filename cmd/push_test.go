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

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/todolist"
)

func pushCrew(t *testing.T, body string) *crew.Crew {
	t.Helper()

	dir := t.TempDir()
	path := filepath.Join(dir, "crew.yaml")
	require.NoError(t, os.WriteFile(path, []byte("dir: "+dir+"\ntimezone: Europe/Warsaw\nnotify: [push]\n"+body+
		"roles:\n  dispatcher:\n"), 0o600))

	c, err := crew.Load(path)
	require.NoError(t, err)

	return c
}

func ids(items []todolist.Item) []string {
	out := []string{}
	for _, it := range items {
		out = append(out, it.ID)
	}

	return out
}

// A blocking item goes once, and again after notify_again while it still blocks; a new ask goes once, one already
// open when pushing began never; nothing goes in quiet hours, and what was due then goes after them.
func TestPushDue(t *testing.T) {
	warsaw, err := time.LoadLocation("Europe/Warsaw")
	require.NoError(t, err)

	start := time.Date(2026, 11, 9, 10, 0, 0, 0, warsaw)
	c := pushCrew(t, "notify_on: [blocking, ask]\nnotify_again: 6h\nquiet_hours: 23:00-08:00\n")
	st := shift.NewState()

	old := todolist.Item{ID: "A-1", Kind: "decision", Title: "old one", Created: start.Add(-time.Hour)}
	assert.Empty(t, ids(pushDue(c, st, []todolist.Item{old}, start)), "open before pushing began")
	assert.True(t, st.PushFrom.Equal(start))

	block := todolist.Item{ID: "A-2", Kind: "check", Title: "login", Blocks: "dev", Created: start.Add(time.Minute)}
	fresh := todolist.Item{ID: "A-3", Kind: "decision", Title: "name", Created: start.Add(2 * time.Minute)}
	items := []todolist.Item{old, block, fresh}

	assert.Equal(t, []string{"A-2", "A-3"}, ids(pushDue(c, st, items, start.Add(3*time.Minute))))
	assert.Empty(t, ids(pushDue(c, st, items, start.Add(4*time.Minute))), "once")
	assert.Empty(t, ids(pushDue(c, st, items, start.Add(5*time.Hour))))
	assert.Equal(t, []string{"A-2"}, ids(pushDue(c, st, items, start.Add(6*time.Hour+3*time.Minute))),
		"still blocking after notify_again")

	// A reminder's own ask went with the reminder.
	byAlarm := todolist.Item{ID: "A-4", Kind: "check", Title: "standup", Created: start.Add(7 * time.Hour), ByAlarm: true}
	items = append(items, byAlarm)
	assert.Equal(t, []string{"A-4"}, ids(pushDue(c, st, items, start.Add(7*time.Hour))),
		"reminders not pushed: its ask is a new ask like any")

	// Answered: it leaves the record; a later item of the same id would be new.
	items = []todolist.Item{old, fresh}
	assert.Empty(t, ids(pushDue(c, st, items, start.Add(8*time.Hour))))
	assert.NotContains(t, st.Pushed, "A-2")

	// Quiet hours hold it; the first beat after them sends it.
	night := time.Date(2026, 11, 9, 23, 30, 0, 0, warsaw)
	late := todolist.Item{ID: "T-5", Kind: "waiting", Title: "merge it?", Blocks: "dev", Created: night}
	items = append(items, late)
	assert.Empty(t, ids(pushDue(c, st, items, night)))
	assert.Empty(t, ids(pushDue(c, st, items, night.Add(8*time.Hour+29*time.Minute))))
	assert.Equal(t, []string{"T-5"}, ids(pushDue(c, st, items, night.Add(8*time.Hour+30*time.Minute))))

	// With reminders on, an ask a reminder made is not pushed again.
	c = pushCrew(t, "notify_on: [reminder, ask]\n")
	st = shift.NewState()
	st.PushFrom = start
	assert.Empty(t, ids(pushDue(c, st, []todolist.Item{byAlarm}, start.Add(8*time.Hour))))
	waiting := todolist.Item{ID: "T-6", Kind: "waiting", Title: "review", Blocks: "dev", Created: start.Add(time.Hour)}
	assert.Empty(t, ids(pushDue(c, st, []todolist.Item{waiting}, start.Add(8*time.Hour))), "blocking not on")
}

// A push says an item's id with the title someone gave it, else its kind: never its text or a recommendation.
func TestPushText(t *testing.T) {
	one := todolist.Item{ID: "A-2", Kind: "check", Title: "log in on the box", Named: "log in on the box", Blocks: "dev"}
	assert.Equal(t, "waits on you: A-2 log in on the box (blocks dev)", pushText([]todolist.Item{one}))

	untitled := todolist.Item{ID: "A-3", Kind: "decision", Text: "Which name? The secret plan", Rec: "acme"}
	task := todolist.Item{ID: "T-12", Kind: "waiting", Title: "Merge the branch with the key", Text: "Merge the branch with " +
		"the key", Blocks: "rev"}
	got := pushText([]todolist.Item{one, untitled, task})
	assert.Equal(t, "3 wait on you: A-2 log in on the box (blocks dev); A-3 decision; T-12 task (blocks rev)", got)
	assert.NotContains(t, got, "acme")
	assert.NotContains(t, got, "secret")
	assert.NotContains(t, got, "key", "a task's headline made from its text is not a title")
}

// The ticker pushes a blocking ask through the notify command once, with its event; todo ls says when it went.
func TestTickPushesBlockingAsk(t *testing.T) {
	dir := t.TempDir()
	pushed := filepath.Join(dir, "pushed")
	script := filepath.Join(dir, "push")
	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s|%s|%s\\n' \"$*\" \"$ZMINA_EVENT\" "+
		"\"$ZMINA_ALARM\" >> "+pushed+"\n"), 0o700))

	crewFile := testCrew(t, "notify: ["+script+", --title, zmina]\nnotify_on: [blocking, ask]\n")

	_, _, err := zm(t, crewFile, "tick")
	require.NoError(t, err)
	_, err = os.Stat(pushed)
	require.ErrorIs(t, err, os.ErrNotExist, "nothing waits: no push")

	_, _, err = zm(t, crewFile, "todo", "add", "Log in to the build box", "--title", "log in", "--blocks", "dev")
	require.NoError(t, err)

	out, _, err := zm(t, crewFile, "tick")
	require.NoError(t, err)
	assert.Contains(t, out, "push: A-1")
	assert.Equal(t, "--title zmina waits on you: A-1 log in (blocks dev)|blocking|A-1\n", string(mustRead(t, pushed)))

	_, _, err = zm(t, crewFile, "tick")
	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(string(mustRead(t, pushed)), "\n"), "once")

	out, _, err = zm(t, crewFile, "todo", "ls")
	require.NoError(t, err)
	assert.Regexp(t, `A-1\s+check\s+\S+\s+\S+ · blocks dev · pushed \w{3} \d\d:\d\d\s+log in`, out)

	_, _, err = zm(t, crewFile, "todo", "add", "Which name for the site?", "--rec", "acme")
	require.NoError(t, err)
	_, _, err = zm(t, crewFile, "tick")
	require.NoError(t, err)
	assert.Contains(t, string(mustRead(t, pushed)), "--title zmina waits on you: A-2 decision|ask|A-2\n",
		"no title: its kind, not its text")

	out, _, err = zm(t, crewFile, "log")
	require.NoError(t, err)
	assert.Contains(t, out, "waits on you: A-1 log in (blocks dev)")
}

// A notify command given as an argv starts with no shell, so a ~ in it is the home of whoever runs zmina; the text it
// is sent, its last argument, is data and is never expanded.
func TestNotifyArgvExpandsHome(t *testing.T) {
	crewFile := testCrew(t, "notify: [\"~/bin/push\", \"~/title\"]\n")
	home := os.Getenv("HOME") // testCrew gave this test a home of its own

	pushed := filepath.Join(home, "pushed")
	require.NoError(t, os.MkdirAll(filepath.Join(home, "bin"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home, "bin", "push"), []byte("#!/bin/sh\nprintf '%s\\n' \"$*\" >> "+
		pushed+"\n"), 0o700))

	c, err := crew.Load(crewFile)
	require.NoError(t, err)

	require.NoError(t, cli.Notify(c, crew.NotifyReminder, "R-1", "~/not-a-path"))
	assert.Equal(t, filepath.Join(home, "title")+" ~/not-a-path\n", string(mustRead(t, pushed)))
}

// A send that fails leaves the item due: it is tried again after pushRetry, not every beat, and goes once it works.
func TestPushFailedSendStaysDue(t *testing.T) {
	dir := t.TempDir()
	pushed := filepath.Join(dir, "pushed")
	broken := filepath.Join(dir, "broken")
	script := filepath.Join(dir, "push")
	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\n[ -e "+broken+" ] && { echo down >&2; exit 1; }\n"+
		"printf '%s\\n' \"$*\" >> "+pushed+"\n"), 0o700))
	require.NoError(t, os.WriteFile(broken, nil, 0o600))

	crewFile := testCrew(t, "notify: ["+script+"]\nnotify_on: [ask]\n")

	_, _, err := zm(t, crewFile, "tick")
	require.NoError(t, err)
	_, _, err = zm(t, crewFile, "todo", "add", "Pick one", "--title", "pick a name")
	require.NoError(t, err)

	out, _, err := zm(t, crewFile, "tick")
	require.NoError(t, err)
	assert.Contains(t, out, "push: A-1: notify: exit status 1: down")

	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: crewFile}}
	require.NoError(t, a.ReadState(func(s *shift.Shift) error {
		assert.NotContains(t, s.State.Pushed, "A-1", "not sent: not marked")
		assert.False(t, s.State.PushFailed.IsZero())

		return nil
	}))

	require.NoError(t, os.Remove(broken))
	out, _, err = zm(t, crewFile, "tick")
	require.NoError(t, err)
	assert.NotContains(t, out, "push:", "waits pushRetry after a failure")

	// pushRetry later (the failure moved back), it goes.
	require.NoError(t, a.WithState(func(s *shift.Shift) error {
		s.State.PushFailed = s.State.PushFailed.Add(-pushRetry)

		return nil
	}))
	out, _, err = zm(t, crewFile, "tick")
	require.NoError(t, err)
	assert.Contains(t, out, "push: A-1")
	assert.Equal(t, "waits on you: A-1 pick a name\n", string(mustRead(t, pushed)))
}

// A role waiting on its screen a quarter of an hour, whatever on, is an item that holds it up: pushed once, again after
// notify_again while the same wait lasts, and said by the role's name.
func TestPushTellsOfARoleWaitingOnItsScreen(t *testing.T) {
	c := pushCrew(t, "notify_on: [blocking]\nnotify_again: 6h\n")
	st := shift.NewState()
	now := time.Now()

	since := now.Add(-20 * time.Minute)
	views := []shift.View{
		{Role: "dev", State: shift.PresenceUp, Status: "waiting", Since: since},
		{Role: "qa", State: shift.PresenceUp, Status: "waiting", Since: now.Add(-5 * time.Minute)},
		{Role: "ops", State: shift.PresenceUp, Status: "idle", Since: since},
	}

	stuck := stuckItems(c, views, now)
	require.Len(t, stuck, 1, "only the one that has stood a quarter of an hour")
	assert.Equal(t, "dev", stuck[0].Blocks)

	due := pushDue(c, st, stuck, now)
	require.Len(t, due, 1)
	assert.Equal(t, "waits on you: dev waits on its screen since "+since.In(c.Location()).Format("Mon 15:04"), pushText(due))

	views = views[:1]
	assert.Empty(t, pushDue(c, st, stuckItems(c, views, now.Add(time.Hour)), now.Add(time.Hour)), "once")
	assert.Len(t, pushDue(c, st, stuckItems(c, views, now.Add(7*time.Hour)), now.Add(7*time.Hour)), 1, "again after notify_again")

	// The next wait is another item, pushed afresh.
	views[0].Since = now.Add(7*time.Hour - 30*time.Minute)
	assert.Len(t, pushDue(c, st, stuckItems(c, views, now.Add(7*time.Hour+time.Minute)), now.Add(7*time.Hour+time.Minute)), 1)
}
