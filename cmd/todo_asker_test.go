package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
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
	"github.com/iamnikolie/zmina/internal/task"
)

// askerLine is the line queued for a role that asked, found by its words, with its card; it fails the test when there is none.
func askerLine(t *testing.T, file, role, words string) (string, *shift.Card) {
	t.Helper()

	c, err := crew.Load(file)
	require.NoError(t, err)

	st, err := shift.Read(c.StateDir())
	require.NoError(t, err)

	for _, line := range st.Role(role).Inbox {
		if strings.Contains(line, words) {
			card := cardWith(shift.ReadCards(c.Layout(), role), words)
			require.NotNil(t, card, "the line has its card")

			return line, card
		}
	}

	t.Fatalf("no line for %s with %q in %q", role, words, st.Role(role).Inbox)

	return "", nil
}

// zmUp runs a command of the crew in file with every role up and busy, in a fake tmux and registry, dev on its own channel as
// zmina starts it: the role that asked is up, and a line queued for it stays in its queue.
func zmUp(t *testing.T, file string, args ...string) (string, error) {
	t.Helper()

	withRole(t, file, "dev", func(rs *shift.RoleState) { rs.Up, rs.Inbound = true, true })

	return (&nowRoles{status: "busy"}).zm(t, file, args...)
}

// askerSignals is the dispatcher's waiting signals, one per line.
func askerSignals(t *testing.T, file string) string {
	t.Helper()

	st, err := shift.Read(filepath.Dir(file))
	require.NoError(t, err)

	return strings.Join(bodies(st.Signals), "\n")
}

// When the owner answers in a terminal an ask a role other than the dispatcher made, the role is given the answer, about the ask's task,
// as a line that waits for its ack; the dispatcher's note says it was told. So for an answer, a yes and a park.
func TestOwnersAnswerInATerminalGoesToTheRoleThatAsked(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	_, _, err := zm(t, file, "task", "new", "dev", "ship", "it")
	require.NoError(t, err)

	t.Setenv("ZMINA_ROLE", "dev")

	var ids []string

	for _, q := range []string{"Which region?", "Keep the old name?", "Move the board?"} {
		out, _, err := zm(t, file, "todo", "add", "--task", "T-1", "--option", "the usual", "--option", "other", "--rec", "the usual", "--reason", "it works", q)
		require.NoError(t, err)

		ids = append(ids, strings.TrimSpace(out))
	}

	t.Setenv("ZMINA_ROLE", "")

	out, err := zmUp(t, file, "todo", "answer", ids[0], "us-east")
	require.NoError(t, err)
	assert.Equal(t, ids[0]+" · answer · queued for the dispatcher; told dev\n", out)
	assert.Len(t, inboxOf(t, file, "dev"), 1, "told once")

	line, card := askerLine(t, file, "dev", "Which region?")
	assert.True(t, strings.HasPrefix(line, "[zmina] The owner answered your "+ids[0]+" («Which region?»): «us-east», in a terminal. "+
		"It is recorded in the ledger (zmina log)."), line)
	assert.Equal(t, "T-1", card.Task, "about the ask's task")
	assert.Equal(t, "zmina", card.From)

	c, err := crew.Load(file)
	require.NoError(t, err)
	st, err := shift.Read(c.StateDir())
	require.NoError(t, err)

	acked := false

	for _, a := range st.Acks {
		acked = acked || (a.Role == "dev" && strings.Contains(a.Text, "Which region?"))
	}

	assert.True(t, acked, "it waits for dev's ack, as a send --when-idle line does")
	assert.Contains(t, askerSignals(t, file), ids[0]+" · us-east — Which region?; dev, who asked, is told")

	out, err = zmUp(t, file, "todo", "yes", ids[1])
	require.NoError(t, err)
	assert.Equal(t, ids[1]+" · yes · queued for the dispatcher; told dev\n", out)

	line, _ = askerLine(t, file, "dev", "Keep the old name?")
	assert.Contains(t, line, "): yes, your recommendation «the usual», in a terminal.")

	_, err = zmUp(t, file, "todo", "park", ids[2])
	require.NoError(t, err)

	line, _ = askerLine(t, file, "dev", "Move the board?")
	assert.Contains(t, line, "): parked for later as L-1, in a terminal.")
	assert.Contains(t, askerSignals(t, file), ids[2]+" · later (L-1) — Move the board?; dev, who asked, is told")
}

