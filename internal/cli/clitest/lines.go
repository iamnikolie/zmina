package clitest

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/todolist"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/inbox"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/stretchr/testify/require"
)

// PutBellAt stores a doorbell's text for role in the crew's inbox at at (zero: now) and returns its id.
func PutBellAt(t *testing.T, c *crew.Crew, role, body string, at time.Time) string {
	t.Helper()

	id := inbox.IDOf("bell " + role + "\x00" + body)
	require.NoError(t, (&inbox.Store{Dir: c.Layout().Inbox()}).Put(inbox.Entry{ID: id, From: "queue " + role, At: at, Role: role,
		Body: body}))

	return id
}

// writeCards puts a role's card file where zmina keeps it, as an earlier pass wrote it.
func WriteCards(t *testing.T, file, role string, cards ...shift.Card) {
	t.Helper()

	c, err := crew.Load(file)
	require.NoError(t, err)

	raw, err := json.Marshal(map[string]any{"version": 1, "cards": cards})
	require.NoError(t, err)

	path := c.Layout().DeliveryCards(role)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, raw, 0o600))
}

// cardAt is a moment of the day as queue ls shows it in the machine's zone.
func CardAt(day, hour, minute int) time.Time {
	return time.Date(2026, 11, day, hour, minute, 0, 0, time.Local)
}

// failedLines writes a role's failed lines, and the line typed into it last, to the crew's state.
func FailedLines(t *testing.T, file, role string, sent *shift.Sent, failed ...shift.Failed) {
	t.Helper()

	c, err := crew.Load(file)
	require.NoError(t, err)

	l, err := shift.Lock(c.StateDir())
	require.NoError(t, err)

	rs := l.Role(role)
	rs.Failed, rs.Sent = failed, sent
	require.NoError(t, l.Save())
}

// LinesFixture is a crew of dev and qa, each with an unacked line, a waiting one and a failed one.
// Its lines are an hour older than now.
func LinesFixture(t *testing.T, now time.Time) string {
	t.Helper()

	file := Crew(t, "  dev: {}\n  qa: {}\n")

	FailedLines(t, file, "dev", nil, shift.Failed{Line: "[dispatcher] refused for dev", Error: "tmux refused", At: now.Add(-time.Hour)})
	FailedLines(t, file, "qa", nil, shift.Failed{Line: "[dispatcher] refused for qa", Error: "tmux refused", At: now.Add(-time.Hour)})

	c, err := crew.Load(file)
	require.NoError(t, err)

	l, err := shift.Lock(c.StateDir())
	require.NoError(t, err)

	l.Role("dev").Inbox = []string{"[dispatcher] waits for dev"}
	l.Role("qa").Inbox = []string{"[dispatcher] waits for qa"}

	if l.Acks == nil {
		l.Acks = map[string]*shift.Ack{}
	}

	l.Acks["S-1"] = &shift.Ack{ID: "S-1", Role: "dev", Text: "merge the login page", First: now.Add(-time.Hour), Last: now.Add(-time.Hour)}
	l.Acks["S-2"] = &shift.Ack{ID: "S-2", Role: "qa", Text: "check the acme form", First: now.Add(-time.Hour), Last: now.Add(-time.Hour)}
	require.NoError(t, l.Save())

	return file
}

// Bodies are the dispatcher's signals as they were noted, without the ids they wait for their ack under.
func Bodies(signals []string) []string {
	out := make([]string, 0, len(signals))
	for _, sig := range signals {
		out = append(out, shift.SignalBody(sig))
	}

	return out
}

// PushCrew is a crew file whose owner is told by push, with body before its roles: a dispatcher alone.
func PushCrew(t *testing.T, body string) *crew.Crew {
	t.Helper()

	dir := t.TempDir()
	path := filepath.Join(dir, "crew.yaml")
	require.NoError(t, os.WriteFile(path, []byte("dir: "+dir+"\ntimezone: Europe/Warsaw\nnotify: [push]\n"+body+
		"roles:\n  dispatcher:\n"), 0o600))

	c, err := crew.Load(path)
	require.NoError(t, err)

	return c
}

// Ids are the ids of items, in order.
func Ids(items []todolist.Item) []string {
	out := []string{}
	for _, it := range items {
		out = append(out, it.ID)
	}

	return out
}

// Due moves an alarm into the past, as if its time had come while nobody looked.
func Due(t *testing.T, crewFile, id string) {
	t.Helper()

	c, err := crew.Load(crewFile)
	require.NoError(t, err)

	_, err = cli.AlarmStore(c).Move(id, time.Now().Add(-time.Minute), "", time.Now())
	require.NoError(t, err)
}

// AskerSignals is the dispatcher's waiting signals, one per line.
func AskerSignals(t *testing.T, file string) string {
	t.Helper()

	st, err := shift.Read(filepath.Dir(file))
	require.NoError(t, err)

	return strings.Join(Bodies(st.Signals), "\n")
}

// EventsOf is the names of the events in the crew's log, in order.
func EventsOf(t *testing.T, file string) []string {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join(filepath.Dir(file), "events.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	require.NoError(t, err)

	var out []string

	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var e struct{ Event string }
		if line != "" {
			require.NoError(t, json.Unmarshal([]byte(line), &e))
			out = append(out, e.Event)
		}
	}

	return out
}

// Draft is a file named name with body in a temp dir of its own, as a draft the owner hands a command.
func Draft(t *testing.T, name, body string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(p, []byte(body), 0o600))

	return p
}

// Flat is text as one line: the quote marks of markdown off, every run of white space one space.
func Flat(text string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimPrefix(strings.TrimSpace(l), "> ")
	}

	return strings.Join(strings.Fields(strings.Join(lines, " ")), " ")
}
