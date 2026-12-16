package checkup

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

// zmina doctor warns of a planner: block that no role uses, in one line; the crew still loads.
func TestDoctorWarnsOfAnUnusedPlannerBlock(t *testing.T) {
	crewFile := testCrew(t, "  plans:\n    about: plans\nplanner:\n  slice: small\n")

	out, _, _ := zm(t, crewFile, "doctor")
	assert.Regexp(t, `ok +crew +`, out)
	assert.Regexp(t, `warn +crew +planner: is set but no role has builtin: planner, so nothing uses it`, out)
}
