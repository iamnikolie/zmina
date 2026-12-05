package asks

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAgreement(t *testing.T) {
	assert.Equal(t, RuleAgree, Agreement(AnswerYes, true))
	assert.Equal(t, RuleFalseYes, Agreement(AnswerYes, false))
	assert.Equal(t, RuleMissed, Agreement(AnswerOwner, true))
	assert.Equal(t, RuleAgree, Agreement(AnswerOwner, false))
}

// A shadow rule's verdict is hidden while the ask is open; the first answer is compared with it, a close zmina makes itself
// is not, and a verdict that came after the answer is compared with that answer.
func TestRuleShadowCompare(t *testing.T) {
	s := &Store{Dir: filepath.Join(t.TempDir(), "asks")}
	now := time.Date(2026, 10, 29, 14, 0, 0, 0, time.UTC)

	add := func(answer string) Ask {
		t.Helper()

		a, err := s.Add(Ask{Kind: Decision, Text: "merge T-1?", Rec: "merge", Task: "T-1",
			Rule: &Rule{Kind: "accept", Version: 1, Answer: answer, Mode: RuleShadow}}, now)
		require.NoError(t, err)

		return a
	}

	yes := add(AnswerYes)
	assert.True(t, yes.RuleHidden(), "open in shadow: hidden")

	got, err := s.CloseBy(yes.ID, Answered, "not now", "owner", now)
	require.NoError(t, err)
	assert.False(t, got.RuleHidden(), "answered: shown")
	assert.Equal(t, RuleFalseYes, got.Rule.Agreed)

	owner := add(AnswerOwner)
	got, err = s.CloseBy(owner.ID, Yes, "", "role lead", now)
	require.NoError(t, err)
	assert.Equal(t, RuleMissed, got.Rule.Agreed, "a lead's answer is the decider's too")

	twin := add(AnswerYes)
	got, err = s.Close(twin.ID, Done, "zmina closed it", now)
	require.NoError(t, err)
	assert.Empty(t, got.Rule.Agreed, "zmina's own close answers nothing")

	late := add("")
	assert.False(t, late.Rule.Gathered())
	got, err = s.CloseBy(late.ID, Yes, "", "owner", now)
	require.NoError(t, err)
	assert.Empty(t, got.Rule.Agreed, "no verdict yet: nothing to compare")

	got.Rule.Answer = AnswerYes
	got.Settle()
	assert.Equal(t, RuleAgree, got.Rule.Agreed)
}

// A decided item is its role's answer, taken: compared once the rule ran; the owner's redo replaces it, his fine does not.
func TestRuleShadowDecided(t *testing.T) {
	s := &Store{Dir: filepath.Join(t.TempDir(), "asks")}
	now := time.Date(2026, 10, 29, 14, 0, 0, 0, time.UTC)

	add := func(answer string) Ask {
		t.Helper()

		a, err := s.Add(Ask{Kind: Decided, Text: "merged T-1", Reason: "reviewed", Task: "T-1",
			Rule: &Rule{Kind: "accept", Version: 1, Answer: answer, Mode: RuleShadow}}, now)
		require.NoError(t, err)

		return a
	}

	missed := add(AnswerOwner)
	missed.Settle()
	assert.Equal(t, RuleMissed, missed.Rule.Agreed, "the role took it, the rule said owner")
	assert.True(t, missed.RuleHidden(), "open: still hidden")
	require.NoError(t, s.Put(missed))

	got, err := s.CloseBy(missed.ID, Answered, "undo the merge", "owner", now)
	require.NoError(t, err)
	assert.Equal(t, RuleAgree, got.Rule.Agreed, "his redo replaces the role's answer")

	fine := add(AnswerYes)
	fine.Settle()
	require.NoError(t, s.Put(fine))
	got, err = s.CloseBy(fine.ID, Done, "", "owner", now)
	require.NoError(t, err)
	assert.Equal(t, RuleAgree, got.Rule.Agreed)
}
