package cmd

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ruling"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/loophost"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

	r := rulework.ReadRule(mustCrew(t, file), "accept")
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
	assert.Equal(t, crew.RuleOn, rulework.ReadRule(mustCrew(t, file), "accept").Mode, "mended, the demotion ends")

	out, _, err := zm(t, file, "rules", "resume", "accept")
	require.NoError(t, err)
	assert.Contains(t, out, "accept is not demoted; it is on")
}

// D1: the days a kind has been in shadow count again from its last demotion (the owner's redo of an item the rule took); before
// any demotion, from its first typed ask.
func TestRuleShadowDaysRestartAfterADemotion(t *testing.T) {
	now := time.Now()
	first, demoted := now.Add(-10*24*time.Hour), now.Add(-2*24*time.Hour)

	items := []asks.Ask{
		{ID: "A-1", Kind: asks.Decision, State: asks.Answered, Created: first, Updated: first,
			Rule: &asks.Rule{Kind: rule.KindAccept, Mode: asks.RuleShadow}},
		{ID: "A-2", Kind: asks.Decided, State: asks.Answered, Created: demoted, Updated: demoted,
			Rule: &asks.Rule{Kind: rule.KindAccept, Mode: asks.RuleOn, Of: "A-1"}},
	}

	before := rulework.RuleReport(items[:1], rule.KindAccept, crew.RuleShadow, time.Time{}, now, time.Time{})
	assert.Equal(t, 10, before.Days, "no demotion: from the first typed ask")
	assert.True(t, before.First.Equal(first))

	r := rulework.RuleReport(items, rule.KindAccept, crew.RuleShadow, time.Time{}, now, time.Time{})
	assert.Equal(t, 2, r.Days)
	assert.True(t, r.First.Equal(demoted))
	assert.Contains(t, r.Why, "2 days in shadow, needs 7")

	assert.True(t, rulework.ShadowFrom(items, rule.KindAccept, first, time.Time{}, false).Equal(first))
	assert.True(t, rulework.ShadowFrom(items, rule.KindSeat, first, time.Time{}, true).Equal(first), "another kind's demotion restarts nothing")
}

// D1 after a resume: the owner's answer in words to an item the rule took demotes the kind; once resumed, a repeat of that answer
// is refused before anything is written, so it demotes nothing again, and the days in shadow count from the real demotion.
func TestRuleRepeatedRedoAfterResumeDemotesNothing(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "")

	file := ruleCrew(t, "shadow", task.VerdictAccept)
	now := time.Now()
	clock := now.Add(-20 * 24 * time.Hour)

	var out bytes.Buffer

	a := &app{App: &cli.App{CrewFile: file, Out: &out, Err: &out, ShiftSeams: func(s *shift.Shift) { s.Now = func() time.Time { return clock } }, RuleEnvFor: func(c *crew.Crew) loop.Env {
		return &testLoopEnv{Env: &loophost.Env{C: c, Env: os.Environ(), Tmp: t.TempDir()}}
	}}}
	todo := func(args ...string) error {
		c := newRoot(a)
		c.SetArgs(append([]string{"--crew", file, "todo"}, args...))

		return c.Execute()
	}
	rules := func(args ...string) error {
		c := newRoot(a)
		c.SetArgs(append([]string{"--crew", file, "rules"}, args...))

		return c.Execute()
	}

	for range 10 {
		require.NoError(t, todo("decided", "--rule", "accept", "--task", "T-1", "--from", "dev", "--reason", "review passed"))
	}

	_, err := ruling.Pass(context.Background(), a.wired())
	require.NoError(t, err)
	require.NoError(t, rules("set", "accept", "on"))
	require.NoError(t, todo("add", "--rule", "accept", "--task", "T-1", "--from", "dev"))
	_, err = ruling.Pass(context.Background(), a.wired())
	require.NoError(t, err)
	require.True(t, rulework.RuleRedoable(ruleAskOf(t, file, "A-12")))

	demoted := now.Add(-8 * 24 * time.Hour)
	clock = demoted
	require.NoError(t, todo("answer", "A-12", "ask first"))

	clock = now.Add(-7 * 24 * time.Hour)
	require.NoError(t, rules("resume", "accept"))

	journal := mustCrew(t, file).Layout().RulesJournal()
	before, err := os.ReadFile(journal)
	require.NoError(t, err)

	clock = now
	require.ErrorContains(t, todo("answer", "A-12", "ask first"), "already answered")

	after, err := os.ReadFile(journal)
	require.NoError(t, err)
	assert.Equal(t, string(before), string(after), "a refused answer writes no demotion")

	c := mustCrew(t, file)
	_, ok := rulework.RuleDemotion(c, rule.KindAccept)
	assert.False(t, ok, "the kind stays resumed")
	assert.True(t, rulework.ReadRulesJournal(c).LastDemoted(rule.KindAccept).Equal(demoted))

	items, problems, err := cli.AskStore(c).Scan()
	require.NoError(t, err)
	require.Empty(t, problems)

	r := rulework.RuleReports(items, c.Rules, rulework.ReadRulesJournal(c), rule.KindAccept, time.Time{}, now)
	require.Len(t, r, 1)
	assert.True(t, r[0].First.Equal(demoted), "from the real demotion, not the refused repeat")
	assert.Equal(t, 8, r[0].Days)
	assert.Equal(t, 10, r[0].Answered)
}

// D1 with a demotion only the rules journal keeps (no answered item records it): the days in shadow still count from it, the later
// of it and the first typed ask; the journal's latest demotion of the kind is read, a resume or another kind's is not.
func TestRuleShadowDaysFromAJournalOnlyDemotion(t *testing.T) {
	now := time.Now()
	day := func(n int) time.Time { return now.Add(-time.Duration(n) * 24 * time.Hour) }

	var items []asks.Ask
	for i := range 10 {
		items = append(items, shadowItem(i+1, day(20), asks.AnswerYes, asks.RuleAgree))
	}

	ready := rulework.RuleReport(items, rule.KindAccept, crew.RuleShadow, time.Time{}, now, time.Time{})
	require.True(t, ready.Ready, "no demotion: twenty days from the first typed ask")

	r := rulework.RuleReport(items, rule.KindAccept, crew.RuleShadow, time.Time{}, now, day(1))
	assert.True(t, r.First.Equal(day(1)))
	assert.Equal(t, 1, r.Days)
	assert.False(t, r.Ready)
	assert.Contains(t, r.Why, "1 days in shadow, needs 7")

	older := rulework.RuleReport(items, rule.KindAccept, crew.RuleShadow, time.Time{}, now, day(30))
	assert.True(t, older.First.Equal(day(20)), "a demotion before the first typed ask: from the ask")

	j := rulework.RulesJournal{Entries: []rulework.RulesEntry{
		{Kind: rule.KindAccept, What: rulework.RuleDemoted, At: day(5)},
		{Kind: rule.KindAccept, What: rulework.RuleDemoted, At: day(3)},
		{Kind: rule.KindAccept, What: rulework.RuleResumed, At: day(2)},
		{Kind: rule.KindSeat, What: rulework.RuleDemoted, At: day(1)},
	}}
	assert.True(t, j.LastDemoted(rule.KindAccept).Equal(day(3)))
	assert.True(t, rulework.RulesJournal{}.LastDemoted(rule.KindAccept).IsZero())

	tallies := rulework.RuleReports(items, crew.Rules{}, j, rule.KindAccept, time.Time{}, now)
	require.Len(t, tallies, 1)
	assert.Equal(t, 3, tallies[0].Days)
	assert.False(t, tallies[0].Ready)
}
