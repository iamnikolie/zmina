package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/task"
)

// checkpointOf reads the task's checkpoint reference from its file in the ledger.
func checkpointOf(t *testing.T, file, id string) task.Task {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join(filepath.Dir(file), "tasks", id+".json"))
	require.NoError(t, err)

	var tk task.Task
	require.NoError(t, json.Unmarshal(raw, &tk))
	require.NotNil(t, tk.Checkpoint)

	return tk
}

// A checkpoint saved while the task's working brief is at its fixed place records it on the task (task show names it), and says
// when it is over its cap; one saved with no brief there records none.
func TestCheckpointRecordsTheTasksBrief(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	_, _, err := zm(t, file, "task", "new", "dev", "prepare")
	require.NoError(t, err)

	body := filepath.Join(t.TempDir(), "checkpoint.json")
	require.NoError(t, os.WriteFile(body, []byte(`{"summary":"Half.","done":"some","remaining":"rest",`+
		`"open_questions":"none","artifacts":"none","next_step":"go on"}`), 0o600))

	_, _, err = zm(t, file, "task", "checkpoint", "1", "--file", body)
	require.NoError(t, err)
	first := checkpointOf(t, file, "T-1")
	show, _, err := zm(t, file, "task", "show", "1")
	require.NoError(t, err)
	assert.NotContains(t, show, "brief:")

	brief := filepath.Join(filepath.Dir(file), "notes", "T-1", "brief.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(brief), 0o700))
	require.NoError(t, os.WriteFile(brief, []byte("# T-1\nrules, what is left, traps\n"), 0o600))

	_, stderr, err := zm(t, file, "task", "checkpoint", "1", "--file", body)
	require.NoError(t, err)
	assert.NotContains(t, stderr, "over its cap")
	// The same text saved again with the brief is saved now: the note a restart that asked for both waits for.
	again := checkpointOf(t, file, "T-1")
	assert.Equal(t, first.Checkpoint.Revision, again.Checkpoint.Revision)
	assert.True(t, again.Checkpoint.At.After(first.Checkpoint.At), "%v, %v", first.Checkpoint.At, again.Checkpoint.At)
	assert.Equal(t, brief, again.Brief)
	show, _, err = zm(t, file, "task", "show", "1")
	require.NoError(t, err)
	assert.Contains(t, show, "brief: "+brief+" (read it with the latest note instead of the big documents)\n")

	require.NoError(t, os.WriteFile(brief, []byte(strings.Repeat("x", 20001)), 0o600))
	_, stderr, err = zm(t, file, "task", "checkpoint", "1", "--file", body)
	require.NoError(t, err)
	assert.Contains(t, stderr, "zmina: T-1 brief "+brief+" is 20001 characters, over its cap of 20000")
}
