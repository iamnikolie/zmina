package cmd

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/rulework"
)

// shadowItem is a typed accept ask in shadow, created at, that the rule gave answer on and that compared as agreed ("" for not
// yet): by default a decided item its role took (a role's baseline).
func shadowItem(n int, at time.Time, answer, agreed string) asks.Ask {
	return asks.Ask{ID: fmt.Sprintf("A-%d", n), Kind: asks.Decided, Role: "dev", Task: "T-1", Text: "took it", State: asks.Open,
		Created: at, Updated: at, Rule: &asks.Rule{Kind: "accept", Version: 1, Answer: answer, Mode: asks.RuleShadow, At: at,
			Agreed: agreed}}
}

// ownerAnswered makes it a decision the owner answered: yes takes it.
func ownerAnswered(a asks.Ask, st asks.State) asks.Ask {
	a.Kind, a.State = asks.Decision, st
	if st != asks.Open {
		a.ClosedBy = "owner"
	}

	return a
}

func TestRuleReportCountsAndJudges(t *testing.T) {
	now := time.Date(2026, 6, 20, 12, 0, 0, 0, time.UTC)
	day := func(n int) time.Time { return now.Add(-time.Duration(n) * 24 * time.Hour) }

	// ten agreeing answers over eight days: five decided items a role took, five decisions the owner answered
	agreeing := func() []asks.Ask {
		var items []asks.Ask
		for i := range 10 {
			it := shadowItem(i+1, day(8-i/2), asks.AnswerYes, asks.RuleAgree)
			if i%2 == 1 {
				it = ownerAnswered(it, asks.Yes)
			}

			items = append(items, it)
		}

		return items
	}

	t.Run("ready", func(t *testing.T) {
		r := rulework.RuleReport(agreeing(), "accept", crew.RuleShadow, time.Time{}, now, time.Time{})
		assert.Equal(t, 10, r.Asks)
		assert.Equal(t, 10, r.Answered)
		assert.Equal(t, 10, r.Agree)
		assert.Equal(t, 5, r.ByOwner)
		assert.Equal(t, 5, r.ByRole)
		assert.Equal(t, 8, r.Days)
		assert.True(t, r.Ready, r.Why)
	})

	t.Run("a false yes", func(t *testing.T) {
		items := append(agreeing(), ownerAnswered(shadowItem(11, day(1), asks.AnswerYes, asks.RuleFalseYes), asks.Answered))
		r := rulework.RuleReport(items, "accept", crew.RuleShadow, time.Time{}, now, time.Time{})
		assert.False(t, r.Ready)
		assert.Equal(t, []string{"1 false-yes, needs none"}, r.Why)
	})

	t.Run("missed over a fifth", func(t *testing.T) {
		items := agreeing()
		for i := range 3 {
			items = append(items, shadowItem(20+i, day(2), asks.AnswerOwner, asks.RuleMissed))
		}

		r := rulework.RuleReport(items, "accept", crew.RuleShadow, time.Time{}, now, time.Time{})
		assert.Equal(t, 3, r.Missed)
		assert.Equal(t, []string{"3 of 13 missed, needs at most 20%"}, r.Why)

		items = append(agreeing(), shadowItem(20, day(2), asks.AnswerOwner, asks.RuleMissed))
		r = rulework.RuleReport(items, "accept", crew.RuleShadow, time.Time{}, now, time.Time{})
		assert.True(t, r.Ready, "1 of 11 is within a fifth: %v", r.Why)
	})

	t.Run("too young, too few", func(t *testing.T) {
		r := rulework.RuleReport(agreeing()[6:], "accept", crew.RuleShadow, time.Time{}, now, time.Time{})
		assert.Equal(t, []string{"4 answered, needs 10", "5 days in shadow, needs 7"}, r.Why)
	})

	t.Run("thin after three weeks", func(t *testing.T) {
		items := []asks.Ask{shadowItem(1, day(22), asks.AnswerYes, asks.RuleAgree), shadowItem(2, day(3), asks.AnswerYes, asks.RuleAgree)}
		r := rulework.RuleReport(items, "accept", crew.RuleShadow, time.Time{}, now, time.Time{})
		assert.Equal(t, []string{"not enough: 2 answered in 22 days, stays in shadow"}, r.Why)
	})

	t.Run("since", func(t *testing.T) {
		r := rulework.RuleReport(agreeing(), "accept", crew.RuleShadow, day(5), now, time.Time{})
		assert.Equal(t, 4, r.Asks, "the asks of the last five days")
	})

	t.Run("open, unanswered, other kinds, looks and the rest are not counted as answers", func(t *testing.T) {
		waiting := shadowItem(1, day(2), "", "") // the rule has not run
		openAsk := ownerAnswered(shadowItem(2, day(2), asks.AnswerYes, ""), asks.Open)
		answeredUngathered := ownerAnswered(shadowItem(3, day(2), "", ""), asks.Yes)
		lapsed := shadowItem(4, day(2), asks.AnswerYes, "")
		lapsed.Kind, lapsed.State, lapsed.Passed = asks.Decision, asks.Yes, day(1)
		otherKind := shadowItem(5, day(2), asks.AnswerYes, asks.RuleAgree)
		otherKind.Rule.Kind = "seat"
		notShadow := shadowItem(6, day(2), asks.AnswerYes, asks.RuleAgree)
		notShadow.Rule.Mode = ""
		plain := asks.Ask{ID: "A-7", Kind: asks.Decision, State: asks.Yes, ClosedBy: "owner", Created: day(2)}

		r := rulework.RuleReport([]asks.Ask{waiting, openAsk, answeredUngathered, lapsed, otherKind, notShadow, plain}, "accept",
			crew.RuleShadow, time.Time{}, now, time.Time{})
		assert.Equal(t, 4, r.Asks)
		assert.Equal(t, 0, r.Answered)
		assert.Equal(t, 3, r.Open)
		assert.Equal(t, 1, r.Unanswered)
	})

	t.Run("looks", func(t *testing.T) {
		// a role took it, the rule said owner: missed, and a look waits for the owner
		item := shadowItem(1, day(3), asks.AnswerOwner, asks.RuleMissed)
		item.Rule.Look = "A-2"
		lookOf := func(st asks.State, agreed string) asks.Ask {
			l := shadowItem(2, day(3), asks.AnswerOwner, agreed)
			l.Kind, l.Class, l.State, l.Rule.Of = asks.Decision, asks.Look, st, "A-1"
			if st != asks.Open {
				l.ClosedBy = "owner"
			}

			return l
		}
		look := lookOf(asks.Open, "")

		r := rulework.RuleReport([]asks.Ask{item, look}, "accept", crew.RuleShadow, time.Time{}, now, time.Time{})
		assert.Equal(t, 1, r.Asks, "the look is not an ask of its own")
		assert.Equal(t, 1, r.ByRole)
		assert.Equal(t, 1, r.LooksOpen)
		assert.Contains(t, r.Why, "1 look for the owner still open: his answer is the baseline")

		// he answered the look: his answer is the item's baseline (carried to it)
		answered := lookOf(asks.Answered, asks.RuleAgree)
		item.Rule.Agreed = asks.RuleAgree
		r = rulework.RuleReport([]asks.Ask{item, answered}, "accept", crew.RuleShadow, time.Time{}, now, time.Time{})
		assert.Equal(t, 1, r.ByOwner)
		assert.Equal(t, 0, r.LooksOpen)

		// he redid the item instead, and the look stays open: his redo is the baseline, the look counts for nothing
		redone := shadowItem(1, day(3), asks.AnswerOwner, asks.RuleAgree)
		redone.State, redone.Rule.Look = asks.Answered, "A-2"
		r = rulework.RuleReport([]asks.Ask{redone, look}, "accept", crew.RuleShadow, time.Time{}, now, time.Time{})
		assert.Equal(t, 1, r.ByOwner)
		assert.Equal(t, 0, r.LooksOpen)
	})

	t.Run("no shadow data", func(t *testing.T) {
		r := rulework.RuleReport(nil, "accept", crew.RuleOff, time.Time{}, now, time.Time{})
		assert.False(t, r.Ready)
		assert.Equal(t, []string{"no shadow data"}, r.Why)
		assert.Equal(t, "accept (off): no shadow data\n", r.Line())
	})
}