// The page's answer reaches the role that asked as the terminal's does.
func TestOwnersAnswerOnThePageGoesToTheRoleThatAsked(t *testing.T) {
	uiHome(t)

	file := crewPathOf(t, "ops")

	t.Setenv("ZMINA_ROLE", "dev")
	_, _, err := zm(t, file, "todo", "add", "--option", "A", "--option", "B", "--rec", "B", "pick A or B")
	require.NoError(t, err)
	t.Setenv("ZMINA_ROLE", "")

	srv, a := uiServer(t, true, "")
	n := &nowRoles{status: "busy"}
	a.ShiftSeams = func(s *shift.Shift) { s.Tmux, s.Reg, s.Peer = nowTmux{}, nowReg{n}, nowPeer{n} }
	withRole(t, file, "dev", func(rs *shift.RoleState) { rs.Up, rs.Inbound = true, true })

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/todo", strings.NewReader(`{"crew":"ops","id":"A-1","action":"yes"}`))
	req.Header.Set("X-Zmina", "1")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	line, _ := askerLine(t, file, "dev", "pick A or B")
	assert.Contains(t, line, "The owner answered your A-1 («pick A or B»): yes, your recommendation «B», on the page.")
	assert.Contains(t, askerSignals(t, file), "A-1 · yes: B — pick A or B; dev, who asked, is told")
}

// An answer through a plugin reaches the role that asked as well, and says which plugin it came through.
func TestOwnersAnswerThroughAPluginGoesToTheRoleThatAsked(t *testing.T) {
	file := pluginCrew(t, "  dev: {}\n", "  - name: pager\n")

	_, _, err := zm(t, file, "task", "new", "dev", "name", "it")
	require.NoError(t, err)

	t.Setenv("ZMINA_ROLE", "dev")
	out, _, err := zm(t, file, "todo", "add", "--task", "T-1", "--option", "acme", "--option", "other", "Which name?")
	require.NoError(t, err)
	id := askID(t, out)
	t.Setenv("ZMINA_ROLE", "")

	t.Setenv("ZMINA_PLUGIN", "pager")
	out, err = zmUp(t, file, "todo", "answer", id, "--by", "pager", "--", "acme")
	require.NoError(t, err)
	assert.Equal(t, id+" · answer · queued for the dispatcher; told dev\n", out)

	line, card := askerLine(t, file, "dev", "Which name?")
	assert.Contains(t, line, "The owner answered your "+id+" («Which name?»): «acme», through plugin pager.")
	assert.Equal(t, "T-1", card.Task)
	assert.Contains(t, askerSignals(t, file), id+" · acme — Which name? (answered through plugin pager); dev, who asked, is told")
}

