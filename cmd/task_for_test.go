package cmd

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli/tasking"
	"github.com/iamnikolie/zmina/internal/task"
)

// A task keeps its refs, a later task set adds and takes them, task show prints them, and task for finds the task that
// holds one: the active one before a closed one.
func TestTaskRefsAndTaskFor(t *testing.T) {
	file := testCrew(t, "  dev: {}\n  reviewer: {}\n")

	out, _, err := zm(t, file, "task", "new", "dev", "fix the login form", "--ref", "acme/shop!12", "--ref", "ISS-7")
	require.NoError(t, err)
	assert.Equal(t, "T-1 · dev\n", out, "the first line stays as scripts read it")
	assert.Equal(t, []any{"acme/shop!12", "ISS-7"}, readTaskFile(t, file, "T-1")["refs"])

	shown, _, err := zm(t, file, "task", "show", "1")
	require.NoError(t, err)
	assert.Contains(t, shown, "refs: acme/shop!12 ISS-7\n")

	out, _, err = zm(t, file, "task", "for", "ISS-7")
	require.NoError(t, err)
	assert.Equal(t, "T-1 · dev · open · fix the login form\n", out)

	// A later task on the same MR, closed: the open one still holds it.
	_, _, err = zm(t, file, "task", "new", "reviewer", "review the login fix", "--ref", "acme/shop!12")
	require.NoError(t, err)
	_, _, err = zm(t, file, "task", "drop", "2")
	require.NoError(t, err)

	out, _, err = zm(t, file, "task", "for", "acme/shop!12")
	require.NoError(t, err)
	assert.Equal(t, "T-1 · dev · open · fix the login form\n", out, "an active task over a closed one")

	// Once the first is closed too, the one changed last.
	_, _, err = zm(t, file, "task", "drop", "1")
	require.NoError(t, err)

	raw, _, err := zm(t, file, "task", "for", "acme/shop!12", "--json")
	require.NoError(t, err)

	var got task.Task
	require.NoError(t, json.Unmarshal([]byte(raw), &got))
	assert.Equal(t, "T-1", got.ID)

	_, _, err = zm(t, file, "task", "for", "acme/shop!12", "--active")
	assert.Equal(t, tasking.ExitNoHolder, exitCodeOf(t, err), "--active: no closed task answers")
	require.ErrorContains(t, err, "no active task holds acme/shop!12")

	_, _, err = zm(t, file, "task", "for", "Q-404")
	assert.Equal(t, tasking.ExitNoHolder, exitCodeOf(t, err))

	_, _, err = zm(t, file, "task", "for", "has space")
	require.ErrorContains(t, err, "one word")
	assert.NotEqual(t, tasking.ExitNoHolder, exitCodeOf(t, err), "a bad ref is a failure, not a ref no task holds")
}

func TestTaskSetRefAndUnref(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	_, _, err := zm(t, file, "task", "new", "dev", "answer the question")
	require.NoError(t, err)

	_, _, err = zm(t, file, "task", "set", "1", "--ref", "Q-3", "--ref", "chat:C1/1700000000.1")
	require.NoError(t, err)
	assert.Equal(t, []any{"Q-3", "chat:C1/1700000000.1"}, readTaskFile(t, file, "T-1")["refs"])

	// Adding one held already is no failure, so a script may run it again; nothing is written.
	before := readTaskFile(t, file, "T-1")["updated"]
	out, _, err := zm(t, file, "task", "set", "1", "--ref", "Q-3")
	require.NoError(t, err)
	assert.Equal(t, "T-1 · refs as asked already\n", out)
	assert.Equal(t, before, readTaskFile(t, file, "T-1")["updated"])

	_, _, err = zm(t, file, "task", "set", "1", "--unref", "Q-3", "--unref", "chat:C1/1700000000.1")
	require.NoError(t, err)
	assert.NotContains(t, readTaskFile(t, file, "T-1"), "refs", "the last ref taken: the key leaves the file")

	_, _, err = zm(t, file, "task", "for", "Q-3")
	assert.Equal(t, tasking.ExitNoHolder, exitCodeOf(t, err))
}

// A task's --url is found as a ref is: a watch note carries the URL.
func TestTaskForFindsTheURL(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	_, _, err := zm(t, file, "task", "new", "dev", "fix it", "--url", "https://git.example/acme/shop/-/merge_requests/12")
	require.NoError(t, err)

	out, _, err := zm(t, file, "task", "for", "https://git.example/acme/shop/-/merge_requests/12")
	require.NoError(t, err)
	assert.Contains(t, out, "T-1 · dev")
}
