package cmd

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/task"
)

// tornFile cuts a ledger file in half, as a write seen mid-way or a damaged disk leaves it: it no longer loads.
func tornFile(t *testing.T, path string) {
	t.Helper()

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, raw[:len(raw)/2], 0o600))
}

// ledgerFactOf is the accept verdict's ledger fact on the ask.
func ledgerFactOf(t *testing.T, a asks.Ask) asks.Fact {
	t.Helper()

	require.NotNil(t, a.Rule)

	i := slices.IndexFunc(a.Rule.Facts, func(x asks.Fact) bool { return x.Name == "ledger" })
	require.GreaterOrEqual(t, i, 0, "facts: %+v", a.Rule.Facts)

	return a.Rule.Facts[i]
}

// The task form never says yes from part of the ledger: a later round's review that rejects the same head, its file damaged, leaves
// the earlier accept as the last review the ledger shows; the rule says owner naming the file, and no gate runs.
func TestAcceptTaskFormPartialLedger(t *testing.T) {
	file := ruleCrew(t, "shadow", task.VerdictAccept)

	store := cli.TaskStore(mustCrew(t, file))
	first, err := store.Get("T-2")
	require.NoError(t, err)

	_, err = store.Add(task.Task{ID: "T-3", Role: "designer", Asked: "review T-1 again", State: task.Done,
		Closed: &task.Closure{By: "designer", At: time.Now(), State: task.Done},
		Review: &task.Review{Of: "T-1", Round: 2, Verdict: task.VerdictReject, Head: first.Review.Head}}, time.Now())
	require.NoError(t, err)

	tornFile(t, filepath.Join(store.Dir, "T-3.json"))

	_, _, err = zm(t, file, "todo", "add", "--rule", "accept", "--task", "T-1", "--from", "dev")
	require.NoError(t, err)

	env := &testLoopEnv{}
	rulesPassWith(t, file, env)

	a := ruleAskOf(t, file, "A-1")
	require.True(t, a.Rule.Gathered())
	assert.Equal(t, asks.AnswerOwner, a.Rule.Answer)

	f := ledgerFactOf(t, a)
	assert.False(t, f.Held)
	assert.Equal(t, "not read: task T-3.json", f.Got)
	assert.Empty(t, env.checked, "no gate run on part of the ledger")
}

// A decided item of the author still open on the task, its file damaged, is not read as none: the rule says owner naming it.
func TestAcceptTaskFormUnreadableDecided(t *testing.T) {
	file := ruleCrew(t, "shadow", task.VerdictAccept)

	_, _, err := zm(t, file, "todo", "decided", "kept the old flag name", "--reason", "it is read", "--task", "T-1", "--from", "dev")
	require.NoError(t, err)

	tornFile(t, filepath.Join(cli.AskStore(mustCrew(t, file)).Dir, "A-1.json"))

	_, _, err = zm(t, file, "todo", "add", "--rule", "accept", "--task", "T-1", "--from", "dev")
	require.NoError(t, err)

	rulesPassFake(t, file)

	a := ruleAskOf(t, file, "A-2")
	require.True(t, a.Rule.Gathered())
	assert.Equal(t, asks.AnswerOwner, a.Rule.Answer)

	f := ledgerFactOf(t, a)
	assert.False(t, f.Held)
	assert.Equal(t, "not read: ask A-1", f.Got)
}

// On, a task file damaged between the gather and the take: the take reads the ledger again under the lock, finds it in part and
// takes nothing; main stays where it was and the ask waits for its answer.
func TestRuleAcceptOnLedgerDamagedBeforeTake(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "")

	file := ruleCrew(t, "shadow", task.VerdictAccept)

	_, _, err := zm(t, file, "rules", "set", "accept", "on")
	require.NoError(t, err)

	_, err = cli.TaskStore(mustCrew(t, file)).Add(task.Task{ID: "T-3", Role: "designer", Asked: "something else", State: task.Open},
		time.Now())
	require.NoError(t, err)

	_, _, err = zm(t, file, "todo", "add", "--rule", "accept", "--task", "T-1", "--from", "dev")
	require.NoError(t, err)

	before := mainOf(t, file)
	other := filepath.Join(cli.TaskStore(mustCrew(t, file)).Dir, "T-3.json")

	// The gate's done_check runs after the gather read the ledger whole and before the take reads it again.
	rulesPassWith(t, file, &testLoopEnv{onCheck: func() { tornFile(t, other) }})

	a := ruleAskOf(t, file, "A-1")
	require.True(t, a.Rule.Gathered())
	assert.Equal(t, asks.AnswerYes, a.Rule.Answer, "the gather read the ledger whole: facts %+v", a.Rule.Facts)
	assert.True(t, a.Open(), "nothing taken: it waits for its answer")
	assert.Equal(t, before, mainOf(t, file), "main unmoved")

	events := loopEvents(t, file)
	assert.Contains(t, events, "rule-not-taken")
	assert.Contains(t, events, "the ledger does not all read")
	assert.NotContains(t, events, "loop-merged")
	assert.Equal(t, 1, askCount(t, file), "no decided item")
}

// A role change of a task whose file does not read is refused with the read error: the file may hold a landing.
func TestTaskSetRoleUnreadableTask(t *testing.T) {
	file := ruleCrew(t, "", "")

	path := filepath.Join(cli.TaskStore(mustCrew(t, file)).Dir, "T-1.json")
	tornFile(t, path)

	torn, err := os.ReadFile(path)
	require.NoError(t, err)

	_, _, err = zm(t, file, "task", "set", "T-1", "--role", "designer")
	require.Error(t, err)

	_, want := cli.TaskStore(mustCrew(t, file)).Get("T-1")
	require.Error(t, want)
	assert.ErrorContains(t, err, want.Error())

	after, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, torn, after, "the file is left as it was")
}
