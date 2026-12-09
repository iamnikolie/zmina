package shift

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	plaintext "github.com/iamnikolie/zmina/internal/plain"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
)

// A step and a review of a work are given its done check line by line once zmina split it, and only while the done check
// reads as it did then.
func TestAStepAndItsReviewAreGivenTheWorksDoneCheckLineByLine(t *testing.T) {
	s, _, _, _ := fixture(t)

	ws := &work.Store{Dir: s.Crew.Layout().Works()}
	w, err := ws.Add(work.Work{Title: "Old branches go away", Why: "asked", DoneWhen: "a closed work leaves no branch"}, time.Now())
	require.NoError(t, err)

	step := task.Task{ID: "T-1", Role: "designer", Asked: "x", Works: []string{w.ID}}
	review := task.Task{ID: "T-2", Role: "designer", Asked: "y", Works: []string{w.ID}, Review: &task.Review{Of: "T-1"}}

	p, err := s.TaskPacket("designer", step)
	require.NoError(t, err)
	assert.NotContains(t, p.Instructions, "line by line", "not split yet")

	require.NoError(t, plaintext.In(s.Crew.StateDir()).Put(plaintext.Entry{Kind: plaintext.Work, ID: w.ID, DoneWhen: w.DoneWhen,
		Checks: []plaintext.Check{{EARS: "When a work closes, zmina shall remove its branches.", How: "a test of the sweep"}}}))

	p, err = s.TaskPacket("designer", step)
	require.NoError(t, err)
	assert.Contains(t, p.Instructions, "line by line: 1) When a work closes, zmina shall remove its branches. [checked by: a test of the sweep]")

	p, err = s.TaskPacket("designer", review)
	require.NoError(t, err)
	assert.Contains(t, p.Instructions, "Say which of these lines the change meets")

	w.DoneWhen = "every branch has a work"
	require.NoError(t, ws.Put(w))

	p, err = s.TaskPacket("designer", step)
	require.NoError(t, err)
	assert.NotContains(t, p.Instructions, "line by line", "the done check changed: the old lines are not given")
}
