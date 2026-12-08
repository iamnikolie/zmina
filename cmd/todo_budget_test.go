package cmd

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
)

// budgetCrew is a crew whose roles may put n questions to the owner in 7 days (the crew's ask_budget), with a worker that asks
// its lead.
func budgetCrew(t *testing.T, n string) string {
	t.Helper()

	file := testCrew(t, leadSeats)

	body, err := os.ReadFile(file)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file, []byte(strings.Replace(string(body), "\nroles:\n", "\nask_budget: "+n+"\nroles:\n", 1)), 0o600))

	return file
}

// putAsk rewrites an ask's file as change leaves it.
func putAsk(t *testing.T, file, id string, change func(a *asks.Ask)) {
	t.Helper()

	c, err := crew.Load(file)
	require.NoError(t, err)

	a := leadAsk(t, file, id)
	change(&a)
	require.NoError(t, askStore(c).Put(a))
}

// A role's questions to the owner spend its ask_budget: the last one left is said, one past it is refused with what to do
// instead and an event, nothing written; a decide goes all the same. A decided item, a worker's question to its lead, the
// owner's hand and the dispatcher are none of it.
func TestAskBudgetRefusesALookPastIt(t *testing.T) {
	file := budgetCrew(t, "2")

	t.Setenv("ZMINA_ROLE", "dev")

	out, stderr, err := zm(t, file, "todo", "add", "--rec", "keep it", "Rename the flag?")
	require.NoError(t, err)
	assert.Equal(t, "A-1\n", out)
	assert.NotContains(t, stderr, "ask_budget")
	assert.True(t, leadAsk(t, file, "A-1").Budgeted)

	_, stderr, err = zm(t, file, "todo", "add", "Sign in to the registry")
	require.NoError(t, err)
	assert.Contains(t, stderr, "zmina: the last of dev's 2 questions to the owner in 7 days (ask_budget)")

	_, _, err = zm(t, file, "todo", "decided", "kept the flag", "--reason", "nobody uses the other")
	require.NoError(t, err, "a decided item waits on nobody and spends nothing")

	_, _, err = zm(t, file, "todo", "add", "--rec", "the usual", "Which region?")
	require.ErrorContains(t, err, "dev has put 2 questions to the owner in 7 days, its ask_budget is 2: decide it yourself")
	require.ErrorContains(t, err, "zmina todo decided")
	require.ErrorContains(t, err, "zmina send dispatcher --when-idle")

	_, err = askStore(mustCrew(t, file)).Get("A-4")
	require.Error(t, err, "nothing written")

	evs, err := eventLog(mustCrew(t, file)).Read(events.Filter{})
	require.NoError(t, err)

	found := false

	for _, e := range evs {
		if e.Event == "ask-over-budget" {
			found = true

			assert.Equal(t, "dev", e.Role)
			assert.Equal(t, "2 of 2 in 7 days: Which region?", e.Detail)
		}
	}

	assert.True(t, found, "the refusal is logged")

	out, stderr, err = zm(t, file, "todo", "add", "--decide", "--rec", "rotate it", "Rotate the leaked key?")
	require.NoError(t, err)
	assert.Equal(t, "A-4\n", out)
	assert.Contains(t, stderr, "zmina: dev is past its ask_budget (2 in 7 days): a question only the owner may settle goes all the same")

	_, _, err = zm(t, file, "todo", "add", "--security", "Is the token in the log?")
	require.NoError(t, err, "a question about security decides")

	t.Setenv("ZMINA_ROLE", "")

	_, _, err = zm(t, file, "todo", "add", "--from", "dev", "Pick the board colour")
	require.NoError(t, err, "the owner's hand asks in a role's name freely")
	assert.False(t, leadAsk(t, file, "A-6").Budgeted)

	t.Setenv("ZMINA_ROLE", "dispatcher")

	for _, q := range []string{"one?", "two?", "three?"} {
		_, _, err = zm(t, file, "todo", "add", q)
		require.NoError(t, err, "the crew's ask_budget never limits the dispatcher")
	}

	t.Setenv("ZMINA_ROLE", "researcher")

	for _, q := range []string{"Which source?", "Which year?", "Which archive?"} {
		_, err = leadUp(t, file, "todo", "add", q)
		require.NoError(t, err, "a worker's question goes to its lead, not the owner")
	}

	assert.False(t, leadAsk(t, file, "A-10").Budgeted)
}

// What lapsed unanswered stays spent, and is named so; a question a week old, or one written before the budget was kept,
// spends nothing.
func TestAskBudgetCountsLapsedForAWeek(t *testing.T) {
	file := testCrew(t, "  dev:\n    ask_budget: 1\n")

	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err := zm(t, file, "todo", "add", "--rec", "keep it", "Rename the flag?")
	require.NoError(t, err)

	putAsk(t, file, "A-1", func(a *asks.Ask) {
		a.State, a.Answer = asks.Yes, "lapsed after 7d unanswered: the recommendation is taken"
	})

	_, _, err = zm(t, file, "todo", "add", "Which region?")
	require.ErrorContains(t, err, "dev has put 1 question to the owner in 7 days, 1 of them lapsed unanswered, its ask_budget is 1")

	putAsk(t, file, "A-1", func(a *asks.Ask) { a.Created = a.Created.Add(-asks.BudgetWeek) })

	_, _, err = zm(t, file, "todo", "add", "Which region?")
	require.NoError(t, err, "a week on, it is spent no more")

	putAsk(t, file, "A-2", func(a *asks.Ask) { a.Budgeted = false })

	_, _, err = zm(t, file, "todo", "add", "Which zone?")
	require.NoError(t, err, "an ask from before the budget counts against nothing")
}