// An ask the dispatcher made, one whose role the crew file no longer has, one the owner made by hand, a decided item, and an ask
// file written before any of this: answered, each behaves as before — the dispatcher's note alone, no line to any role, no error.
// The role that records the owner's answer to its own ask is not told it again; the dispatcher recording it does tell the asker.
func TestOwnersAnswerWithNoOtherAskerIsAsBefore(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	add := func(role string, args ...string) string {
		t.Setenv("ZMINA_ROLE", role)
		defer t.Setenv("ZMINA_ROLE", "")

		out, _, err := zm(t, file, append([]string{"todo", "add"}, args...)...)
		require.NoError(t, err)

		return strings.TrimSpace(out)
	}

	byDispatcher := add("dispatcher", "--option", "yes", "--option", "no", "From the dispatcher?")
	gone := add("", "--from", "ghost", "From a role that is gone?")
	byHand := add("", "From the owner himself?")

	t.Setenv("ZMINA_ROLE", "dev")
	out, _, err := zm(t, file, "todo", "decided", "Kept the flag", "--reason", "links point at it")
	require.NoError(t, err)
	decided := strings.TrimSpace(out)
	t.Setenv("ZMINA_ROLE", "")

	// An ask file of an older zmina: no role, no by, no class.
	c, err := crew.Load(file)
	require.NoError(t, err)

	old := map[string]any{"id": "A-90", "kind": "check", "text": "An old question?", "state": "open",
		"created": time.Now().Add(-time.Hour), "updated": time.Now().Add(-time.Hour)}
	raw, err := json.Marshal(old)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(c.Layout().Asks(), "A-90.json"), raw, 0o600))

	for _, id := range []string{byDispatcher, gone, byHand, "A-90"} {
		out, _, err := zm(t, file, "todo", "answer", id, "fine")
		require.NoError(t, err, id)
		assert.Equal(t, id+" · answer · queued for the dispatcher\n", out, id)
	}

	out, _, err = zm(t, file, "todo", "answer", decided, "undo it")
	require.NoError(t, err)
	assert.Equal(t, decided+" · answer · queued for the dispatcher\n", out, "a redo of a decided item is the dispatcher's to act on")

	sig := askerSignals(t, file)
	assert.NotContains(t, sig, "who asked")
	assert.Contains(t, sig, "A-90 · fine — An old question?")

	st, err := shift.Read(c.StateDir())
	require.NoError(t, err)
	assert.Empty(t, st.Role("dev").Inbox, "no line to any role")
	assert.Empty(t, st.Role("ghost").Inbox)

	// The asker recording the owner's answer in chat has it: no line to itself.
	own := add("dev", "--option", "yes", "--option", "no", "Its own question?")
	t.Setenv("ZMINA_ROLE", "dev")
	_, _, err = zm(t, file, "todo", "answer", own, "yes")
	require.NoError(t, err)

	st, err = shift.Read(c.StateDir())
	require.NoError(t, err)
	assert.Empty(t, st.Role("dev").Inbox)

	// The dispatcher recording it tells the asker: nobody retypes it.
	other := add("dev", "--option", "yes", "--option", "no", "Another question?")
	t.Setenv("ZMINA_ROLE", "dispatcher")
	out, err = zmUp(t, file, "todo", "answer", other, "no")
	require.NoError(t, err)
	assert.Equal(t, other+" · answer · recorded; told dev\n", out)

	line, _ := askerLine(t, file, "dev", "Another question?")
	assert.Contains(t, line, "«no», said in chat and recorded by dispatcher.")
}

