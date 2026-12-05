package cmd

import (
	"fmt"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sayRules puts a rules: line at the top of the crew file, as the owner's editor would.
func sayRules(t *testing.T, crewFile, rules string) {
	t.Helper()

	raw, err := os.ReadFile(crewFile)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(crewFile, []byte("rules: "+rules+"\n"+string(raw)), 0o600))
}

// doctor's rules line names each kind not left off and the mode it acts in, with a warning for an on read as shadow; with every kind
// off it says nothing.
func TestDoctorSaysTheRules(t *testing.T) {
	var got []string

	add := func(name, level, format string, args ...any) {
		got = append(got, name+" "+level+" "+fmt.Sprintf(format, args...))
	}

	crewFile := testCrew(t, "  dev: {}\n")
	checkRules(mustCrew(t, crewFile), add)
	assert.Empty(t, got, "no rules: says nothing")

	sayRules(t, crewFile, "{accept: off}")
	checkRules(mustCrew(t, crewFile), add)
	assert.Empty(t, got, "every kind off says nothing")

	crewFile = testCrew(t, "  dev: {}\n")
	sayRules(t, crewFile, "{priority: on, accept: shadow}")
	checkRules(mustCrew(t, crewFile), add)
	assert.Equal(t, []string{"rules warn rules: priority on in the file, read as shadow: this build acts on accept, crew-sync, seat and criteria:<kind> only",
		"rules ok rules: accept shadow, priority shadow · on takes a yes itself (accept: into local main, never pushed or installed; " +
			"crew-sync: the push asked, signed with owner.key; seat: one more instance, taken back after 2h idle; criteria:<kind>: the draft accepted, the first ten and every fifth after to the owner as a look); shadow only measures; " +
			"zmina rules report"}, got)
}

// A restore that changes rules: is the owner's hand alone, as org: is; any other restore stays a role's.
func TestCrewHistoryRestoreOfRulesIsTheOwnersHand(t *testing.T) {
	crewFile := testCrew(t, "  dev: {}\n")
	t.Setenv("CODEX_THREAD_ID", "")

	_, _, err := zm(t, crewFile, "ls")
	require.NoError(t, err)

	// The owner sets rules:, then a role edits a seat: version 1 is the file with rules:, version 2 the file before them.
	sayRules(t, crewFile, "{accept: shadow}")
	_, _, err = zm(t, crewFile, "seat", "set", "dev", "model=sonnet")
	require.NoError(t, err)

	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err = zm(t, crewFile, "crew", "history", "--restore", "2")
	require.ErrorContains(t, err, "version 2 is not restored: it changes rules: accept shadow to none")
	assert.Contains(t, err.Error(), "a role (dev) does not run it")

	raw, err := os.ReadFile(crewFile)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "rules: {accept: shadow}", "nothing is written")

	// Back to before the seat edit keeps rules: as they are: a role's restore as before.
	out, _, err := zm(t, crewFile, "crew", "history", "--restore", "1")
	require.NoError(t, err)
	assert.Contains(t, out, "restored version 1")

	// The owner may.
	t.Setenv("ZMINA_ROLE", "")

	_, _, err = zm(t, crewFile, "crew", "history", "--restore", "3")
	require.NoError(t, err)

	raw, err = os.ReadFile(crewFile)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "rules:")
}
