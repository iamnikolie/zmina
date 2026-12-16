package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/shift"
)

// askIn is ask id of the crew file, as its store has it.
func askIn(t *testing.T, file, id string) asks.Ask {
	t.Helper()

	a, err := cli.AskStore(mustCrew(t, file)).Get(id)
	require.NoError(t, err)

	return a
}

// seatCrewOfNode is crew seat of this node (~/.zmina/seat): dev on the shared Codex daemon, up on thread-1, and plugin pager.
func seatCrewOfNode(t *testing.T) (string, *codexSeatCrew) {
	t.Helper()

	dir := filepath.Join(os.Getenv("HOME"), ".zmina", "seat")
	require.NoError(t, os.MkdirAll(dir, 0o700))

	file := filepath.Join(dir, "crew.yaml")
	require.NoError(t, os.WriteFile(file, fmt.Appendf(nil, "name: seat%d\nnamespace: %s\ndir: %s\nroles:\n  dispatcher:\n%s"+
		"plugins:\n  - name: pager\n    run: [/bin/true]\n", os.Getpid(), filepath.Join(dir, "ns"), dir, codexSeats("dev")), 0o600))

	return file, newCodexSeatCrew(t, file, map[string]string{"dev": "thread-1"})
}

// A tool of a shared Codex seat of one crew that points --crew at a crew with no shared seat is no owner there: its answer is recorded as
// codex-thread's, with the note a role's recording gets, and its yes or done on a decided item is no review. Its live thread and a child
// of it alike; and an explicit --from hand from it is refused. The plain terminal stays the owner's own answer.
func TestTodoAnswerOverAnotherCrewFromASharedSeatIsNotTheOwners(t *testing.T) {
	seatFile := testCrew(t, codexSeats("dev"))
	seats := newCodexSeatCrew(t, seatFile, map[string]string{"dev": "thread-1"})

	plain := testCrew(t, "  web: {}\n")
	link := filepath.Join(os.Getenv("HOME"), ".zmina", "seat")
	require.NoError(t, os.MkdirAll(filepath.Dir(link), 0o700))
	require.NoError(t, os.Symlink(filepath.Dir(seatFile), link))

	add := func(args ...string) string {
		out, errOut, err := seats.zm(t, "web", "", append([]string{"--crew", plain, "todo"}, args...)...)
		require.NoError(t, err, errOut)

		return strings.TrimSpace(out)
	}

	for _, thread := range []string{"thread-1", "thread-child"} {
		ask := add("add", "Ship it?", "--option", "yes", "--option", "no", "--rec", "yes", "--reason", "green")
		dec := add("decided", "First call", "--reason", "cheap")

		out, _, err := seats.zm(t, "", thread, "--crew", plain, "todo", "answer", ask, "ship", "it")
		require.NoError(t, err, thread)
		assert.True(t, strings.HasPrefix(out, ask+" · answer · queued for the dispatcher"), "%s: %s", thread, out)
		assert.True(t, strings.HasPrefix(askIn(t, plain, ask).ClosedBy, "role "+shift.ActorCodexThread), "%s: %s", thread, askIn(t, plain, ask).ClosedBy)

		out, _, err = seats.zm(t, "", thread, "--crew", plain, "todo", "done", dec)
		require.NoError(t, err, thread)
		assert.NotContains(t, out, "reviewed", "%s: a decided item a seat closes is no review", thread)
		assert.True(t, strings.HasPrefix(askIn(t, plain, dec).ClosedBy, "role "+shift.ActorCodexThread), "%s: %s", thread, askIn(t, plain, dec).ClosedBy)

		st, err := shift.Read(filepath.Dir(plain))
		require.NoError(t, err)

		notes := strings.Join(bodies(st.Signals), "\n")
		assert.Contains(t, notes, ask+" · ship it — Ship it? (the owner's answer in chat, recorded by "+shift.ActorCodexThread+")", thread)
		assert.Contains(t, notes, dec+" · done — decided: First call (the owner's answer in chat, recorded by "+shift.ActorCodexThread+")", thread)

		for _, from := range []string{"hand", "ui"} {
			open := add("add", "Tag it?", "--option", "yes", "--option", "no")

			_, _, err = seats.zm(t, "", thread, "--crew", plain, "todo", "answer", open, "--from", from, "tag")
			require.Error(t, err, "%s --from %s", thread, from)
			assert.Contains(t, err.Error(), "is the owner's", "%s --from %s", thread, from)
			assert.True(t, askIn(t, plain, open).Open(), "%s --from %s", thread, from)
		}

		// A role's name it gives itself keeps the role, and still says the answer was recorded for the owner, in the note and the log.
		for _, from := range []string{"dev", shift.ActorCodexThread} {
			open := add("add", "Tag it?", "--option", "yes", "--option", "no")

			_, errOut, err := seats.zm(t, "", thread, "--crew", plain, "todo", "answer", open, "--from", from, "tag", "it")
			require.NoError(t, err, "%s --from %s", thread, from)
			assert.Contains(t, errOut, "acts as "+shift.ActorCodexThread+", not as the owner", "%s --from %s", thread, from)
			assert.True(t, strings.HasPrefix(askIn(t, plain, open).ClosedBy, "role "+from), "%s --from %s: %s", thread, from,
				askIn(t, plain, open).ClosedBy)

			st, err := shift.Read(filepath.Dir(plain))
			require.NoError(t, err)

			recorded := open + " · tag it — Tag it? (the owner's answer in chat, recorded by " + from + ")"
			assert.Contains(t, strings.Join(bodies(st.Signals), "\n"), recorded, "%s --from %s", thread, from)

			log, _, err := seats.zm(t, "", "", "--crew", plain, "log", "--full")
			require.NoError(t, err)
			assert.Contains(t, log, recorded, "%s --from %s", thread, from)
		}
	}

	// The owner, from a plain terminal: his own answer, and his done on a decided item is his review.
	ask := add("add", "Ship it?", "--option", "yes", "--option", "no", "--rec", "yes", "--reason", "green")
	dec := add("decided", "First call", "--reason", "cheap")

	_, _, err := seats.zm(t, "", "", "--crew", plain, "todo", "answer", ask, "ship")
	require.NoError(t, err)
	assert.Equal(t, "owner", askIn(t, plain, ask).ClosedBy)

	out, _, err := seats.zm(t, "", "", "--crew", plain, "todo", "done", dec)
	require.NoError(t, err)
	assert.Contains(t, out, "reviewed, nothing queued")
}