// The owner answering an ask whose role is down (never started, or released with its task waiting or parked) does not claim it
// told that role, queues nothing for it and starts no seat when the answer may not start it: reconcile: assign off, or its task
// parked (no work goes on for an answer). The dispatcher's note says the asker is down and to send it the answer, through the beat
// too, and the dispatcher's send starts the seat, which then has the answer once. The task stays as it was.
func TestOwnersAnswerToADownAskerIsTheDispatchersToSend(t *testing.T) {
	for _, tc := range []struct {
		state  task.State
		assign bool
	}{{task.Waiting, false}, {task.Parked, true}} {
		state := tc.state

		t.Run(string(state), func(t *testing.T) {
			file := testCrew(t, "  dev: {}\n")

			_, _, err := zm(t, file, "task", "new", "dev", "pick a region")
			require.NoError(t, err)

			c, err := crew.Load(file)
			require.NoError(t, err)

			tk, err := cli.TaskStore(c).Get("T-1")
			require.NoError(t, err)
			tk.State = state
			require.NoError(t, cli.TaskStore(c).Put(tk))

			// A down seat with work starts for a line once reconcile says so (the dispatcher's send, below); the answer, with the key
			// off or the task parked, does not.
			body, err := os.ReadFile(file)
			require.NoError(t, err)

			assign := "reconcile: {restart: true, assign: true}\n"
			if !tc.assign {
				assign = "reconcile: {restart: true}\n"
			}

			require.NoError(t, os.WriteFile(file, append(body, assign...), 0o600))

			as(t, "dev")
			out, _, err := zm(t, file, "todo", "add", "--task", "T-1", "--blocks", "dev", "--option", "eu", "--option", "us", "Which region?")
			require.NoError(t, err)
			id := strings.TrimSpace(out)
			as(t, "")

			out, _, err = zm(t, file, "todo", "answer", id, "us-east")
			require.NoError(t, err)
			assert.Equal(t, id+" · answer · queued for the dispatcher; dev is down: not told\n", out)

			sig := askerSignals(t, file)
			assert.Contains(t, sig, id+" · us-east — Which region?; dev, who asked, is down: send it the answer")
			assert.NotContains(t, sig, "is told")

			check := func(when string) {
				assert.False(t, isUp(t, file, "dev"), when)
				assert.Empty(t, inboxOf(t, file, "dev"), "nothing queued for the down asker "+when)

				tk, err := cli.TaskStore(c).Get("T-1")
				require.NoError(t, err)
				assert.Equal(t, state, tk.State, "the task stays as it was "+when)

				st, err := shift.Read(c.StateDir())
				require.NoError(t, err)

				for _, a := range st.Acks {
					assert.NotEqual(t, "dev", a.Role, "no line waits for dev's ack "+when)
				}
			}

			check("after the answer")

			_, _, err = zm(t, file, "tick")
			require.NoError(t, err)
			check("after the beat")

			// Whatever of the note the beat typed to the dispatcher says the same.
			typed, _ := os.ReadFile(filepath.Join(filepath.Dir(file), "typed.log"))
			assert.NotContains(t, askerSignals(t, file)+string(typed), "is told")

			if !tc.assign {
				return
			}

			// The dispatcher's send starts the seat, and it has the answer once.
			as(t, "dispatcher")
			out, _, err = zm(t, file, "send", "dev", "--when-idle", "--task", "T-1", "The owner answered A-1: us-east")
			require.NoError(t, err)
			assert.True(t, strings.HasSuffix(out, "; dev is down: started it\n"), out)
			assert.True(t, isUp(t, file, "dev"))

			got := 0

			for _, line := range inboxOf(t, file, "dev") {
				got += strings.Count(line, "us-east")
			}

			assert.Equal(t, 1, got, "the answer once: %q", inboxOf(t, file, "dev"))
		})
	}
}

