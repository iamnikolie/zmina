package cmd

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
)

// Completion receipts are results on the owner's to-do: nothing waits on him for them (the board's part is the cockpit's).
func TestCompletionReceiptsAreResults(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	c := mustCrew(t, file)
	old := time.Now().Add(-48 * time.Hour)
	for _, quiet := range []bool{false, true} {
		_, err := cli.AskStore(c).Add(asks.Ask{Kind: asks.Check, Class: asks.Look, Role: "zmina", By: "zmina work",
			Work: "W-1", Title: "Published", Text: "Details are here", Quiet: quiet}, old)
		require.NoError(t, err)
	}

	out, _, err := zm(t, file, "todo", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "nothing waits on you")
	assert.Contains(t, out, "result")
	assert.Contains(t, out, "A-1")
}
