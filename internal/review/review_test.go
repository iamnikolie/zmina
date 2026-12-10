package review

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/task"
)

// The reviewer is told a gate that found nothing to check as unchecked, never as passed.
func TestTheReviewPacketSaysAGateThatCheckedNothing(t *testing.T) {
	of := task.Task{ID: "T-1", Role: "dev", Result: &record.Ref{}}

	of.Closed = &task.Closure{Check: &donecheck.Result{Run: "gate", Kind: donecheck.KindNothing, Exit: 78, Commit: "abcdef01"}}
	text := Asked(Text{Of: of, Round: 1, Rounds: 2})
	assert.NotContains(t, text, "check passed")
	assert.Contains(t, text, "Unchecked: its check found nothing to check at abcdef01 (exit 78): gate.")

	of.Closed = &task.Closure{Check: &donecheck.Result{Run: "gate", Commit: "abcdef01"}}
	assert.Contains(t, Asked(Text{Of: of, Round: 1, Rounds: 2}), "Its check passed at abcdef01: gate.")
}
