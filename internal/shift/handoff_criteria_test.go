package shift

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
)

// A task without criteria gets the packet instructions it always had, word for word; one with criteria gets the
// same text with what done means between the shape's request and the report rule, and carries them in its task.
func TestTaskPacketCarriesCriteria(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	path := shellWord(f.s.Crew.Path)

	r, err := f.s.Role("designer")
	require.NoError(t, err)

	request := f.s.Crew.HandoffFor(r).Request("checkpoint or result")
	require.Contains(t, request, "- summary: ")

	head := fmt.Sprintf("Read repository instructions. Run zmina --crew %s task show T-1 and confirm this task is still assigned to "+
		"designer; use the latest note before working.\n", path)
	tail := fmt.Sprintf("When done, save it with zmina --crew %s task result T-1 --file <json>: that tells the dispatcher, "+
		"with the gist and the command that shows it. Send the dispatcher no message of your own about the result: "+
		"it would hear it twice.\n", path)

	plain, err := f.s.TaskPacket("designer", task.Task{ID: "T-1", Role: "designer", Asked: "x"})
	require.NoError(t, err)
	assert.Equal(t, head+request+tail, plain.Instructions, "no criteria: the packet text is unchanged")
	assert.Empty(t, plain.Task.Criteria)

	with, err := f.s.TaskPacket("designer", task.Task{ID: "T-1", Role: "designer", Asked: "x",
		Criteria: []string{"tests pass", "the flag is in skill.md"}})
	require.NoError(t, err)
	assert.Equal(t, head+request+
		"Done means every criterion below holds; in your result say for each whether it holds and how you checked.\n"+
		"1. tests pass\n"+
		"2. the flag is in skill.md\n"+tail, with.Instructions)
	assert.Equal(t, []string{"tests pass", "the flag is in skill.md"}, with.Task.Criteria)
}

// The seat of a review of a whole branch is told what it reviews, the head the branch had when filed, and how it closes it; a
// review of a task gets no such line.
func TestTaskPacketSaysWhatABranchReviewIsOf(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	path := shellWord(f.s.Crew.Path)

	of, err := f.s.TaskPacket("designer", task.Task{ID: "T-2", Role: "designer", Asked: "x", Review: &task.Review{Of: "T-1", Round: 1}})
	require.NoError(t, err)
	assert.NotContains(t, of.Instructions, "whole branch")

	branch, err := f.s.TaskPacket("designer", task.Task{ID: "T-3", Role: "designer", Asked: "x",
		Review: &task.Review{Branch: "next", Head: "3333333333333333333333333333333333333333", Round: 1}})
	require.NoError(t, err)
	assert.Contains(t, branch.Instructions, "This is a review of the whole branch next at 3333333333333333333333333333333333333333")
	assert.Contains(t, branch.Instructions, fmt.Sprintf("zmina --crew %s task done T-3 --verdict accept|reject", path))
}

// The seat of a step of a work is told the work and that the step closes with its result; a task of no work and a review
// get no such line.
func TestTaskPacketSaysWhatWorkAStepIsOf(t *testing.T) {
	f := fixtureWith(t, crewYAML)

	_, err := (&work.Store{Dir: f.s.Crew.Layout().Works()}).Add(work.Work{Title: "A new release is out", Why: "w",
		DoneWhen: "the page lists it"}, time.Now())
	require.NoError(t, err)

	step, err := f.s.TaskPacket("designer", task.Task{ID: "T-1", Role: "designer", Asked: "x", Works: []string{"W-1"}})
	require.NoError(t, err)
	assert.Contains(t, step.Instructions, `This task is a step of the work W-1 "A new release is out" (done when: the page lists it).`)
	assert.Contains(t, step.Instructions, "zmina work new --parent W-1")

	plain, err := f.s.TaskPacket("designer", task.Task{ID: "T-1", Role: "designer", Asked: "x"})
	require.NoError(t, err)
	assert.NotContains(t, plain.Instructions, "step of the work")

	rev, err := f.s.TaskPacket("designer", task.Task{ID: "T-2", Role: "designer", Asked: "x", Works: []string{"W-1"},
		Review: &task.Review{Of: "T-1", Round: 1}})
	require.NoError(t, err)
	assert.NotContains(t, rev.Instructions, "step of the work")
}
