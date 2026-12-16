package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
)

// linesFixture is a crew of dev and qa, each with an unacked line, a waiting one and a failed one.
// Its lines are an hour older than now.
func linesFixture(t *testing.T, now time.Time) string {
	t.Helper()

	file := testCrew(t, "  dev: {}\n  qa: {}\n")

	failedLines(t, file, "dev", nil, shift.Failed{Line: "[dispatcher] refused for dev", Error: "tmux refused", At: now.Add(-time.Hour)})
	failedLines(t, file, "qa", nil, shift.Failed{Line: "[dispatcher] refused for qa", Error: "tmux refused", At: now.Add(-time.Hour)})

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

// zmCode runs one command line and gives its stdout, its stderr and its exit code.
func zmCode(t *testing.T, file, stdin string, args ...string) (string, string, int) {
	t.Helper()

	var out, errb bytes.Buffer

	root := NewRoot(&out, &errb)
	root.SetIn(strings.NewReader(stdin))

	code := 0
	if err := runLine(root, append([]string{"--crew", file}, args...)); err != nil {
		code = 1

		var ee *cli.ExitError
		if errors.As(err, &ee) {
			code = ee.Code
		}
	}

	return out.String(), errb.String(), code
}

// zmina lines shows the role's lines: unacked first, then what waits and what failed; --all every role's.
func TestLinesShowsARolesUnackedWaitingAndFailed(t *testing.T) {
	file := linesFixture(t, time.Now())

	out, _, code := zmCode(t, file, "", "lines", "--role", "dev")
	require.Zero(t, code)

	assert.Contains(t, out, "unacked (zmina ack <ids> once handled):\n  S-1  dev  since ")
	assert.Contains(t, out, "merge the login page")
	assert.Contains(t, out, "waits for dev")
	assert.Contains(t, out, "refused for dev")
	assert.Contains(t, out, "zmina lines retry dev is safe")
	assert.NotContains(t, out, "qa", "another role's lines are not listed")
	assert.Less(t, strings.Index(out, "S-1"), strings.Index(out, "dev:\n"), "unacked lines come first")

	all, _, code := zmCode(t, file, "", "lines", "--all")
	require.Zero(t, code)

	for _, want := range []string{"S-1  dev", "S-2  qa", "waits for dev", "waits for qa", "refused for dev", "refused for qa"} {
		assert.Contains(t, all, want)
	}

	js, _, code := zmCode(t, file, "", "lines", "--role", "qa", "--json")
	require.Zero(t, code)

	var v struct {
		Unacked []shift.Ack       `json:"unacked"`
		Queues  []shift.QueueView `json:"queues"`
	}
	require.NoError(t, json.Unmarshal([]byte(js), &v))
	require.Len(t, v.Unacked, 1)
	assert.Equal(t, "S-2", v.Unacked[0].ID)
	require.Len(t, v.Queues, 1)
	assert.Equal(t, "qa", v.Queues[0].Role)

	// A role with nothing says so, and --json has empty lists, not null.
	empty := testCrew(t, "  dev: {}\n")

	out, _, code = zmCode(t, empty, "", "lines", "--role", "dev")
	require.Zero(t, code)
	assert.Equal(t, "nothing waits\n", out)

	js, _, code = zmCode(t, empty, "", "lines", "--role", "dev", "--json")
	require.Zero(t, code)
	assert.JSONEq(t, `{"unacked":[],"queues":[]}`, js)
}

// The old names print what the new ones print, stdout, exit code and --json byte for byte; a run by hand is told the new
// name once a day, the session-start hook's pending --brief never.
func TestLinesOldNamesRunTheNewOnes(t *testing.T) {
	const (
		pending = "zmina pending is now zmina lines unacked\n"
		ls      = "zmina queue ls is now zmina lines ls\n"
		retry   = "zmina queue retry is now zmina lines retry\n"
		drop    = "zmina queue drop is now zmina lines drop\n"
	)

	now := time.Now()

	for _, c := range []struct {
		old, new []string
		notice   string
	}{
		{[]string{"pending"}, []string{"lines", "unacked"}, pending},
		{[]string{"pending", "--all"}, []string{"lines", "unacked", "--all"}, pending},
		{[]string{"pending", "--role", "dev", "--json"}, []string{"lines", "unacked", "--role", "dev", "--json"}, pending},
		{[]string{"pending", "--role", "dev", "--brief"}, []string{"lines", "unacked", "--role", "dev", "--brief"}, ""},
		{[]string{"queue", "ls"}, []string{"lines", "ls"}, ls},
		{[]string{"queue", "ls", "--json"}, []string{"lines", "ls", "--json"}, ls},
		{[]string{"queue", "ls", "--full"}, []string{"lines", "ls", "--full"}, ls},
		{[]string{"queue", "retry", "dev"}, []string{"lines", "retry", "dev"}, retry},
		{[]string{"queue", "retry"}, []string{"lines", "retry"}, retry},
		{[]string{"queue", "drop", "qa"}, []string{"lines", "drop", "qa"}, drop},
		{[]string{"queue", "drop", "qa", "--all"}, []string{"lines", "drop", "qa", "--all"}, drop},
	} {
		// Each on a crew of its own, both alike: retry and drop change what the next one reads, and each crew is told once.
		want, got := linesFixture(t, now), linesFixture(t, now)
		wantOut, wantErr, wantCode := zmCode(t, want, "", c.new...)
		gotOut, gotErr, gotCode := zmCode(t, got, "", c.old...)
		wantOut, gotOut = strings.ReplaceAll(wantOut, want, "crew.yaml"), strings.ReplaceAll(gotOut, got, "crew.yaml")

		assert.Equal(t, wantOut, gotOut, "%v", c.old)
		assert.Equal(t, wantCode, gotCode, "%v", c.old)
		assert.Equal(t, wantErr+c.notice, gotErr, "%v", c.old)
	}

	// The hook: what it gives the session is the same, and it says nothing more.
	file := linesFixture(t, now)
	hook := `{"session_id":"sid-1","source":"startup"}`

	want, wantErr, wantCode := zmCode(t, file, hook, "lines", "unacked", "--role", "dev", "--brief")
	got, gotErr, gotCode := zmCode(t, file, hook, "pending", "--role", "dev", "--brief")

	assert.Equal(t, want, got)
	assert.Equal(t, wantCode, gotCode)
	assert.Equal(t, wantErr, gotErr)
	assert.Contains(t, got, "S-1")

	// By hand it is told once a day.
	_, first, _ := zmCode(t, file, "", "pending")
	_, second, _ := zmCode(t, file, "", "pending")

	assert.Equal(t, pending, first)
	assert.Empty(t, second)
}

// The hook still says pending --brief, and a hook line resolves through the old name to the new command's flags.
func TestPendingBriefStaysAHookRun(t *testing.T) {
	root := newRoot(&app{App: &cli.App{Out: io.Discard, Err: io.Discard}})

	c, _, err := root.Find([]string{"lines", "unacked"})
	require.NoError(t, err)
	require.NoError(t, c.ParseFlags([]string{"--role", "dev", "--brief"}))
	assert.True(t, cli.IsHookRun(c))
}

// lines --full gives an unacked line whole; without it the line is clipped, as lines unacked clips it.
func TestLinesFullGivesUnackedLinesWhole(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	long := strings.Repeat("x", 140) + " the end of it"

	c, err := crew.Load(file)
	require.NoError(t, err)

	l, err := shift.Lock(c.StateDir())
	require.NoError(t, err)

	if l.Acks == nil {
		l.Acks = map[string]*shift.Ack{}
	}

	l.Acks["S-1"] = &shift.Ack{ID: "S-1", Role: "dev", Text: long, First: time.Now(), Last: time.Now()}
	require.NoError(t, l.Save())

	out, _, code := zmCode(t, file, "", "lines", "--role", "dev", "--full")
	require.Zero(t, code)
	assert.Contains(t, out, long)

	out, _, code = zmCode(t, file, "", "lines", "--role", "dev")
	require.Zero(t, code)
	assert.Contains(t, out, "S-1")
	assert.NotContains(t, out, "the end of it")

	out, _, code = zmCode(t, file, "", "lines", "unacked", "--role", "dev")
	require.Zero(t, code)
	assert.NotContains(t, out, "the end of it")
}