// With reconcile: assign the owner's answer starts the role that asked, down with its task open or waiting, on that task: it is
// given the answer once and the dispatcher's note says so, nothing for it to send. The owner's own answer and the dispatcher's
// record of it start the seat; another role recording what the owner said does not (seats would start one another).
func TestOwnersAnswerStartsADownAskerOnItsTask(t *testing.T) {
	for _, tc := range []struct {
		name, by string
		state    task.State
		starts   bool
	}{
		{"waiting, in a terminal", "", task.Waiting, true},
		{"open, in a terminal", "", task.Open, true},
		{"recorded by the dispatcher", "dispatcher", task.Waiting, true},
		{"recorded by another role", "qa", task.Waiting, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := testCrew(t, "  dev: {}\n  qa: {}\n")

			_, _, err := zm(t, file, "task", "new", "dev", "pick a region")
			require.NoError(t, err)

			c, err := crew.Load(file)
			require.NoError(t, err)

			tk, err := cli.TaskStore(c).Get("T-1")
			require.NoError(t, err)
			tk.State = tc.state
			require.NoError(t, cli.TaskStore(c).Put(tk))

			body, err := os.ReadFile(file)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(file, append(body, "reconcile: {restart: true, assign: true}\n"...), 0o600))

			as(t, "dev")
			out, _, err := zm(t, file, "todo", "add", "--task", "T-1", "--blocks", "dev", "--option", "eu", "--option", "us", "Which region?")
			require.NoError(t, err)
			id := strings.TrimSpace(out)
			as(t, tc.by)

			out, _, err = zm(t, file, "todo", "answer", id, "us-east")
			require.NoError(t, err)

			if !tc.starts {
				assert.False(t, isUp(t, file, "dev"))
				assert.Empty(t, inboxOf(t, file, "dev"))
				assert.Contains(t, askerSignals(t, file), "dev, who asked, is down: send it the answer")

				return
			}

			assert.True(t, strings.HasSuffix(out, "; dev was down: started it, told\n"), out)
			assert.True(t, isUp(t, file, "dev"), "the asker is up for the answer")

			// The dispatcher has no note of an answer it recorded itself.
			if tc.by == "" {
				sig := askerSignals(t, file)
				assert.Contains(t, sig, "dev, who asked, was down: started on its task and told")
				assert.NotContains(t, sig, "send it the answer")
			}

			got := 0

			for _, line := range inboxOf(t, file, "dev") {
				got += strings.Count(line, "us-east")
			}

			assert.Equal(t, 1, got, "the answer once: %q", inboxOf(t, file, "dev"))
		})
	}
}

// fillSignals fills the dispatcher's waiting signals to their cap: a dispatcher that is not reading them.
func fillSignals(t *testing.T, file string) {
	t.Helper()

	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: file}}
	require.NoError(t, a.WithState(func(s *shift.Shift) error {
		for i := range shift.SignalsMax {
			s.State.Signals = append(s.State.Signals, fmt.Sprintf("dev: note %d", i))
		}

		return nil
	}))
}

// The owner's answer is written before its note: with the dispatcher's queue full, the note still goes, and so does the line for
// the role that asked, up or down; the answer is not lost to a refused note.
func TestOwnersAnswerWhenTheDispatchersQueueIsFull(t *testing.T) {
	t.Run("down", func(t *testing.T) {
		file := testCrew(t, "  dev: {}\n")

		_, _, err := zm(t, file, "task", "new", "dev", "pick a region")
		require.NoError(t, err)

		as(t, "dev")
		out, _, err := zm(t, file, "todo", "add", "--task", "T-1", "--option", "eu", "--option", "us", "Which region?")
		require.NoError(t, err)
		id := strings.TrimSpace(out)
		as(t, "")

		fillSignals(t, file)

		out, _, err = zm(t, file, "todo", "answer", id, "us-east")
		require.NoError(t, err)
		assert.Equal(t, id+" · answer · queued for the dispatcher; dev is down: not told\n", out)
		assert.Contains(t, askerSignals(t, file), id+" · us-east — Which region?; dev, who asked, is down: send it the answer")
	})

	t.Run("up", func(t *testing.T) {
		file := testCrew(t, "  dev: {}\n")

		_, _, err := zm(t, file, "task", "new", "dev", "ship", "it")
		require.NoError(t, err)

		as(t, "dev")
		out, _, err := zm(t, file, "todo", "add", "--task", "T-1", "--option", "eu", "--option", "us", "Which region?")
		require.NoError(t, err)
		id := strings.TrimSpace(out)
		as(t, "")

		fillSignals(t, file)

		out, err = zmUp(t, file, "todo", "answer", id, "us-east")
		require.NoError(t, err)
		assert.Equal(t, id+" · answer · queued for the dispatcher; told dev\n", out)
		assert.Contains(t, askerSignals(t, file), id+" · us-east — Which region?; dev, who asked, is told")

		line, _ := askerLine(t, file, "dev", "Which region?")
		assert.Contains(t, line, "): «us-east», in a terminal.")
	})
}
