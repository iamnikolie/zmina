package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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
	show, _, err := zm(t, file, "task", "show", "1")
	require.NoError(t, err)
	assert.NotContains(t, show, "brief:")

	brief := filepath.Join(filepath.Dir(file), "notes", "T-1", "brief.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(brief), 0o700))
	require.NoError(t, os.WriteFile(brief, []byte("# T-1\nrules, what is left, traps\n"), 0o600))

	_, stderr, err := zm(t, file, "task", "checkpoint", "1", "--file", body)
	require.NoError(t, err)
	assert.NotContains(t, stderr, "over its cap")
	show, _, err = zm(t, file, "task", "show", "1")
	require.NoError(t, err)
	assert.Contains(t, show, "brief: "+brief+" (read it with the latest note instead of the big documents)\n")

	require.NoError(t, os.WriteFile(brief, []byte(strings.Repeat("x", 20001)), 0o600))
	_, stderr, err = zm(t, file, "task", "checkpoint", "1", "--file", body)
	require.NoError(t, err)
	assert.Contains(t, stderr, "zmina: T-1 brief "+brief+" is 20001 characters, over its cap of 20000")
}
