package tasking

import (
	"fmt"
	"io"
	"maps"
	"strings"

	"github.com/iamnikolie/zmina/internal/claim"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/taskproof"
	"github.com/iamnikolie/zmina/internal/txt"
)

// marksShown is how many marks task show and a record's view print before they point at --full (cli.MarksAsked how many of
// what is only claimed a review task's text lists).
const marksShown = 10

// premarked is a record's marks asked before the state lock, and what they were asked of (marksBasis).
type premarked struct {
	basis string
	marks []claim.Mark
}

// premark marks a record of kind with values for task id as the task stands now, without the lock; nil when the task or its role
// cannot be read (the save under the lock says why).
func (a *area) premark(id, kind string, values map[string]string) *premarked {
	c, err := a.LoadCrew()
	if err != nil {
		return nil
	}

	t, err := cli.TaskStore(c).Get(id)
	if err != nil {
		return nil
	}

	r, err := (&shift.Shift{Crew: c}).Role(t.Role)
	if err != nil {
		return nil
	}

	vals := maps.Clone(values)
	delete(vals, "lessons") // filed as lessons, never part of the record

	shape := taskproof.RecordShape(c.HandoffFor(r))

	return &premarked{basis: marksBasis(t, shape), marks: taskproof.JudgeRecord(t, record.Document{Kind: kind, Shape: shape, Values: vals})}
}

// marksBasis is what a record's marks depend on besides its text: where git and the file system are asked, the criteria and
// the order of the sections.
func marksBasis(t task.Task, shape crew.HandoffShape) string {
	return strings.Join([]string{t.Repo, t.Worktree, t.Branch, t.Fork, strings.Join(t.Criteria, "\x00"),
		strings.Join(taskproof.SectionNames(shape), "\x00")}, "\x01")
}

// taskMarks are the marks of the task's current record of kind, with what its done check backs, worst first; nil when the
// record has none (none was found, or it was saved before zmina marked records).
func taskMarks(t task.Task, kind, revision string) []claim.Mark {
	ref := t.Result
	if kind == "checkpoint" {
		ref = t.Checkpoint
	}

	if ref == nil || ref.Revision != revision || len(ref.Marks) == 0 {
		return nil
	}

	return claim.Sorted(claim.Overlay(ref.Marks, t.Criteria, taskproof.CheckOf(t), kind == "result"))
}

// printMarks prints the marks of the task's record of kind at revision under its view: their tally and each in a line,
// worst first; the first marksShown of them unless full.
func printMarks(w io.Writer, t task.Task, kind, revision string, full bool) {
	marks := taskMarks(t, kind, revision)
	if len(marks) == 0 {
		return
	}

	ref := t.Result
	if kind == "checkpoint" {
		ref = t.Checkpoint
	}

	fmt.Fprintf(w, "  marks: %s · what zmina saw itself of the text when it was saved (%s), no model; claimed is the worker's word\n",
		claim.Tally(marks), ref.At.Local().Format("2006-01-02 15:04"))

	for i, m := range marks {
		if !full && i == marksShown {
			fmt.Fprintf(w, "    … %d more: zmina task show %s --full\n", len(marks)-i, t.ID)
			break
		}

		line := donecheck.Line(m.Line())
		if !full {
			line = txt.Clip(line, 200)
		}

		fmt.Fprintln(w, "    "+line)
	}
}
