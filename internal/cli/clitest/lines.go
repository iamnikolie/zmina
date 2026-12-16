package clitest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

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