func TestRulesReportCommand(t *testing.T) {
	file := testCrew(t, "  dev:\n    boot: hi\nrules: {accept: shadow}\n")

	out, _, err := zm(t, file, "rules", "report")
	require.NoError(t, err)
	assert.Equal(t, "accept (shadow): no shadow data\n", out)

	_, _, err = zm(t, file, "rules", "report", "--kind", "nope")
	require.ErrorContains(t, err, "--kind nope: no such kind")

	store := cli.AskStore(mustCrew(t, file))
	now := time.Now()

	for i := range 10 {
		it := shadowItem(i+1, now.Add(-time.Duration(8*24-i)*time.Hour), asks.AnswerYes, asks.RuleAgree)
		require.NoError(t, store.Put(it))
	}

	require.NoError(t, store.Put(ownerAnswered(shadowItem(11, now.Add(-time.Hour), asks.AnswerYes, asks.RuleFalseYes),
		asks.Answered)))

	out, _, err = zm(t, file, "rules", "report")
	require.NoError(t, err)
	assert.Contains(t, out, "accept (shadow): 11 asks, 11 answered: 10 agree, 1 false-yes, 0 missed; 0 open · baselines: 1 the owner's, 10 a role's")
	assert.Contains(t, out, "  not ready: 1 false-yes, needs none\n")

	out, _, err = zm(t, file, "rules", "report", "--kind", "accept", "--since", "2d", "--json")
	require.NoError(t, err)

	var got struct {
		Kinds []rulework.RuleTally `json:"kinds"`
	}

	require.NoError(t, json.Unmarshal([]byte(out), &got))
	require.Len(t, got.Kinds, 1)
	assert.Equal(t, 1, got.Kinds[0].Asks)
	assert.Equal(t, 1, got.Kinds[0].FalseYes)
	assert.False(t, got.Kinds[0].Ready)

	require.NoError(t, store.Put(ownerAnswered(shadowItem(11, now.Add(-time.Hour), asks.AnswerYes, asks.RuleAgree), asks.Yes)))

	out, _, err = zm(t, file, "rules", "report")
	require.NoError(t, err)
	assert.Contains(t, out, "  ready: the owner may set it on in the crew file\n")
}

func TestRulesReportWithNoKindSet(t *testing.T) {
	file := testCrew(t, "  dev:\n    boot: hi\n")

	out, _, err := zm(t, file, "rules", "report")
	require.NoError(t, err)
	assert.Equal(t, "rules: no shadow data (the crew file sets no kind and no typed ask ran in shadow)\n", out)

	out, _, err = zm(t, file, "rules", "report", "--json")
	require.NoError(t, err)
	assert.JSONEq(t, `{"kinds":[]}`, out)
}
