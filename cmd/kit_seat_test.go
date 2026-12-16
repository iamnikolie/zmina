package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// A seat edit is refused while a role's kit names something in no folder of kit_from.
func TestSeatSetRefusesAnUnknownKitName(t *testing.T) {
	crewFile := testCrew(t, "  alex:\n    kit: {skills: [review, ghost]}\nkit_from: [library]\n")

	skill := filepath.Join(filepath.Dir(crewFile), "library", "skills", "review", "SKILL.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(skill), 0o700))
	require.NoError(t, os.WriteFile(skill, []byte("x"), 0o600))

	_, _, err := zm(t, crewFile, "seat", "set", "alex", "about=reviews")
	require.ErrorContains(t, err, "role alex: kit skills ghost: in none of kit_from (library)")
}
