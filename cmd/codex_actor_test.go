package cmd

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/itemview"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// In a crew that has a seat on the shared Codex daemon, a command with no $ZMINA_ROLE and a Codex thread no seat runs acts as codex-thread,
// not as the owner's hand: what it writes is signed so (note, todo, lesson, inbox fetch), a seat's own thread still acts as the seat, and
// the plain shell, which carries no thread, is the hand. A crew with no such seat is unchanged.
func TestACodexThreadOfNoSeatSignsAsCodexThreadWhereSeatsAreShared(t *testing.T) {
	file := testCrew(t, codexSeats("dev")+"  dev2: {}\n")
	seats := newCodexSeatCrew(t, file, map[string]string{"dev": "thread-1"})

	for who, c := range map[string]struct{ role, thread, want string }{
		"a seat's own thread": {"", "thread-1", "dev"},
		"a thread of no seat": {"", "thread-child", "codex-thread"},
		"the plain shell":     {"", "", "hand"},
		"a role":              {"dev2", "thread-child", "dev2"},
	} {
		_, errOut, err := seats.Zm(t, c.role, c.thread, "note", "--if-up=false", "from "+who)
		require.NoError(t, err, errOut)

		assert.Contains(t, dispatcherLines(t, file), c.want+": from "+who, who)

		_, errOut, err = seats.Zm(t, c.role, c.thread, "todo", "add", "a question from "+who, "--title", "q")
		require.NoError(t, err, errOut)

		_, errOut, err = seats.Zm(t, c.role, c.thread, "lesson", "add", "a rule from "+who, "--why", "it holds")
		require.NoError(t, err, errOut)
	}

	asks, _, err := cli.AskStore(mustCrew(t, file)).Scan()
	require.NoError(t, err)

	by := map[string]string{}
	for _, ask := range asks {
		by[strings.TrimPrefix(ask.Text, "a question from ")] = ask.By
	}

	assert.Equal(t, map[string]string{"a seat's own thread": "dev", "a thread of no seat": "codex-thread", "the plain shell": "hand", "a role": "dev2"}, by)

	lessons, err := itemview.LessonStore(mustCrew(t, file)).All()
	require.NoError(t, err)

	got := map[string]string{}
	for _, l := range lessons {
		got[strings.TrimPrefix(l.Rule, "a rule from ")] = l.Role
	}

	assert.Equal(t, map[string]string{"a seat's own thread": "dev", "a thread of no seat": "codex-thread", "the plain shell": "hand", "a role": "dev2"}, got)
}

func TestACodexThreadIsTheHandWhereNoSeatIsShared(t *testing.T) {
	file := testCrew(t, "  dev: {}\n  dev2:\n    runtime: codex\n")
	t.Setenv("CODEX_THREAD_ID", "thread-owner")

	_, errOut, err := zm(t, file, "note", "--if-up=false", "from the owner's Codex")
	require.NoError(t, err, errOut)
	assert.Contains(t, dispatcherLines(t, file), "hand: from the owner's Codex")

	_, _, err = zm(t, file, "limits", "release", "claude")
	assert.NotContains(t, errString(err), "only the owner or the dispatcher", "the owner's own Codex acts as the owner")
}

// What only the owner or the dispatcher may do is refused to codex-thread, and the refusal says how the owner acts. The ack of a line is
// the role's own: codex-thread acks none of a seat's, a seat's own thread acks its own.
func TestCodexThreadHoldsNoAuthorityOfTheOwnersAndSaysHowTheOwnerActs(t *testing.T) {
	file := testCrew(t, codexSeats("dev")+"  dev2: {}\n")
	seats := newCodexSeatCrew(t, file, map[string]string{"dev": "thread-1"})

	_, _, err := seats.Zm(t, "", "thread-child", "limits", "release", "claude")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "only the owner or the dispatcher can lift a hold")
	assert.Contains(t, err.Error(), "acts as codex-thread and not as the owner")
	assert.Contains(t, err.Error(), "run from a plain terminal")

	// The plain shell, and a seat's own thread (which is a role: the dispatcher alone otherwise), are as they were.
	_, _, err = seats.Zm(t, "", "", "limits", "release", "claude")
	assert.NotContains(t, errString(err), "only the owner or the dispatcher")

	_, _, err = seats.Zm(t, "", "thread-1", "limits", "release", "claude")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "run from a plain terminal", "a seat is a role: no word of the owner's shell")

	// The ack of a line is its reader's own: codex-thread acks none of a seat's, the seat's own thread acks its own.
	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: file}}
	require.NoError(t, a.WithState(func(s *shift.Shift) error {
		s.State.Acks = map[string]*shift.Ack{"S-1": {ID: "S-1", Role: "dev", Text: "look"}, "S-2": {ID: "S-2", Role: "dev", Text: "and this"}}

		return nil
	}))

	out, errOut, err := seats.Zm(t, "", "thread-child", "ack", "S-1")
	require.NoError(t, err)
	assert.Equal(t, "nothing acked\n", out)
	assert.Contains(t, errOut, "S-1 is dev's line, not codex-thread's: left for dev to ack")

	out, _, err = seats.Zm(t, "", "thread-1", "ack", "S-1")
	require.NoError(t, err)
	assert.Equal(t, "acked S-1\n", out)

	out, _, err = seats.Zm(t, "", "thread-1", "ack", "--all")
	require.NoError(t, err)
	assert.Equal(t, "acked S-2\n", out)

	// plugin deliver is the ticker's and the owner's: a thread of no seat is not the owner.
	_, _, err = seats.Zm(t, "", "thread-child", "plugin", "deliver")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "a role (codex-thread) does not run it")
	assert.Contains(t, err.Error(), "run it from a plain terminal")

	_, _, err = seats.Zm(t, "", "thread-1", "plugin", "deliver")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "a role (dev) does not run it", "a seat's tool is the seat's")
}

