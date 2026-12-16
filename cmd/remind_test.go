package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/alarm"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
)

func TestSleepNoteFromStdinAppearsInRemindLs(t *testing.T) {
	crewFile := testCrew(t, "  designer:\n")
	var out, errb bytes.Buffer
	root := NewRoot(&out, &errb)
	root.SetIn(strings.NewReader("Finish the review.\nThen check the tests.\n"))
	root.SetArgs([]string{"--crew", crewFile, "sleep", "designer", "--until", "+1h", "--note", "-"})
	require.NoError(t, root.Execute())

	for _, args := range [][]string{{"remind", "ls"}, {"remind", "ls", "--all"}} {
		text, _, err := zm(t, crewFile, args...)
		require.NoError(t, err)
		assert.Contains(t, text, "Finish the review. Then check the tests.")
		assert.NotContains(t, text, "you were put to sleep")
	}
	text, _, err := zm(t, crewFile, "remind", "ls", "--json")
	require.NoError(t, err)
	var list []alarm.Alarm
	require.NoError(t, json.Unmarshal([]byte(text), &list))
	require.Len(t, list, 1)
	assert.Equal(t, "Finish the review.\nThen check the tests.", list[0].Note)
	assert.Contains(t, list[0].Text, "you were put to sleep", "JSON preserves the stored fields")
}

// due moves an alarm into the past, as if its time had come while nobody looked.
func due(t *testing.T, crewFile, id string) {
	t.Helper()

	c, err := crew.Load(crewFile)
	require.NoError(t, err)

	_, err = cli.AlarmStore(c).Move(id, time.Now().Add(-time.Minute), "", time.Now())
	require.NoError(t, err)
}

func TestRemindTheOwner(t *testing.T) {
	dir := t.TempDir()
	pushed := filepath.Join(dir, "pushed")
	script := filepath.Join(dir, "push")
	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s|%s\\n' \"$*\" \"$ZMINA_ALARM\" >> "+pushed+"\n"),
		0o700))

	crewFile := testCrew(t, "notify: ["+script+", --title, zmina]\ntimezone: Europe/Warsaw\n")

	note := filepath.Join(dir, "note.md")
	require.NoError(t, os.WriteFile(note, []byte("Decide on the one-pager.\n"), 0o600))

	out, _, err := zm(t, crewFile, "remind", "+2m", "the", "site", "is", "on", "hold", "--note", note)
	require.NoError(t, err)
	assert.Regexp(t, `^R-1 · you · \w{3} \d+ \w{3} \d\d:\d\d \(in [12]m\)\n$`, out)

	_, _, err = zm(t, crewFile, "remind", "soon", "x")
	require.ErrorContains(t, err, "cannot read the time")

	_, _, err = zm(t, crewFile, "remind", "+1m", "x", "--role", "nobody")
	require.Error(t, err)

	out, _, err = zm(t, crewFile, "remind", "ls")
	require.NoError(t, err)
	assert.Regexp(t, `^the site is on hold\s+R-1\s+.*\(in [12]m\)\s+you\s+remind\n$`, out, "the words first, then the id")

	_, _, err = zm(t, crewFile, "tick")
	require.NoError(t, err)

	out, _, err = zm(t, crewFile, "todo", "ls")
	require.NoError(t, err)
	assert.Equal(t, "nothing waits on you\n", out, "not yet")

	due(t, crewFile, "R-1")

	out, _, err = zm(t, crewFile, "tick")
	require.NoError(t, err)
	assert.Contains(t, out, "R-1: reminded you: the site is on hold → A-1")
	assert.Contains(t, out, "R-1: notified")
	assert.Equal(t, "--title zmina the site is on hold|R-1\n", string(mustRead(t, pushed)))

	out, _, err = zm(t, crewFile, "todo", "ls", "--full")
	require.NoError(t, err)
	assert.Regexp(t, `A-1\s+check\s+\S+\s+remind\s+the site is on hold\n\nDecide on the one-pager.`, out)

	out, _, err = zm(t, crewFile, "todo", "ls")
	require.NoError(t, err)
	assert.Regexp(t, `(?m)^A-1\s+check\s+\S+\s+remind\s+the site is on hold$`, out, "compact: its title, one line")

	_, _, err = zm(t, crewFile, "tick")
	require.NoError(t, err)
	assert.Equal(t, "--title zmina the site is on hold|R-1\n", string(mustRead(t, pushed)), "rings once")

	out, _, err = zm(t, crewFile, "remind", "ls", "--all")
	require.NoError(t, err)
	assert.Regexp(t, `the site is on hold\s+R-1\s+.*ago\)\s+you\s+remind\s+rang → A-1`, out)

	out, _, err = zm(t, crewFile, "remind", "ls")
	require.NoError(t, err)
	assert.Equal(t, "no alarms set\n", out)
}

