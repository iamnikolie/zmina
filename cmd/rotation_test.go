package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An open rotation of the role is given a hook-start by the role's own SessionStart hook, from the session the hook names,
// once. A command run by hand, for another role, or with no session in its input is not that hook.
func TestPendingBriefNotesTheHookStartOfARotation(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	path := rotationRecord(t, file, "dev", strings.Join(strings.Split(rotRebuilt, "\n")[:3], "\n"))
	hook := `{"session_id":"sid-new","source":"startup"}`

	// By hand, or as another role: nothing.
	_, err := zmIn(t, file, hook, "pending", "--role", "dev", "--brief")
	require.NoError(t, err)
	t.Setenv("ZMINA_ROLE", "lead")
	_, err = zmIn(t, file, hook, "pending", "--role", "dev", "--brief")
	require.NoError(t, err)

	// The role's own hook, with no session in its input: nothing.
	t.Setenv("ZMINA_ROLE", "dev")
	_, err = zmIn(t, file, "", "pending", "--role", "dev", "--brief")
	require.NoError(t, err)
	assert.Empty(t, evidenceLines(t, path, "aaaa1111"))

	// The old conversation's own hook is not the fresh session's start.
	_, err = zmIn(t, file, `{"session_id":"sid-old","source":"resume"}`, "pending", "--role", "dev", "--brief")
	require.NoError(t, err)
	assert.Empty(t, evidenceLines(t, path, "aaaa1111"))

	for range 2 {
		_, err = zmIn(t, file, hook, "pending", "--role", "dev", "--brief")
		require.NoError(t, err)
	}

	assert.Equal(t, []string{"hook-start  dev sid-new"}, evidenceLines(t, path, "aaaa1111"), "once")
}

// The commands that read a task's note note it in the record of an open rotation that handed the task: run by the role, not by
// its owner's shell or another role, and not by the old conversation.
func TestReadingATasksNoteIsEvidenceOfARotation(t *testing.T) {
	file := testCrew(t, "  support:\n    handoff:\n      sections:\n        - name: draft\n          guidance: Proposed response\n")

	_, _, err := zm(t, file, "task", "new", "support", "Answer the question")
	require.NoError(t, err)

	body := filepath.Join(t.TempDir(), "checkpoint.json")
	require.NoError(t, os.WriteFile(body, []byte(`{"draft":"half done"}`), 0o600))
	_, _, err = zm(t, file, "task", "checkpoint", "1", "--file", body)
	require.NoError(t, err)

	started := strings.ReplaceAll(strings.Join(strings.Split(rotRebuilt, "\n")[:3], "\n"), `"role":"dev"`, `"role":"support"`)
	path := rotationRecord(t, file, "support", started)

	read := func(args ...string) {
		t.Helper()

		_, _, err := zm(t, file, args...)
		require.NoError(t, err)
	}

	// The owner's shell, and a tool of an agent's session that does not say whose it is: neither is the role reading it.
	read("task", "checkpoint", "1")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "sid-new")
	read("task", "checkpoint", "1")
	read("task", "show", "1")
	assert.Empty(t, evidenceLines(t, path, "aaaa1111"), "a caller that does not name its role is not evidence")

	// Another role.
	t.Setenv("ZMINA_ROLE", "dispatcher")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "sid-new")
	read("task", "checkpoint", "1")
	read("task", "show", "1")
	assert.Empty(t, evidenceLines(t, path, "aaaa1111"))

	// Saving a note is not reading one; the old conversation's reading is its own.
	t.Setenv("ZMINA_ROLE", "support")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "sid-old")
	read("task", "checkpoint", "1")
	read("task", "show", "1")
	assert.Empty(t, evidenceLines(t, path, "aaaa1111"))

	// The role, in the fresh session; once however many times.
	t.Setenv("CLAUDE_CODE_SESSION_ID", "sid-new")
	read("task", "checkpoint", "1")
	read("task", "show", "1")
	read("task", "checkpoint", "1", "--json")

	assert.Equal(t, []string{"note-fetched T-1 support sid-new"}, evidenceLines(t, path, "aaaa1111"))
}
