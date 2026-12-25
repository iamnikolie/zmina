package cmd

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
)

// A role that did not ask records what it found in the source. The ask stays open and of its class, and shows the check
// wherever it is read.
func TestTodoCheckedShowsWhatAnotherRoleFound(t *testing.T) {
	file := testCrew(t, "  dev: {}\n  verifier: {}\n")
	store := cli.AskStore(mustCrew(t, file))

	t.Setenv("ZMINA_ROLE", "dev")
	id, _, err := zm(t, file, "todo", "add", "merge it?", "--rec", "yes", "--option", "yes", "--option", "no", "--decide")
	require.NoError(t, err)
	id = strings.TrimSpace(id)

	_, _, err = zm(t, file, "todo", "checked", id, "--verdict", "holds", "--evidence", "I say so")
	require.ErrorContains(t, err, "own ask", "the asker is no check of itself")

	t.Setenv("ZMINA_ROLE", "verifier")
	_, _, err = zm(t, file, "todo", "checked", id, "--verdict", "fine", "--evidence", "x")
	require.ErrorContains(t, err, "--verdict is holds")
	_, _, err = zm(t, file, "todo", "checked", id, "--verdict", "holds", "--evidence", "  ")
	require.ErrorContains(t, err, "a check needs what you read")

	before, err := store.Get(id)
	require.NoError(t, err)
	assert.Nil(t, before.Checked, "a refused check writes nothing")

	_, _, err = zm(t, file, "todo", "checked", id, "--verdict", "holds", "--evidence", "MR 12 is open")
	require.NoError(t, err)

	a, err := store.Get(id)
	require.NoError(t, err)
	assert.True(t, a.Open(), "a check answers nothing")
	assert.Equal(t, before.Class, a.Class)
	require.NotNil(t, a.Checked)
	assert.Equal(t, "verifier", a.Checked.By)

	out, _, err := zm(t, file, "todo", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "checked: holds")

	out, _, err = zm(t, file, "todo", "ls", "--full")
	require.NoError(t, err)
	assert.Contains(t, out, "MR 12 is open")

	out, _, err = zm(t, file, "show", id)
	require.NoError(t, err)
	assert.Contains(t, out, "MR 12 is open")

	out, _, err = zm(t, file, "todo", "ls", "--json")
	require.NoError(t, err)
	assert.Contains(t, out, `"verdict": "holds"`)
}

// A check was said of the words it read: new words clear it, a new class does not.
func TestTodoEditClearsACheckOfTheOldWords(t *testing.T) {
	file := testCrew(t, "  dev: {}\n  verifier: {}\n")
	store := cli.AskStore(mustCrew(t, file))

	for flag, clears := range map[string]bool{"--rec": true, "--text": true, "--title": true, "--option": true, "--reason": true, "--project": false, "--decide": false} {
		t.Setenv("ZMINA_ROLE", "dev")
		id, _, err := zm(t, file, "todo", "add", "merge it? "+flag, "--rec", "yes", "--option", "yes", "--option", "no", "--reason", "it is green")
		require.NoError(t, err)
		id = strings.TrimSpace(id)

		t.Setenv("ZMINA_ROLE", "verifier")
		_, _, err = zm(t, file, "todo", "checked", id, "--verdict", asks.FactsWrong, "--evidence", "MR 12 is closed")
		require.NoError(t, err)

		edit := []string{"todo", "edit", id, flag, "other"}
		if flag == "--decide" {
			edit = edit[:4]
		}
		_, _, err = zm(t, file, edit...)
		require.NoError(t, err)

		a, err := store.Get(id)
		require.NoError(t, err)
		assert.Equal(t, clears, a.Checked == nil, flag)
	}
}

// A decision already taken and an ask already closed have nothing to check.
func TestTodoCheckedOnlyAnOpenQuestion(t *testing.T) {
	file := testCrew(t, "  dev: {}\n  verifier: {}\n")

	t.Setenv("ZMINA_ROLE", "dev")
	took, _, err := zm(t, file, "todo", "decided", "kept the name", "--reason", "links use it")
	require.NoError(t, err)
	shut, _, err := zm(t, file, "todo", "add", "look at the page")
	require.NoError(t, err)
	_, _, err = zm(t, file, "todo", "done", strings.TrimSpace(shut))
	require.NoError(t, err)

	t.Setenv("ZMINA_ROLE", "verifier")
	_, _, err = zm(t, file, "todo", "checked", strings.TrimSpace(took), "--verdict", "holds", "--evidence", "x")
	require.ErrorContains(t, err, "already taken")
	_, _, err = zm(t, file, "todo", "checked", strings.TrimSpace(shut), "--verdict", "holds", "--evidence", "x")
	require.ErrorContains(t, err, "already")
}