// A plugin's yes to a crew push is the owner's: a tool of a shared Codex seat of another crew of the node that sets ZMINA_PLUGIN itself
// and says --by and the sum is refused, its live thread or a child of it, and nothing is pushed. The real plugin's run, which carries no
// thread, still pushes.
func TestActionYesFromASharedSeatOfAnotherCrewIsRefused(t *testing.T) {
	w := newActionWorld(t)
	id, act := w.ask()
	puts := len(w.puts)

	seatCrewOfNode(t)

	for _, thread := range []string{"thread-1", "thread-child"} {
		t.Setenv("CODEX_THREAD_ID", thread)

		_, _, err := w.yes("telegram", act.Sum, id)
		require.Error(t, err, thread)
		assert.Contains(t, err.Error(), "is the owner's", thread)
		assert.Len(t, w.puts, puts, "%s: nothing sent", thread)
		assert.True(t, w.askOf(id).Open(), thread)
	}

	t.Setenv("CODEX_THREAD_ID", "")

	_, errOut, err := w.yes("telegram", act.Sum, id)
	require.NoError(t, err, errOut)
	assert.Greater(t, len(w.puts), puts, "the plugin's own run pushes")
}

// --from hand and --from ui say the owner answers: a role that says so is refused, and a Codex session that cannot be told from a seat's
// (in its own crew with a shared seat) is refused that and a plugin's voice alike. A role recording the owner's words keeps its own name.
func TestTodoAnswerAsTheOwnerIsTheOwnersHandOnly(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	add := func(args ...string) string {
		t.Setenv("ZMINA_ROLE", "dev")

		out, errOut, err := zm(t, file, append([]string{"todo"}, args...)...)
		require.NoError(t, err, errOut)

		return strings.TrimSpace(out)
	}

	for _, from := range []string{"hand", "ui"} {
		ask := add("add", "Ship it?", "--option", "yes", "--option", "no", "--rec", "yes", "--reason", "green")
		dec := add("decided", "First call", "--reason", "cheap")

		t.Setenv("ZMINA_ROLE", "dev")

		_, _, err := zm(t, file, "todo", "answer", ask, "--from", from, "ship")
		require.Error(t, err, from)
		assert.Contains(t, err.Error(), "a role (dev)", from)
		assert.True(t, askIn(t, file, ask).Open(), from)

		_, _, err = zm(t, file, "todo", "done", dec, "--from", from)
		require.Error(t, err, from)
		assert.True(t, askIn(t, file, dec).Open(), from)

		// Its own name: recorded by dev, and a decided item it closes is no review.
		out, _, err := zm(t, file, "todo", "done", dec)
		require.NoError(t, err)
		assert.NotContains(t, out, "reviewed")
		assert.Equal(t, "role dev", askIn(t, file, dec).ClosedBy)

		// The owner at a plain terminal may say either.
		t.Setenv("ZMINA_ROLE", "")

		_, _, err = zm(t, file, "todo", "answer", ask, "--from", from, "ship")
		require.NoError(t, err, from)
		assert.Equal(t, "owner", askIn(t, file, ask).ClosedBy, from)
	}

	// A Codex session in a crew with a shared seat acts as codex-thread: neither --from hand nor a plugin's voice makes it the owner.
	seatFile, seats := seatCrewOfNode(t)

	out, errOut, err := seats.zm(t, "dev", "", "--crew", seatFile, "todo", "add", "--option", "acme", "--option", "other", "Which name?")
	require.NoError(t, err, errOut)
	ask := strings.TrimSpace(out)

	_, _, err = seats.zm(t, "", "thread-child", "--crew", seatFile, "todo", "answer", ask, "--from", "hand", "acme")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "is the owner's")

	t.Setenv("ZMINA_PLUGIN", "pager")

	_, _, err = seats.zm(t, "", "thread-child", "--crew", seatFile, "todo", "answer", ask, "--by", "pager", "acme")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "is the owner's")
	assert.True(t, askIn(t, seatFile, ask).Open())

	// The plugin's own run, with no thread, answers in the owner's voice.
	_, _, err = seats.zm(t, "", "", "--crew", seatFile, "todo", "answer", ask, "--by", "pager", "acme")
	require.NoError(t, err)
	assert.Equal(t, "plugin pager", askIn(t, seatFile, ask).ClosedBy)
}
