package cmd

import (
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/todolist"
)

func TestTodoFlow(t *testing.T) {
	crewFile := testCrew(t, "  dev:\n")

	out, _, err := zm(t, crewFile, "todo", "ls")
	require.NoError(t, err)
	assert.Equal(t, "nothing waits on you\n", out)

	out, _, err = zm(t, crewFile, "todo", "add", "--from", "dispatcher", "--rec", "keep the old name",
		"--reason", "links point at it", "rename", "the", "flag?")
	require.NoError(t, err)
	assert.Equal(t, "A-1\n", out)

	out, _, err = zm(t, crewFile, "todo", "add", "--blocks", "dev", "sign in and publish the test board")
	require.NoError(t, err)
	assert.Equal(t, "A-2\n", out)

	_, _, err = zm(t, crewFile, "task", "new", "dev", "ship", "it")
	require.NoError(t, err)
	_, _, err = zm(t, crewFile, "task", "set", "T-1", "waiting", "--note", "which region?")
	require.NoError(t, err)

	out, _, err = zm(t, crewFile, "todo", "ls", "--json")
	require.NoError(t, err)

	var got struct {
		Items []todolist.Item `json:"items"`
	}

	require.NoError(t, json.Unmarshal([]byte(out), &got))
	require.Len(t, got.Items, 3)
	assert.Equal(t, []string{"A-2", "A-1", "T-1"}, []string{got.Items[0].ID, got.Items[1].ID, got.Items[2].ID},
		"blocking first, oldest first inside a group")
	assert.Equal(t, "check", got.Items[0].Kind)
	assert.Equal(t, "decision", got.Items[1].Kind)
	assert.Equal(t, "waiting", got.Items[2].Kind)
	assert.Equal(t, "which region?", got.Items[2].Note)
	assert.Empty(t, got.Items[2].Blocks, "a waiting task whose role is down holds nothing up")

	_, _, err = zm(t, crewFile, "todo", "yes", "A-2")
	require.ErrorContains(t, err, "no recommendation", "a check has nothing to say yes to")

	out, _, err = zm(t, crewFile, "todo", "yes", "1")
	require.NoError(t, err)
	assert.Equal(t, "A-1 · yes · queued for the dispatcher\n", out)

	_, _, err = zm(t, crewFile, "todo", "yes", "A-1")
	require.ErrorContains(t, err, "already yes")

	_, _, err = zm(t, crewFile, "todo", "answer", "T-1", "eu-west")
	require.NoError(t, err)

	_, _, err = zm(t, crewFile, "todo", "done", "T-1")
	require.ErrorContains(t, err, "answer, park or ignore it")

	out, _, err = zm(t, crewFile, "todo", "park", "A-2")
	require.NoError(t, err)
	assert.Contains(t, out, "A-2 · park")

	out, _, err = zm(t, crewFile, "later", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "sign in and publish the test board · from A-2")

	out, _, err = zm(t, crewFile, "queue", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "hand: A-1 · yes: keep the old name — rename the flag?")
	assert.Contains(t, out, "hand: T-1 · eu-west")
	assert.Contains(t, out, "hand: A-2 · later (L-1)")

	out, _, err = zm(t, crewFile, "todo", "ls")
	require.NoError(t, err)
	assert.NotContains(t, out, "T-1", "answered: it waits on the dispatcher now")
	assert.NotContains(t, out, "A-")
	assert.Contains(t, out, "later: 1 parked")

	_, _, err = zm(t, crewFile, "task", "set", "T-1", "--note", "eu-west is full: us-east?")
	require.NoError(t, err)

	out, _, err = zm(t, crewFile, "todo", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "T-1", "a new turn on the task asks again")
}