func TestRemindMoveOff(t *testing.T) {
	crewFile := testCrew(t, "")

	_, _, err := zm(t, crewFile, "remind", "tomorrow", "standup")
	require.NoError(t, err)

	out, _, err := zm(t, crewFile, "remind", "move", "1", "tomorrow", "11:30")
	require.NoError(t, err)
	assert.Contains(t, out, "R-1 · you · ")
	assert.Contains(t, out, "11:30")

	out, _, err = zm(t, crewFile, "remind", "off", "r-1")
	require.NoError(t, err)
	assert.Equal(t, "R-1 · off\n", out)

	_, _, err = zm(t, crewFile, "remind", "move", "1", "+1h")
	require.ErrorContains(t, err, "R-1 already off")
}

func TestRoleAlarmAndSleep(t *testing.T) {
	crewFile := testCrew(t, "  designer:\n")

	out, _, err := zm(t, crewFile, "remind", "+5m", "look", "at", "the", "review", "--role", "designer")
	require.NoError(t, err)
	assert.Contains(t, out, "R-1 · designer · ")

	due(t, crewFile, "R-1")

	out, _, err = zm(t, crewFile, "tick")
	require.NoError(t, err)
	assert.Contains(t, out, "R-1: designer told, started")

	out, _, err = zm(t, crewFile, "queue", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "[zmina alarm] look at the review")

	_, _, err = zm(t, crewFile, "sleep", "designer")
	require.ErrorContains(t, err, "--until")

	_, _, err = zm(t, crewFile, "sleep", "dispatcher", "--until", "+1h")
	require.ErrorContains(t, err, "never sleeps")

	// The fake claude draws its input line.
	require.Eventually(t, func() bool {
		out, _, _ := zm(t, crewFile, "peek", "designer")

		return strings.Contains(out, "❯")
	}, 15*time.Second, 100*time.Millisecond)

	out, _, err = zm(t, crewFile, "sleep", "designer", "--until", "+1h")
	require.NoError(t, err)
	assert.Regexp(t, `^designer asleep until .* \(in (59m|1h)\) · R-2\n$`, out)

	out, _, err = zm(t, crewFile, "ls")
	require.NoError(t, err)
	assert.Regexp(t, `(?m)^down: .*designer \(asleep until \w{3} \d\d:\d\d\)`, out)

	due(t, crewFile, "R-2")

	out, _, err = zm(t, crewFile, "tick")
	require.NoError(t, err)
	assert.Contains(t, out, "R-2: designer told, started")

	out, _, err = zm(t, crewFile, "queue", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "[zmina alarm] you were put to sleep")

	out, _, err = zm(t, crewFile, "ls")
	require.NoError(t, err)
	assert.NotContains(t, out, "asleep")
}

