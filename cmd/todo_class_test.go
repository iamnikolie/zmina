package cmd

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

// todo add --decide makes a decide: it is listed after what blocks, with a mark after its kind, says so in JSON and
// never lapses; todo edit --decide=false makes it a look, which says when it lapses. A question about security is a
// decide whatever it says.
func TestTodoDecideIsListedFirstAndMarked(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	c := mustCrew(t, file)
	store := askStore(c)

	look, _, err := zm(t, file, "todo", "add", "pick a colour", "--rec", "blue")
	require.NoError(t, err)
	decide, _, err := zm(t, file, "todo", "add", "drop the old database", "--rec", "yes", "--decide")
	require.NoError(t, err)
	look, decide = strings.TrimSpace(look), strings.TrimSpace(decide)

	a, err := store.Get(decide)
	require.NoError(t, err)
	assert.Equal(t, asks.Decide, a.Class)
	assert.True(t, a.Decides())

	items, _ := todo(c, time.Now(), nil)
	assert.Equal(t, []string{decide, look}, ids(items), "the decide first")
	assert.True(t, items[0].Decide)
	assert.True(t, items[0].Lapses.IsZero(), "a decide never lapses")
	assert.WithinDuration(t, items[1].Created.Add(7*24*time.Hour), items[1].Lapses, time.Second, "a look lapses in a week")

	out, _, err := zm(t, file, "todo", "ls")
	require.NoError(t, err)
	assert.Regexp(t, `(?m)^`+decide+`\s+decision!\s`, out)
	assert.Regexp(t, `(?m)^`+look+`\s+decision\s`, out)

	out, _, err = zm(t, file, "todo", "edit", decide, "--decide=false")
	require.NoError(t, err)
	assert.Contains(t, out, "class look")

	a, err = store.Get(decide)
	require.NoError(t, err)
	assert.Equal(t, asks.Look, a.Class)

	_, _, err = zm(t, file, "todo", "edit", look, "--decide")
	require.NoError(t, err)

	out, _, err = zm(t, file, "todo", "ls", "--json")
	require.NoError(t, err)
	assert.Contains(t, out, `"decide": true`)
	assert.Contains(t, out, `"lapses": "`)

	assert.True(t, asks.Ask{Security: true}.Decides(), "security decides")
}

// A look left unanswered past the crew's ask_shelf lapses on the beat: a decision takes its recommendation, a check is
// set aside; the dispatcher hears each from zmina, and a waiting task the decision was about is answered. A decide, a
// reminder that rang and a younger look stay; ask_shelf: off lapses nothing.
func TestALookLapsesAfterTheShelf(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	withTop(t, file, "ask_shelf: 3d\n")
	c := mustCrew(t, file)
	store := askStore(c)
	now := time.Now()
	old := now.Add(-4 * 24 * time.Hour)

	tk, err := taskStore(c).Add(task.Task{Role: "dev", Asked: "ship it", State: task.Waiting}, old)
	require.NoError(t, err)

	add := func(a asks.Ask, at time.Time) string {
		got, err := store.Add(a, at)
		require.NoError(t, err)

		return got.ID
	}

	decision := add(asks.Ask{Kind: asks.Decision, Text: "which db", Rec: "pg", Role: "dev", Task: tk.ID}, old)
	check := add(asks.Ask{Kind: asks.Check, Text: "sign in on the box", Role: "dev"}, old)
	decide := add(asks.Ask{Kind: asks.Decision, Text: "drop the table", Rec: "no", Class: asks.Decide}, old)
	secret := add(asks.Ask{Kind: asks.Check, Text: "rotate the key", Security: true}, old)
	reminder := add(asks.Ask{Kind: asks.Check, Text: "renew the domain", By: "alarm"}, old)
	young := add(asks.Ask{Kind: asks.Check, Text: "publish"}, now.Add(-time.Hour))

	a := &app{out: io.Discard, err: io.Discard, crew: file}
	a.todoBeat(now)

	got, err := store.Get(decision)
	require.NoError(t, err)
	assert.Equal(t, asks.Yes, got.State)
	assert.Equal(t, "lapsed after 3d unanswered: the recommendation is taken", got.Answer)

	got, err = store.Get(check)
	require.NoError(t, err)
	assert.Equal(t, asks.Ignored, got.State)
	assert.Equal(t, "lapsed after 3d unanswered", got.Answer)

	for _, id := range []string{decide, secret, reminder, young} {
		got, err := store.Get(id)
		require.NoError(t, err)
		assert.True(t, got.Open(), id)
	}

	tk, err = taskStore(c).Get(tk.ID)
	require.NoError(t, err)
	assert.False(t, tk.Answered.IsZero(), "the waiting task is answered")

	notes := strings.Join(signalsOf(t, c), "\n")
	assert.Contains(t, notes, decision+" · lapsed after 3d, recommendation taken: pg — which db")
	assert.Contains(t, notes, check+" · lapsed after 3d unanswered — sign in on the box")

	out, _, err := zm(t, file, "log", "--full")
	require.NoError(t, err)
	assert.Contains(t, out, "lapsed")

	// Off: nothing lapses.
	raw, err := os.ReadFile(file)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file, []byte(strings.Replace(string(raw), "ask_shelf: 3d\n", "ask_shelf: off\n", 1)), 0o600))
	c = mustCrew(t, file)
	assert.Zero(t, c.AskShelfD())
	items, _ := todo(c, now, nil)

	for _, it := range items {
		assert.True(t, it.Lapses.IsZero(), it.ID)
	}
}

// signalsOf are the dispatcher's queued notes and signals, as their text.
func signalsOf(t *testing.T, c interface{ StateDir() string }) []string {
	t.Helper()

	st, err := shift.Read(c.StateDir())
	require.NoError(t, err)

	out := append([]string{}, st.Notes...)
	out = append(out, st.Signals...)

	return out
}