func TestWaitingTaskBlocksOnlyAnIdleRole(t *testing.T) {
	crewFile := testCrew(t, "  dev:\n")

	_, _, err := zm(t, crewFile, "task", "new", "dev", "ship", "it")
	require.NoError(t, err)
	_, _, err = zm(t, crewFile, "task", "set", "T-1", "waiting")
	require.NoError(t, err)

	c, err := crew.Load(crewFile)
	require.NoError(t, err)

	for _, tc := range []struct {
		view   shift.View
		blocks string
	}{
		{shift.View{Role: "dev", State: shift.PresenceUp, Status: "idle"}, "dev"},
		{shift.View{Role: "dev", State: shift.PresenceUp, Status: "busy"}, ""},
		{shift.View{Role: "dev", State: shift.PresenceDown}, ""},
	} {
		items, _ := todolist.Todo(c, time.Now(), []shift.View{tc.view})
		require.Len(t, items, 1)
		assert.Equal(t, tc.blocks, items[0].Blocks, "%s %s", tc.view.State, tc.view.Status)
	}
}

func TestAskAboutAWaitingTaskFoldsIntoIt(t *testing.T) {
	crewFile := testCrew(t, "  dev:\n")

	_, _, err := zm(t, crewFile, "task", "new", "dev", "ship", "it")
	require.NoError(t, err)
	_, _, err = zm(t, crewFile, "task", "set", "T-1", "waiting", "--note", "built, deployed to staging")
	require.NoError(t, err)
	_, _, err = zm(t, crewFile, "todo", "add", "--task", "t-1", "--rec", "eu-west", "which region for prod?")
	require.NoError(t, err)

	c, err := crew.Load(crewFile)
	require.NoError(t, err)

	items, _ := todolist.Todo(c, time.Now(), []shift.View{{Role: "dev", State: shift.PresenceUp, Status: "idle"}})
	require.Len(t, items, 1, "one item for the task, not two")
	assert.Equal(t, "A-1", items[0].ID, "the ask answers: yes takes its recommendation")
	assert.Equal(t, "T-1", items[0].Task)
	assert.Equal(t, "which region for prod?", items[0].Text)
	assert.Equal(t, "eu-west", items[0].Rec)
	assert.Equal(t, "built, deployed to staging", items[0].Note)
	assert.Equal(t, "dev", items[0].Blocks, "the task's role is held up by it")
}

func TestTaskTitleProjectURL(t *testing.T) {
	crewFile := testCrew(t, "  dev:\n")

	_, _, err := zm(t, crewFile, "task", "new", "dev", "--title", "Landing — rework", "--project", "kreida",
		"--url", "https://example.com", "rework", "the", "landing", "for", "clients")
	require.NoError(t, err)

	out, _, err := zm(t, crewFile, "task", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "kreida")
	assert.Contains(t, out, "Landing — rework")

	_, _, err = zm(t, crewFile, "task", "set", "T-1", "--title", "-", "--url", "https://example.com/v2")
	require.NoError(t, err)

	out, _, err = zm(t, crewFile, "task", "show", "1")
	require.NoError(t, err)
	assert.NotContains(t, out, "title:", "cleared")
	assert.Contains(t, out, "url: https://example.com/v2")
	assert.Contains(t, out, "project: kreida")
	assert.Contains(t, out, "title cleared, url: https://example.com/v2", "the log says what changed")
}

func TestTodoEditAndIgnore(t *testing.T) {
	crewFile := testCrew(t, "  dev:\n")

	_, _, err := zm(t, crewFile, "todo", "add", "--rec", "B", "a very long question about A or B and everything else")
	require.NoError(t, err)

	out, _, err := zm(t, crewFile, "todo", "edit", "A-1", "--title", "A or B?", "--rec", "-")
	require.NoError(t, err)
	assert.Equal(t, "A-1 · title, rec cleared\n", out)

	out, _, err = zm(t, crewFile, "todo", "ls", "--json")
	require.NoError(t, err)
	assert.Contains(t, out, `"title": "A or B?"`)
	assert.Contains(t, out, `"kind": "check"`, "no recommendation: a check")

	_, _, err = zm(t, crewFile, "todo", "edit", "A-1", "--text", "-")
	require.ErrorContains(t, err, "keeps its text")

	_, _, err = zm(t, crewFile, "todo", "ignore", "A-1")
	require.NoError(t, err)

	_, _, err = zm(t, crewFile, "task", "new", "dev", "ship")
	require.NoError(t, err)
	_, _, err = zm(t, crewFile, "task", "set", "T-1", "waiting")
	require.NoError(t, err)
	_, _, err = zm(t, crewFile, "todo", "ignore", "T-1")
	require.NoError(t, err)

	out, _, err = zm(t, crewFile, "todo", "ls")
	require.NoError(t, err)
	assert.Equal(t, "nothing waits on you\n", out, "ignored, and no parked entry")

	out, _, err = zm(t, crewFile, "task", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "waiting", "the task itself stays as it is")

	out, _, err = zm(t, crewFile, "queue", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "hand: A-1 · ignored")
	assert.Contains(t, out, "hand: T-1 · ignored")
}

