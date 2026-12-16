package cmd

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ruling"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/criteria"
	"github.com/iamnikolie/zmina/internal/host"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/loophost"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errTakeStopped = errors.New("the process died here")

// stopAt is a ruleFault that stops a take once, at step.
func stopAt(step string) func(string) error {
	fired := false

	return func(s string) error {
		if s != step || fired {
			return nil
		}

		fired = true

		return errTakeStopped
	}
}

// passStopped runs a pass of the rules on a whose take stops at step; the pass itself goes on, as the next one would.
func passStopped(t *testing.T, a *app, step string) {
	t.Helper()

	a.RuleFault = stopAt(step)

	lines, err := ruling.Pass(context.Background(), a.wired())
	require.NoError(t, err)
	assert.Contains(t, strings.Join(lines, "\n"), "the process died here", "the take stopped at "+step)
}

func openIntents(t *testing.T, file string) int {
	t.Helper()

	return len(rulework.ReadRulesJournal(mustCrew(t, file)).OpenIntents())
}

// The seat rule set instances: and stopped before its record: the next pass finds the crew file as the intent says, closes the
// ask by the rule, adds the owner's one item and the seat to take back; a pass after adds nothing.
func TestRuleSeatStoppedAfterItsEffectIsRecorded(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "")

	file := seatRuleCrew(t)

	_, _, err := zm(t, file, "rules", "set", "seat", "on")
	require.NoError(t, err)

	_, _, err = zm(t, file, "todo", "add", "--rule", "seat", "--task", "T-2", "--from", "dev")
	require.NoError(t, err)

	var out bytes.Buffer

	a := &app{App: &cli.App{Out: &out, Err: &out, CrewFile: file, RuleHost: &rulework.RuleHost{
		Figures: func() host.Memory { return host.Memory{OS: "darwin", Level: 1} },
		RSS:     func(int) (int64, bool) { return 0, false },
	}}}

	passStopped(t, a, "effect")

	assert.Equal(t, 3, mustCrew(t, file).Roles["dev"].Instances, "the effect is there")
	assert.True(t, ruleAskOf(t, file, "A-1").Open())
	assert.Equal(t, 1, askCount(t, file), "no record yet")
	assert.Empty(t, rulework.ReadRulesJournal(mustCrew(t, file)).SeatsOut())
	assert.Equal(t, 1, openIntents(t, file))

	seatRulePass(t, file, host.Memory{OS: "darwin", Level: 1})

	closed := ruleAskOf(t, file, "A-1")
	assert.Equal(t, asks.Yes, closed.State)
	assert.Equal(t, "rule seat v1", closed.ClosedBy)

	item := ruleAskOf(t, file, "A-2")
	assert.Equal(t, asks.Decided, item.Kind)
	assert.Equal(t, "A-1", item.Rule.Of)
	assert.Len(t, rulework.ReadRulesJournal(mustCrew(t, file)).SeatsOut(), 1, "the seat to take back is kept")
	assert.Zero(t, openIntents(t, file))
	assert.Contains(t, loopEvents(t, file), "rule-recovered")

	seatRulePass(t, file, host.Memory{OS: "darwin", Level: 1})
	assert.Equal(t, 2, askCount(t, file))
	assert.Len(t, rulework.ReadRulesJournal(mustCrew(t, file)).SeatsOut(), 1)
	assert.Equal(t, 3, mustCrew(t, file).Roles["dev"].Instances)
}

// A meaning rule closed the ask and stopped before the owner's sample: the next pass adds it, once.
func TestCriteriaRuleStoppedAfterItsEffectIsRecorded(t *testing.T) {
	file := cardsCrew(t, "on")
	draft := cardDraft(t, "acme.md", "A card about acme, from the acme wiki.\n")

	_, _, err := zm(t, file, "todo", "add", "--rule", "criteria:card", "--draft", draft, "--from", "dev")
	require.NoError(t, err)

	var out bytes.Buffer

	passStopped(t, &app{App: &cli.App{Out: &out, Err: &out, CrewFile: file, Checker: func(context.Context, criteria.Run) (criteria.Reply, error) {
		return criteria.Reply{Answer: []byte(cardsPass)}, nil
	}}}, "effect")

	assert.Equal(t, asks.Yes, ruleAskOf(t, file, "A-1").State)
	assert.Equal(t, 1, askCount(t, file), "no sample yet")
	assert.Equal(t, 1, openIntents(t, file))

	rulesPassCheck(t, file, cardsPass, nil)

	sample := ruleAskOf(t, file, "A-2")
	assert.True(t, sample.Rule.Sampled())
	assert.Equal(t, "A-1", sample.Rule.Of)
	assert.Contains(t, sample.Title, "(no. 1)")
	assert.Zero(t, openIntents(t, file))

	rulesPassCheck(t, file, cardsPass, nil)
	assert.Equal(t, 2, askCount(t, file))
}

func acceptOnCrew(t *testing.T) (string, *app) {
	t.Helper()
	t.Setenv("CODEX_THREAD_ID", "")

	file := ruleCrew(t, "shadow", task.VerdictAccept)

	_, _, err := zm(t, file, "rules", "set", "accept", "on")
	require.NoError(t, err)

	_, _, err = zm(t, file, "todo", "add", "--rule", "accept", "--task", "T-1", "--from", "dev")
	require.NoError(t, err)

	var out bytes.Buffer

	return file, &app{App: &cli.App{Out: &out, Err: &out, CrewFile: file, RuleEnvFor: func(c *crew.Crew) loop.Env {
		return &testLoopEnv{Env: &loophost.Env{C: c, Env: os.Environ(), Tmp: t.TempDir()}}
	}}}
}

