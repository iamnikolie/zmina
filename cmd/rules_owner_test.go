package cmd

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/task"
)

// rewriteBy writes the crew file with old replaced by new, as a command of who would (crew history, by who).
func rewriteBy(t *testing.T, file, who, old, new string) {
	t.Helper()

	raw, err := os.ReadFile(file)
	require.NoError(t, err)

	next := strings.Replace(string(raw), old, new, 1)
	require.NotEqual(t, string(raw), next, "%q is not in the file", old)

	_, err = mustCrew(t, file).History().Commit(file, []byte(next), who, "zmina crew pull node1")
	require.NoError(t, err)
}

// rules.seat.max is the owner's as the seat's mode is: a max a role raised reads the kind as shadow until his command takes it, and
// his command says the max it takes.
func TestRuleSeatMaxRaisedByARoleReadsAsShadow(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "")

	file := seatRuleCrew(t)

	_, _, err := zm(t, file, "rules", "set", "seat", "on")
	require.NoError(t, err)
	require.Equal(t, crew.RuleOn, rulework.ReadRule(mustCrew(t, file), rule.KindSeat).Mode)

	rewriteBy(t, file, "dev", "max: 3", "max: 9")

	c := mustCrew(t, file)
	require.Equal(t, 9, c.Rules.SeatMax())

	r := rulework.ReadRule(c, rule.KindSeat)
	assert.Equal(t, crew.RuleShadow, r.Mode)
	assert.Contains(t, r.Why, "by dev")

	out, _, err := zm(t, file, "rules", "set", "seat", "on")
	require.NoError(t, err)
	assert.Contains(t, out, "seat max 9")
	assert.Equal(t, crew.RuleOn, rulework.ReadRule(mustCrew(t, file), rule.KindSeat).Mode)
}

// rules.pings acts only as the owner's hand last wrote it: raised by a role it reads as 0, every sample a look for his digest, and
// doctor says so; his command over the same number makes it his.
func TestRulePingsRaisedByARoleReadsAsNone(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "")

	file := ruleCrew(t, "shadow", task.VerdictAccept)

	_, _, err := zm(t, file, "rules", "set", "pings", "2")
	require.NoError(t, err)

	n, why := rulework.RulePings(mustCrew(t, file))
	assert.Equal(t, 2, n)
	assert.Empty(t, why)

	rewriteBy(t, file, "dev", "pings: 2", "pings: 9")

	n, why = rulework.RulePings(mustCrew(t, file))
	assert.Equal(t, 0, n)
	assert.Contains(t, why, "by dev")

	out, _, _ := zm(t, file, "doctor")
	assert.Contains(t, out, "rules: pings 9 in the file, read as 0")

	_, _, err = zm(t, file, "rules", "set", "pings", "9")
	require.NoError(t, err)

	n, why = rulework.RulePings(mustCrew(t, file))
	assert.Equal(t, 9, n, why)
}

// A crew loaded before the owner set a kind off (a rule's last step waiting for the state lock) does not read it as on: the mode is
// the file's now, the same bytes the history is asked about.
func TestReadRuleTakesTheModeFromTheFileNow(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "")

	file := ruleCrew(t, "shadow", task.VerdictAccept)

	_, _, err := zm(t, file, "rules", "set", "accept", "on")
	require.NoError(t, err)

	stale := mustCrew(t, file)
	require.Equal(t, crew.RuleOn, rulework.ReadRule(stale, rule.KindAccept).Mode)

	_, _, err = zm(t, file, "rules", "set", "accept", "off")
	require.NoError(t, err)

	r := rulework.ReadRule(stale, rule.KindAccept)
	assert.Equal(t, crew.RuleOff, r.Mode, "the owner's off wins over the crew loaded before it")
	assert.Equal(t, crew.RuleOff, r.File)
}

// The review's verdict counts only from the review's own seat: the author closing its own review with an accept (a role with no lead
// may close another's task) fails the reviewer fact, whoever the review was given to.
func TestRuleAcceptReviewClosedByTheAuthorFails(t *testing.T) {
	file := ruleCrew(t, "shadow", task.VerdictAccept)

	store := cli.TaskStore(mustCrew(t, file))
	rev, err := store.Get("T-2")
	require.NoError(t, err)

	rev.Closed.By = "dev"
	require.NoError(t, store.Put(rev))

	_, _, err = zm(t, file, "todo", "add", "--rule", "accept", "--task", "t-1", "--from", "dev")
	require.NoError(t, err)

	rulesPassFake(t, file)

	a := ruleAskOf(t, file, "A-1")
	require.True(t, a.Rule.Gathered())
	assert.NotEqual(t, asks.AnswerYes, a.Rule.Answer)

	var reviewer *asks.Fact

	for i := range a.Rule.Facts {
		if a.Rule.Facts[i].Name == "reviewer" {
			reviewer = &a.Rule.Facts[i]
		}
	}

	require.NotNil(t, reviewer)
	assert.False(t, reviewer.Held)
	assert.Equal(t, "dev", reviewer.Got)
}

// The accept rule's gate runs the crew's own done_check on the merge with main, never make verify on the crew's machine; a crew with
// no done_check has no check a rule may trust, and the verify fact fails to the owner.
func TestRuleAcceptGateRunsTheCrewsDoneCheck(t *testing.T) {
	gather := func(t *testing.T, file string) (asks.Ask, *testLoopEnv) {
		t.Helper()

		_, _, err := zm(t, file, "todo", "add", "--rule", "accept", "--task", "t-1", "--from", "dev")
		require.NoError(t, err)

		env := &testLoopEnv{}
		rulesPassWith(t, file, env)

		return ruleAskOf(t, file, "A-1"), env
	}

	t.Run("done_check", func(t *testing.T) {
		a, env := gather(t, ruleCrew(t, "shadow", task.VerdictAccept))

		assert.Equal(t, asks.AnswerYes, a.Rule.Answer, "%+v", a.Rule.Facts)
		assert.Equal(t, []string{"make check"}, env.checked)
		assert.Empty(t, env.made, "no make verify")
		assert.Equal(t, "passed", factOf(t, a.Rule, "verify").Got)
	})

	t.Run("none", func(t *testing.T) {
		file := ruleCrew(t, "shadow", task.VerdictAccept)
		rewriteBy(t, file, "hand", "done_check: \"make check\"\n", "")

		a, env := gather(t, file)

		assert.Equal(t, asks.AnswerOwner, a.Rule.Answer)
		assert.Empty(t, env.checked)
		assert.Empty(t, env.made, "no make verify in its place")

		f := factOf(t, a.Rule, "verify")
		assert.False(t, f.Held)
		assert.Equal(t, "no done_check in the crew file", f.Got)
	})
}