// A role that records the owner's answer from chat says so in the note the dispatcher gets.
func TestTodoAnswerRecordedByARoleSaysSo(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	out, _, err := zm(t, file, "todo", "add", "Ship it?", "--rec", "yes", "--reason", "green")
	require.NoError(t, err)
	id := strings.TrimSpace(out)

	t.Setenv("ZMINA_ROLE", "dev")
	_, _, err = zm(t, file, "todo", "yes", id)
	require.NoError(t, err)

	st, err := shift.Read(filepath.Dir(file))
	require.NoError(t, err)
	assert.Contains(t, strings.Join(bodies(st.Signals), "\n"), id+" · yes: yes — Ship it? (the owner's answer in chat, recorded by dev)")
}

// The dispatcher recording the owner's answer gets no note of its own back; the log and a waiting task's mark stay.
func TestTodoAnswerByTheDispatcherIsNotEchoed(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	out, _, err := zm(t, file, "todo", "add", "Ship it?", "--rec", "yes", "--reason", "green")
	require.NoError(t, err)
	id := strings.TrimSpace(out)

	t.Setenv("ZMINA_ROLE", "dispatcher")
	out, _, err = zm(t, file, "todo", "answer", id, "ship it")
	require.NoError(t, err)
	assert.Equal(t, id+" · answer · recorded\n", out)

	st, err := shift.Read(filepath.Dir(file))
	require.NoError(t, err)
	assert.NotContains(t, strings.Join(bodies(st.Signals), "\n"), id+" · ship it", "nothing queued for itself")

	out, _, err = zm(t, file, "log", "--full")
	require.NoError(t, err)
	assert.Contains(t, out, "answered")
	assert.Contains(t, out, id+" · ship it — Ship it? (the owner's answer in chat, recorded by dispatcher)")

	t.Setenv("ZMINA_ROLE", "")
	out, _, err = zm(t, file, "todo", "add", "Tag it?")
	require.NoError(t, err)
	id2 := strings.TrimSpace(out)

	out, _, err = zm(t, file, "todo", "answer", id2, "later")
	require.NoError(t, err)
	assert.Equal(t, id2+" · answer · queued for the dispatcher\n", out, "by hand: the dispatcher hears it")

	st, err = shift.Read(filepath.Dir(file))
	require.NoError(t, err)
	assert.Contains(t, strings.Join(bodies(st.Signals), "\n"), id2+" · later — Tag it?")
}

// A task that waits on a name the crew file gives the owner waits on the owner: it is on his todo, as a task
// waiting on nobody by name is; one waiting on anybody else is not.
func TestTodoHasTasksWaitingOnTheOwnerByName(t *testing.T) {
	crewFile := testCrew(t, "  dev:\nowner: [alex, '@Sam']\n")

	for i, on := range []string{"Alex", "sam", "pat"} {
		_, _, err := zm(t, crewFile, "task", "new", "dev", "--title", "work "+on, "x")
		require.NoError(t, err)

		_, _, err = zm(t, crewFile, "task", "set", "T-"+strconv.Itoa(i+1), "waiting", "--on", on, "--note", "a question")
		require.NoError(t, err)
	}

	out, _, err := zm(t, crewFile, "todo", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "T-1")
	assert.Contains(t, out, "T-2")
	assert.NotContains(t, out, "T-3", "pat is somebody else")

	// The task still says whose name it carries.
	out, _, err = zm(t, crewFile, "task", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "waiting on Alex")

	// He answers it as any waiting task.
	_, _, err = zm(t, crewFile, "todo", "answer", "T-1", "go")
	require.NoError(t, err)

	out, _, err = zm(t, crewFile, "todo", "ls")
	require.NoError(t, err)
	assert.NotContains(t, out, "T-1")
}