// The accept rule moved main and stopped before its record: the next pass finds the merge in main and writes the task's merge,
// closes the ask by the rule and adds the owner's item.
func TestRuleAcceptStoppedAfterItsEffectIsRecorded(t *testing.T) {
	file, a := acceptOnCrew(t)
	before := mainOf(t, file)

	passStopped(t, a, "effect")

	after := mainOf(t, file)
	assert.NotEqual(t, before, after, "main moved")
	assert.True(t, ruleAskOf(t, file, "A-1").Open())
	assert.Nil(t, afterMergeTask(t, file, "T-1").Loop)
	assert.Equal(t, 1, askCount(t, file))

	rulesPassFake(t, file)

	closed := ruleAskOf(t, file, "A-1")
	assert.Equal(t, asks.Yes, closed.State)
	assert.Equal(t, "rule accept v1", closed.ClosedBy)

	tk := afterMergeTask(t, file, "T-1")
	require.NotNil(t, tk.Loop)
	assert.Equal(t, after, tk.Loop.Merge)
	assert.Equal(t, "A-1", ruleAskOf(t, file, "A-2").Rule.Of)
	assert.Equal(t, after, mainOf(t, file), "main is not moved again")
	assert.Zero(t, openIntents(t, file))

	rulesPassFake(t, file)
	assert.Equal(t, 2, askCount(t, file))
}

// The accept rule kept its intent and stopped before it moved main: the next pass finds main without the merge, ends the take as
// not taken and leaves the ask to whoever answers it.
func TestRuleAcceptStoppedBeforeItsEffectIsNotTaken(t *testing.T) {
	file, a := acceptOnCrew(t)
	before := mainOf(t, file)

	passStopped(t, a, "before")
	assert.Equal(t, 1, openIntents(t, file))

	rulesPassFake(t, file)

	assert.Equal(t, before, mainOf(t, file))
	assert.True(t, ruleAskOf(t, file, "A-1").Open())
	assert.Equal(t, 1, askCount(t, file))
	assert.Zero(t, openIntents(t, file))
	assert.Contains(t, loopEvents(t, file), "rule-not-taken")
}

// The crew-sync rule closed the ask and stopped before the push's result came back: the push is never sent again; the owner's item
// says it may have gone.
func TestRuleCrewSyncStoppedBeforeItsResultIsNotSentAgain(t *testing.T) {
	w := syncOnWorld(t, nil)
	id := w.syncAsk()

	there := w.betaSum()

	var out bytes.Buffer

	passStopped(t, &app{App: &cli.App{Out: &out, Err: &out, CrewFile: w.file, PushTransport: w}}, "effect")

	a := w.askOf(id)
	assert.Equal(t, asks.Yes, a.State)
	assert.Equal(t, asks.ActionPushing, a.Action.Result)
	assert.Equal(t, there, w.betaSum(), "the pass stopped before the push")

	w.syncPass()

	a = w.askOf(id)
	assert.True(t, strings.HasPrefix(a.Action.Result, "result unknown"), a.Action.Result)
	assert.Equal(t, there, w.betaSum(), "never sent again")

	item := w.askOf("A-2")
	assert.Equal(t, asks.Decided, item.Kind)
	assert.Equal(t, id, item.Rule.Of)
	assert.Contains(t, item.Title, "unknown")
	assert.Zero(t, openIntents(t, w.file))

	w.syncPass()
	assert.Equal(t, 2, askCount(t, w.file))
}

// A seat take that stopped after its effect, with the number set again by a person meanwhile: the number is his, not the rule's.
// The take ends not taken, the ask waits for its answer, and no instance is kept to take back.
func TestRuleSeatRecoveryLeavesANumberAPersonSet(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "")

	file := seatRuleCrew(t)

	_, _, err := zm(t, file, "rules", "set", "seat", "on")
	require.NoError(t, err)

	_, _, err = zm(t, file, "todo", "add", "--rule", "seat", "--task", "T-2", "--from", "dev")
	require.NoError(t, err)

	var out bytes.Buffer

	a := &app{App: &cli.App{Out: &out, Err: &out, CrewFile: file, RuleHost: &rulework.RuleHost{
		Figures: func() host.Memory { return host.Memory{OS: "darwin", Level: 1} },
		RSS:     func(int) (int64, bool) { return 0, false },
	}}}

	passStopped(t, a, "effect")
	require.Equal(t, 3, mustCrew(t, file).Roles["dev"].Instances)

	for _, n := range []string{"2", "3"} {
		_, _, err = zm(t, file, "seat", "set", "dev", "instances="+n)
		require.NoError(t, err)
	}

	seatRulePass(t, file, host.Memory{OS: "darwin", Level: 1})

	assert.True(t, ruleAskOf(t, file, "A-1").Open(), "the ask waits for its answer")
	assert.Equal(t, 1, askCount(t, file), "no item of the rule's")
	assert.Empty(t, rulework.ReadRulesJournal(mustCrew(t, file)).SeatsOut(), "nothing to take back")
	assert.Zero(t, openIntents(t, file))
	assert.Contains(t, loopEvents(t, file), "was not written by rule seat v1 for A-1")
}
