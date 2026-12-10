package review

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/findings"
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

// The accept's instruction says how minor findings are written so that zmina parks them: a note that only counts them parks nothing.
// A packet is the same whether or not the review verifies its rejects.
func TestTheReviewPacketTellsHowToWriteMinorFindings(t *testing.T) {
	of := task.Task{ID: "T-1", Role: "dev"}

	for _, verify := range []bool{false, true} {
		text := Asked(Text{Of: of, ID: "T-2", Crew: "zmina", Round: 1, Rounds: 2, Verify: verify})
		assert.Contains(t, text, "--verdict accept --note")
		assert.Contains(t, text, "with minor findings, write each as its own line: "+findings.MinorForm)
		assert.Contains(t, text, "in the note, or in the result if you give one")
		assert.Contains(t, text, `a note that only says "1 minor deferred" parks nothing`)
	}
}