func errString(err error) string {
	if err == nil {
		return ""
	}

	return err.Error()
}

// lastBy is who the newest event of that name in the crew's log says acted, "-" when there is none.
func lastBy(t *testing.T, file, event string) string {
	t.Helper()

	evs, err := cli.EventLog(mustCrew(t, file)).Read(events.Filter{})
	require.NoError(t, err)

	got := "-"

	for _, e := range evs {
		if e.Event == event {
			got = e.By
		}
	}

	return got
}

// The commands that were signed by $ZMINA_ROLE alone, so that a Codex seat's tool passed for the owner's hand, sign as who ran them: a
// seat's own thread is the seat, a thread of no seat in a crew with shared seats is codex-thread, the plain shell is the hand and a role
// is itself. They are a seat edit, putting a version of the crew file back, a retention pass and a refused screen-rules.yaml. Nothing
// here is refused to anyone: only the name in the history and the log changes.
func TestCodexThreadSignsSeatEditsRestoresRetentionAndRefusedScreenRules(t *testing.T) {
	for _, c := range []struct{ name, role, thread, want string }{
		{"a seat's own thread", "", "thread-1", "dev"},
		{"a thread of no seat", "", "thread-child", "codex-thread"},
		{"the plain shell", "", "", "hand"},
		{"a role", "dev2", "thread-child", "dev2"},
	} {
		t.Run(c.name, func(t *testing.T) {
			file := testCrew(t, codexSeats("dev")+"  dev2: {}\nnonsense_key: 1\n") // a file with a warning of its own
			seats := newCodexSeatCrew(t, file, map[string]string{"dev": "thread-1"})

			_, errOut, err := seats.Zm(t, c.role, c.thread, "seat", "set", "dev2", "about=notes")
			require.NoError(t, err, errOut)
			assert.Equal(t, c.want, lastBy(t, file, "crew-changed"), "seat set")

			// Something to put back: the file before that edit is version 1.
			_, errOut, err = seats.Zm(t, c.role, c.thread, "crew", "history", "--restore", "1")
			require.NoError(t, err, errOut)
			assert.Equal(t, c.want, lastBy(t, file, "crew-changed"), "crew history --restore")

			versions, err := crew.HistoryOf(file).List()
			require.NoError(t, err)
			require.NotEmpty(t, versions)
			assert.Equal(t, c.want, versions[0].By, "the history names who too")

			_, errOut, err = seats.Zm(t, c.role, c.thread, "retention")
			require.NoError(t, err, errOut)
			assert.Equal(t, c.want, lastBy(t, file, "retention"), "retention")

			require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(file), "screen-rules.yaml"), []byte(badScreenRules), 0o600))
			asNewProcess()

			_, errOut, err = seats.Zm(t, c.role, c.thread, "ls")
			require.NoError(t, err, errOut)
			assert.Equal(t, c.want, lastBy(t, file, cli.ScreenRulesEvent), "a refused screen-rules.yaml")
			assert.Equal(t, 1, strings.Count(errOut, "is ignored and the embedded screen rules stay in force"), errOut)
			assert.Zero(t, strings.Count(errOut, `unknown key "nonsense_key"`),
				"an earlier command already warned of this crew-file version")
		})
	}
}

// retire marks the crew in its file and stops it, so it is tried with no seat up: a thread is then no seat's, and the rest is as above.
func TestCodexThreadSignsRetire(t *testing.T) {
	for _, c := range []struct{ name, role, thread, want string }{
		{"a thread of no seat", "", "thread-child", "codex-thread"},
		{"the plain shell", "", "", "hand"},
		{"a role", "dev2", "thread-child", "dev2"},
	} {
		t.Run(c.name, func(t *testing.T) {
			file := testCrew(t, codexSeats("dev")+"  dev2: {}\n")
			seats := newCodexSeatCrew(t, file, nil)

			_, errOut, err := seats.Zm(t, c.role, c.thread, "crew", "retire")
			require.NoError(t, err, errOut)
			assert.Equal(t, c.want, lastBy(t, file, "crew-changed"), "retire")
		})
	}
}
