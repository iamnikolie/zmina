package cmd

import (
	"fmt"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sayRank puts a rank: line at the top of the crew file, as the owner's editor would.
func sayRank(t *testing.T, crewFile, rank string) {
	t.Helper()

	raw, err := os.ReadFile(crewFile)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(crewFile, []byte("rank: "+rank+"\n"+string(raw)), 0o600))
}

// doctor's rank line says the rank and how the priority rule orders starts by it; a file with no rank says nothing.
func TestDoctorSaysTheRank(t *testing.T) {
	var got []string

	add := func(name, level, format string, args ...any) {
		got = append(got, name+" "+level+" "+fmt.Sprintf(format, args...))
	}

	crewFile := testCrew(t, "  dev: {}\n")
	doctorCheck("rank", mustCrew(t, crewFile), add)
	assert.Empty(t, got, "no rank: says nothing")

	sayRank(t, crewFile, "2")
	doctorCheck("rank", mustCrew(t, crewFile), add)
	assert.Equal(t, []string{"rank ok rank: 2 · orders no start: rules: priority is off"}, got)

	got = nil
	raw, err := os.ReadFile(crewFile)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(crewFile, []byte("rules: {priority: on}\n"+string(raw)), 0o600))
	doctorCheck("rank", mustCrew(t, crewFile), add)
	assert.Equal(t, []string{"rank ok rank: 2 · rules: priority on, judged in shadow: the start after a memory shortage is logged " +
		"(rule-shadow), never held back"}, got)
}

// A role's zmina seat set naming rank: is refused, whatever it names as the role, and so is the owner's: he writes rank: by hand.
func TestSeatSetRefusesRank(t *testing.T) {
	crewFile := testCrew(t, "  dev: {}\n")
	sayRank(t, crewFile, "2")
	t.Setenv("CODEX_THREAD_ID", "")

	for _, role := range []string{"dev", ""} {
		t.Setenv("ZMINA_ROLE", role)

		for _, target := range []string{"dev", "acme"} {
			_, _, err := zm(t, crewFile, "seat", "set", target, "rank=1")
			require.ErrorContains(t, err, "rank: is a key of the crew, not of a role, and the owner's alone", target)
		}
	}

	raw, err := os.ReadFile(crewFile)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "rank: 2", "nothing is written")
}

// A restore that changes rank: is the owner's hand alone, as rules: is; any other restore stays a role's.
func TestCrewHistoryRestoreOfRankIsTheOwnersHand(t *testing.T) {
	crewFile := testCrew(t, "  dev: {}\n")
	t.Setenv("CODEX_THREAD_ID", "")

	_, _, err := zm(t, crewFile, "ls")
	require.NoError(t, err)

	// The owner writes rank:, then a role edits a seat: version 1 is the file with rank:, version 2 the file before it.
	sayRank(t, crewFile, "1")
	_, _, err = zm(t, crewFile, "seat", "set", "dev", "model=sonnet")
	require.NoError(t, err)

	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err = zm(t, crewFile, "crew", "history", "--restore", "2")
	require.ErrorContains(t, err, "version 2 is not restored: it changes rank: 1 to none")
	assert.Contains(t, err.Error(), "a role (dev) does not run it")

	raw, err := os.ReadFile(crewFile)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "rank: 1", "nothing is written")

	// Back to before the seat edit keeps rank: as it is: a role's restore as before.
	out, _, err := zm(t, crewFile, "crew", "history", "--restore", "1")
	require.NoError(t, err)
	assert.Contains(t, out, "restored version 1")

	// The owner may.
	t.Setenv("ZMINA_ROLE", "")

	_, _, err = zm(t, crewFile, "crew", "history", "--restore", "3")
	require.NoError(t, err)

	raw, err = os.ReadFile(crewFile)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "rank:")
}
