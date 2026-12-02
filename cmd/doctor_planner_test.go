package cmd

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// zmina doctor fails a crew whose role names a builtin: zmina does not ship, and says which.
func TestDoctorFailsAnUnknownBuiltin(t *testing.T) {
	crewFile := testCrew(t, "  plans:\n    builtin: archivist\n")

	out, _, err := zm(t, crewFile, "doctor")
	require.Error(t, err)
	assert.Regexp(t, `fail +crew +.*role plans: builtin "archivist": zmina ships no such role text; known: planner`, out)
}
