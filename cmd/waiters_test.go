package cmd

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Closing a task opens at once the task that waited on it, and queues its seat a line naming both.
func TestClosingATaskOpensTheTaskWaitingOnIt(t *testing.T) {
	file := testCrew(t, "  dev:\n  qa:\n")

	_, _, err := zm(t, file, "task", "new", "qa", "test the release")
	require.NoError(t, err)
	_, _, err = zm(t, file, "task", "new", "dev", "ship the release")
	require.NoError(t, err)
	_, _, err = zm(t, file, "task", "set", "T-2", "waiting", "--on", "T-1")
	require.NoError(t, err)
	assert.Equal(t, "waiting", readTaskFile(t, file, "T-2")["state"])

	_, _, err = zm(t, file, "task", "done", "T-1")
	require.NoError(t, err)

	task := readTaskFile(t, file, "T-2")
	assert.Equal(t, "open", task["state"])
	assert.Nil(t, task["on"])
	assert.Contains(t, strings.Join(stateOf(t, file).Role("dev").Inbox, "\n"),
		"T-1 is done, so T-2 waits on nothing now and is open again: go on with it")
}
