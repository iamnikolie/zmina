package shift

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/limits"
)

// agyCrew has a Claude seat and three antigravity seats: two on Gemini (one by agy's default), one on a Claude model.
const agyCrew = "timezone: UTC\n" + crewYAML + "  dev:\n  gem:\n    runtime: antigravity\n    model: gemini-4-neon-high\n" +
	"  gem2:\n    runtime: antigravity\n  agy-claude:\n    runtime: antigravity\n    model: claude-opus-5-5\n"

func TestPlanOfAnAntigravitySeatIsItsModelsPool(t *testing.T) {
	f := fixtureWith(t, agyCrew)

	for name, want := range map[string]limits.Plan{
		"dev":        limits.PlanClaude,
		"gem":        limits.PlanAntigravityGemini,
		"gem2":       limits.PlanAntigravityGemini,
		"agy-claude": limits.PlanAntigravity3P,
	} {
		r, err := f.s.Role(name)
		require.NoError(t, err)
		assert.Equal(t, want, PlanOf(r), name)
	}

	assert.Equal(t, []string{"gem", "gem2"}, f.s.PlanRoles(limits.PlanAntigravityGemini))
	assert.Equal(t, []string{"agy-claude"}, f.s.PlanRoles(limits.PlanAntigravity3P))
}

func TestAHoldOfTheGeminiPoolHoldsOnlyItsSeats(t *testing.T) {
	f := fixtureWith(t, agyCrew)

	for _, name := range []string{"dev", "gem", "gem2", "agy-claude"} {
		rs := f.s.State.Role(name)
		rs.Up = true
		rs.Inbox = []string{"[dispatcher] hello"}
	}

	reset := f.now.Add(2 * time.Hour)
	f.s.Limits = &limits.Report{
		AntigravityGemini: &limits.Antigravity{FiveHour: &limits.Window{Used: 98, Resets: &reset}, At: *f.now},
		Antigravity3P:     &limits.Antigravity{FiveHour: &limits.Window{Used: 10, Resets: &reset}, At: *f.now},
	}

	did := f.s.limitsStep(*f.now)
	require.Len(t, did, 1)
	assert.Contains(t, did[0], "antigravity-gemini: 5h window at 98%, holding its 2 roles")

	assert.True(t, f.s.planHeld("gem", *f.now))
	assert.True(t, f.s.planHeld("gem2", *f.now))
	assert.False(t, f.s.planHeld("agy-claude", *f.now), "a seat on a Claude model bills the other pool")
	assert.False(t, f.s.planHeld("dev", *f.now))

	holds := f.s.PlanHolds(*f.now)
	require.Len(t, holds, 1)
	assert.Equal(t, []string{"gem", "gem2"}, holds[0].Roles)
	assert.Equal(t, limits.PlanAntigravityGemini, f.book(t).Holds[0].Plan)
}
