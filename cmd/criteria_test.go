package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A role's criteria set is refused and writes nothing; the owner's hand writes a version, the same text again is no new
// one, and ls and show read them.
func TestCriteriaSetIsTheOwnersHand(t *testing.T) {
	crewFile := testCrew(t, "  dev: {}\n")
	t.Setenv("CODEX_THREAD_ID", "")

	md := filepath.Join(t.TempDir(), "cards.md")
	require.NoError(t, os.WriteFile(md, []byte("- names its source\n- one idea a card\n"), 0o600))

	dir := filepath.Join(filepath.Dir(crewFile), "criteria")

	out, _, err := zm(t, crewFile, "criteria", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "no criteria")

	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err = zm(t, crewFile, "criteria", "set", "cards", "--file", md)
	require.ErrorContains(t, err, "zmina criteria set is the owner's; a role (dev) does not run it")

	_, statErr := os.Stat(dir)
	assert.ErrorIs(t, statErr, os.ErrNotExist, "a role's set writes nothing")

	t.Setenv("ZMINA_ROLE", "")

	out, _, err = zm(t, crewFile, "criteria", "set", "cards", "--file", md)
	require.NoError(t, err)
	assert.Regexp(t, `^criteria cards v1 [0-9a-f]{12} · 37 bytes\n$`, out)

	out, _, err = zm(t, crewFile, "criteria", "set", "cards", "--file", md)
	require.NoError(t, err)
	assert.Contains(t, out, "criteria cards v1")
	assert.Contains(t, out, "unchanged")

	require.NoError(t, os.WriteFile(md, []byte("- names its source\n"), 0o600))

	out, _, err = zm(t, crewFile, "criteria", "set", "cards", "--file", md)
	require.NoError(t, err)
	assert.Contains(t, out, "criteria cards v2")

	out, _, err = zm(t, crewFile, "criteria", "ls")
	require.NoError(t, err)
	assert.Regexp(t, `^cards  v2  [0-9a-f]{12}  \S+  2 versions\n$`, out)

	out, _, err = zm(t, crewFile, "criteria", "show", "cards")
	require.NoError(t, err)
	assert.Regexp(t, `^criteria cards v2 [0-9a-f]{64} · written \S+ ago\n\n- names its source\n$`, out)

	out, _, err = zm(t, crewFile, "criteria", "show", "cards", "--version", "1")
	require.NoError(t, err)
	assert.Contains(t, out, "- one idea a card")

	_, _, err = zm(t, crewFile, "criteria", "show", "proposals")
	require.ErrorContains(t, err, "proposals has no criteria")

	_, _, err = zm(t, crewFile, "criteria", "set", "Cards", "--file", md)
	require.ErrorContains(t, err, "is no kind's name")

	_, _, err = zm(t, crewFile, "criteria", "set", "cards")
	require.ErrorContains(t, err, "--file")

	// A role reads them: only writing is the owner's.
	t.Setenv("ZMINA_ROLE", "dev")

	out, _, err = zm(t, crewFile, "criteria", "show", "cards")
	require.NoError(t, err)
	assert.Contains(t, out, "criteria cards v2")
}
