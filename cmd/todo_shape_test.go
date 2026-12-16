package cmd

import (
	"testing"

	"github.com/iamnikolie/zmina/internal/cli"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A role puts a question to the owner as a decision with the answers he can pick, the recommended one among them: a check
// that asks him something, a decision with fewer than two options and a recommendation that is none of them are refused,
// nothing written. A check that only asks him to do something goes, and so does one whose link carries a question mark;
// the owner's hand asks in any shape.
func TestARolesQuestionGoesWithTheAnswersToPick(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	t.Setenv("ZMINA_ROLE", "dev")

	for _, args := range [][]string{
		{"Which region should we use?"},
		{"--title", "Region?", "Pick a region"},
		{"--rec", "eu", "Which region"},
		{"--option", "eu", "Which region"},
		{"--option", "eu", "--option", "us", "--rec", "asia", "Which region"},
	} {
		_, _, err := zm(t, file, append([]string{"todo", "add"}, args...)...)
		require.Error(t, err, "%q", args)
		assert.Contains(t, err.Error(), "--option", "%q: the refusal says how to ask", args)
	}

	_, err := cli.AskStore(mustCrew(t, file)).Get("A-1")
	require.Error(t, err, "nothing written")

	for _, args := range [][]string{
		{"--option", "eu", "--option", "us", "--rec", "eu", "Which region?"},
		{"Sign in to the registry"},
		{"Read the thread at https://example.com/p?thread=1 and close it"},
	} {
		_, _, err := zm(t, file, append([]string{"todo", "add"}, args...)...)
		require.NoError(t, err, "%q", args)
	}

	t.Setenv("ZMINA_ROLE", "")

	_, _, err = zm(t, file, "todo", "add", "--from", "dev", "Which region?")
	require.NoError(t, err, "the owner's hand asks freely")
}