func TestLaterUntilComesBack(t *testing.T) {
	crewFile := testCrew(t, "")

	out, _, err := zm(t, crewFile, "later", "add", "the", "one-pager", "--until", "+3h")
	require.NoError(t, err)
	assert.Regexp(t, `^L-1 · back .* · R-1\n$`, out)

	due(t, crewFile, "R-1")

	out, _, err = zm(t, crewFile, "tick")
	require.NoError(t, err)
	assert.Contains(t, out, "R-1: L-1 is back on your todo")

	out, _, err = zm(t, crewFile, "todo", "ls", "--json")
	require.NoError(t, err)
	assert.Contains(t, out, `"kind": "later"`)

	out, _, err = zm(t, crewFile, "todo", "park", "L-1")
	require.NoError(t, err)
	assert.Equal(t, "L-1 · parked again\n", out)

	out, _, err = zm(t, crewFile, "todo", "ls")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(out, "nothing waits on you"))

	out, _, err = zm(t, crewFile, "later", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "L-1")
}

// remind ls leads with the alarm's words, clipped, and puts the id after them; --full keeps them whole; --json is the
// stored alarms as before.
func TestRemindLsWordsBeforeIds(t *testing.T) {
	crewFile := testCrew(t, "")
	long := "check the rollout " + strings.Repeat("and then look again ", 8) + "at the very end"

	_, _, err := zm(t, crewFile, "remind", "tomorrow", long)
	require.NoError(t, err)

	out, _, err := zm(t, crewFile, "remind", "ls")
	require.NoError(t, err)
	assert.Regexp(t, `^check the rollout and then look again[^\n]{20,}…\s+R-1\s+\w{3} \d+ \w{3} \d\d:\d\d \(in \d+h\)\s+you\s+remind\n$`, out)

	out, _, err = zm(t, crewFile, "remind", "ls", "--full")
	require.NoError(t, err)
	assert.Contains(t, out, "at the very end  ", "the whole text, the id after it")
	assert.Regexp(t, `at the very end\s+R-1\s`, out)

	text, _, err := zm(t, crewFile, "remind", "ls", "--json")
	require.NoError(t, err)

	var list []alarm.Alarm
	require.NoError(t, json.Unmarshal([]byte(text), &list))
	require.Len(t, list, 1)
	assert.Equal(t, "R-1", list[0].ID)
	assert.Equal(t, long, list[0].Text, "JSON keeps the stored text whole")
}

// A parked item's return shows its words, then its alarm and the item.
func TestRemindLsLaterAlarmNamesTheItemAfterItsWords(t *testing.T) {
	crewFile := testCrew(t, "")

	_, _, err := zm(t, crewFile, "later", "add", "renew the certificate", "--until", "+3h")
	require.NoError(t, err)

	out, _, err := zm(t, crewFile, "remind", "ls")
	require.NoError(t, err)
	assert.Regexp(t, `^renew the certificate\s+R-1 · L-1\s+.*\s+you\s+later\n$`, out)
}

// An alarm whose notify failed is not rung: remind ls says it is not delivered yet and why, a later beat tries the
// notify again once its gap is over, and one that went out is rung and runs no more.
func TestReminderWhoseNotifyFailedIsNotRungAndIsTriedAgain(t *testing.T) {
	dir := t.TempDir()
	pushed := filepath.Join(dir, "pushed")
	script := filepath.Join(dir, "push")
	failing := "#!/bin/sh\necho boom >&2\nexit 1\n"
	working := "#!/bin/sh\nprintf '%s\\n' \"$ZMINA_ALARM\" >> " + pushed + "\n"
	require.NoError(t, os.WriteFile(script, []byte(failing), 0o700))

	crewFile := testCrew(t, "notify: ["+script+"]\n")

	_, _, err := zm(t, crewFile, "remind", "+2m", "pay", "the", "invoice")
	require.NoError(t, err)
	due(t, crewFile, "R-1")

	out, _, err := zm(t, crewFile, "tick")
	require.NoError(t, err)
	assert.Contains(t, out, "R-1: reminded you: pay the invoice → A-1")
	assert.Contains(t, out, "R-1: notify: exit status 1: boom")

	out, _, err = zm(t, crewFile, "remind", "ls")
	require.NoError(t, err)
	assert.Regexp(t, `pay the invoice\s+R-1\s.*\s+you\s+remind\s+set, not delivered yet \(1 try, last: notify: exit status 1: boom\)\n$`, out)

	// Its gap is not over: the next beat leaves it.
	out, _, err = zm(t, crewFile, "tick")
	require.NoError(t, err)
	assert.NotContains(t, out, "R-1")

	// The gap over, and the command working again.
	c, err := crew.Load(crewFile)
	require.NoError(t, err)

	al, err := cli.AlarmStore(c).Get("R-1")
	require.NoError(t, err)

	al.Tried = time.Now().Add(-time.Hour)
	require.NoError(t, cli.AlarmStore(c).Put(al))
	require.NoError(t, os.WriteFile(script, []byte(working), 0o700))

	out, _, err = zm(t, crewFile, "tick")
	require.NoError(t, err)
	assert.Contains(t, out, "R-1: trying again (2 of ")
	assert.Contains(t, out, "R-1: notified")
	assert.Equal(t, "R-1\n", string(mustRead(t, pushed)))

	out, _, err = zm(t, crewFile, "remind", "ls", "--all")
	require.NoError(t, err)
	assert.Regexp(t, `pay the invoice\s+R-1\s.*\s+you\s+remind\s+rang → A-1\n$`, out)

	_, _, err = zm(t, crewFile, "tick")
	require.NoError(t, err)
	assert.Equal(t, "R-1\n", string(mustRead(t, pushed)), "rung: not pushed again")

	todo, _, err := zm(t, crewFile, "todo", "ls")
	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(todo, "pay the invoice"), "one check on the todo, not one per try")
}