// An owner's name that is a role would hide that role's waits; the crew does not load.
func TestOwnerNameThatIsARoleIsRefused(t *testing.T) {
	crewFile := testCrew(t, "  dev:\nowner: [dev]\n")

	_, _, err := zm(t, crewFile, "todo", "ls")
	require.ErrorContains(t, err, `owner: "dev" is a role of this crew`)
}

// A done task closed as done again, with nothing new to say, is said to be done already: no second closure in the
// log and no second line for the dispatcher. With a note it is a change, as before.
func TestTaskDoneAgainChangesNothing(t *testing.T) {
	crewFile := testCrew(t, "  dev:\n")

	_, _, err := zm(t, crewFile, "task", "new", "dev", "ship it")
	require.NoError(t, err)
	_, _, err = zm(t, crewFile, "task", "done", "T-1", "--force")
	require.NoError(t, err)

	before, _, err := zm(t, crewFile, "log", "--json")
	require.NoError(t, err)

	for _, force := range [][]string{nil, {"--force"}} {
		out, _, err := zm(t, crewFile, append([]string{"task", "done", "T-1"}, force...)...)
		require.NoError(t, err)
		assert.Contains(t, out, "T-1 · dev · done already")
		assert.Contains(t, out, "not closed again")
	}

	after, _, err := zm(t, crewFile, "log", "--json")
	require.NoError(t, err)
	assert.Equal(t, before, after, "nothing was logged")

	out, _, err := zm(t, crewFile, "task", "done", "T-1", "--force", "--note", "merged")
	require.NoError(t, err)
	assert.Equal(t, "T-1 · dev · done\n", out)
}

// The list puts what holds a role up first, then what is about security, then the overdue, then the rest; by kind inside
// each group (a decision, a task waiting on the owner, a check), then oldest first.
func TestTodoSortsByWhatBlocksThenSecurityThenKind(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	c := mustCrew(t, file)
	store := cli.AskStore(c)
	now := time.Now()

	add := func(a asks.Ask, age time.Duration) string {
		got, err := store.Add(a, now.Add(-age))
		require.NoError(t, err)

		return got.ID
	}

	oldCheck := add(asks.Ask{Kind: asks.Check, Text: "sign in"}, 3*time.Hour)
	decision := add(asks.Ask{Kind: asks.Decision, Text: "which db", Rec: "pg"}, time.Hour)
	secret := add(asks.Ask{Kind: asks.Check, Text: "rotate the key", Security: true}, time.Minute)
	lateCheck := add(asks.Ask{Kind: asks.Check, Text: "publish"}, 40*time.Hour)
	lateDecision := add(asks.Ask{Kind: asks.Decision, Text: "drop the table", Rec: "no"}, 30*time.Hour)
	blocks := add(asks.Ask{Kind: asks.Check, Text: "log in", Blocks: "dev"}, time.Minute)

	items, _ := todolist.Todo(c, now, nil)
	assert.Equal(t, []string{blocks, secret, lateDecision, lateCheck, decision, oldCheck}, ids(items))

	out, _, err := zm(t, file, "todo", "add", "the token is in a log", "--security")
	require.NoError(t, err)

	a, err := store.Get(strings.TrimSpace(out))
	require.NoError(t, err)
	assert.True(t, a.Security)

	out, _, err = zm(t, file, "todo", "ls", "--json")
	require.NoError(t, err)
	assert.Contains(t, out, `"security": true`)
}
