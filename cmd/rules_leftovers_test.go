package cmd

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/task"
)

// An ask file that does not read demotes every kind that acts (it may hold the owner's redo): the why names the file to mend, a
// resume writes nothing and names it too, and once the file reads again the demotion ends with it.
func TestRuleUnreadableAskNamesTheFileToMend(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "")

	file := ruleCrew(t, "shadow", task.VerdictAccept)

	_, _, err := zm(t, file, "rules", "set", "accept", "on")
	require.NoError(t, err)

	_, _, err = zm(t, file, "todo", "add", "which port?")
	require.NoError(t, err)

	bad := filepath.Join(mustCrew(t, file).Layout().Asks(), "A-1.json")
	good, err := os.ReadFile(bad)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(bad, []byte("{"), 0o600))

	r := readRule(mustCrew(t, file), "accept")
	assert.Equal(t, crew.RuleShadow, r.Mode)
	assert.Contains(t, r.Why, bad)
	assert.NotContains(t, r.Why, "rules resume")

	journal := mustCrew(t, file).Layout().RulesJournal()
	before, _ := os.ReadFile(journal)

	_, _, err = zm(t, file, "rules", "resume", "accept")
	require.ErrorContains(t, err, bad)

	after, _ := os.ReadFile(journal)
	assert.Equal(t, string(before), string(after), "a resume that cannot end it writes nothing")

	require.NoError(t, os.WriteFile(bad, good, 0o600))
	assert.Equal(t, crew.RuleOn, readRule(mustCrew(t, file), "accept").Mode, "mended, the demotion ends")

	out, _, err := zm(t, file, "rules", "resume", "accept")
	require.NoError(t, err)
	assert.Contains(t, out, "accept is not demoted; it is on")
}

// The days a kind has been in shadow count from its first typed ask, a demotion since or not: the owner's choice whether they
// restart there is kept at today's behaviour. Flipped, they count from the demotion (his redo of an item the rule took).
func TestRuleShadowDaysRestartAfterADemotion(t *testing.T) {
	now := time.Now()
	first, demoted := now.Add(-10*24*time.Hour), now.Add(-2*24*time.Hour)

	items := []asks.Ask{
		{ID: "A-1", Kind: asks.Decision, State: asks.Answered, Created: first, Updated: first,
			Rule: &asks.Rule{Kind: rule.KindAccept, Mode: asks.RuleShadow}},
		{ID: "A-2", Kind: asks.Decided, State: asks.Answered, Created: demoted, Updated: demoted,
			Rule: &asks.Rule{Kind: rule.KindAccept, Mode: asks.RuleOn, Of: "A-1"}},
	}

	assert.False(t, shadowDaysRestart, "the owner has not chosen: today's behaviour")

	r := ruleReport(items, rule.KindAccept, crew.RuleShadow, time.Time{}, now)
	assert.Equal(t, 10, r.Days)
	assert.True(t, r.First.Equal(first))

	assert.True(t, shadowFrom(items, rule.KindAccept, first, false).Equal(first))
	assert.True(t, shadowFrom(items, rule.KindAccept, first, true).Equal(demoted), "flipped, the count restarts at the demotion")
	assert.True(t, shadowFrom(items, rule.KindSeat, first, true).Equal(first), "another kind's demotion restarts nothing")
}