// An alarm that could not be delivered stays on remind ls, in words, until it is taken off.
func TestRemindLsShowsAnAlarmThatCouldNotBeDelivered(t *testing.T) {
	crewFile := testCrew(t, "")

	for _, words := range []string{"call the bank", "renew the domain", "later one"} {
		_, _, err := zm(t, crewFile, "remind", "+1h", words)
		require.NoError(t, err)
	}

	c, err := crew.Load(crewFile)
	require.NoError(t, err)

	failed, err := cli.AlarmStore(c).Get("R-1")
	require.NoError(t, err)

	failed.State, failed.Tries, failed.TryErr = alarm.Failed, 6, "notify: exit status 1: boom"
	require.NoError(t, cli.AlarmStore(c).Put(failed))

	trying, err := cli.AlarmStore(c).Get("R-2")
	require.NoError(t, err)

	trying.Owed, trying.Tries, trying.TryErr = "renew the domain", 2, "tell box/ops: outbox is full"
	require.NoError(t, cli.AlarmStore(c).Put(trying))

	out, _, err := zm(t, crewFile, "remind", "ls")
	require.NoError(t, err)
	assert.Regexp(t, `(?m)^call the bank\s+R-1\s.*\s+you\s+remind\s+failed, not delivered after 6 tries: notify: exit status 1: boom$`, out)
	assert.Regexp(t, `(?m)^renew the domain\s+R-2\s.*\s+you\s+remind\s+set, not delivered yet \(2 tries, last: tell box/ops: outbox is full\)$`, out)
	assert.Regexp(t, `(?m)^later one\s+R-3\s.*\s+you\s+remind$`, out, "an alarm that waits has no state to say")

	out, _, err = zm(t, crewFile, "show", "R-1")
	require.NoError(t, err)
	assert.Contains(t, out, "failed, not delivered after 6 tries")
	assert.Contains(t, out, "last try failed: notify: exit status 1: boom")

	text, _, err := zm(t, crewFile, "remind", "ls", "--json")
	require.NoError(t, err)

	var list []alarm.Alarm
	require.NoError(t, json.Unmarshal([]byte(text), &list))
	require.Len(t, list, 3)
	assert.Equal(t, alarm.Failed, list[0].State, "failed first")
	assert.Equal(t, 6, list[0].Tries)

	out, _, err = zm(t, crewFile, "remind", "off", "R-1")
	require.NoError(t, err)
	assert.Equal(t, "R-1 · off\n", out)

	out, _, err = zm(t, crewFile, "remind", "ls")
	require.NoError(t, err)
	assert.NotContains(t, out, "call the bank")
}
