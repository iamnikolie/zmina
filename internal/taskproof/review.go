package taskproof

import (
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/claim"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/review"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
)

// reviewMarks is what a review task's text says of the author's result: zmina marks it now (git, the file system and the check
// the task was closed on) and lists what it did not see itself, so that the reviewer starts from it.
func reviewMarks(stateDir string, of task.Task, crewCmd string) string {
	if of.Result == nil {
		return ""
	}

	d, err := record.Load(stateDir, "result", RecordTask(of, "result", of.Result.Revision), of.Result.Revision)
	if err != nil {
		return ""
	}

	marks := claim.Sorted(claim.Overlay(JudgeRecord(of, d), of.Criteria, CheckOf(of), true))
	if len(marks) == 0 {
		return "zmina found no fact in it to check (a commit, a path, a test run, a criterion): all of it is the author's word.\n"
	}

	var open []claim.Mark

	for _, m := range marks {
		if m.Open() {
			open = append(open, m)
		}
	}

	var b strings.Builder

	fmt.Fprintf(&b, "zmina's marks on that result (git, the file system and the task's done check, no model): %s.", claim.Tally(marks))

	if len(open) == 0 {
		b.WriteString(" Every fact of it zmina can check held; the rest of what it says is the author's word.\n")

		return b.String()
	}

	b.WriteString(" Start from what zmina did not see itself:\n")

	for i, m := range open {
		if i == marksAsked {
			fmt.Fprintf(&b, "- … %d more: %s task show %s --full\n", len(open)-i, crewCmd, of.ID)
			break
		}

		fmt.Fprintf(&b, "- %s\n", txt.Clip(donecheck.Line(m.Line()), 240))
	}

	return b.String()
}

// ReviewAskedFor builds the text of the review of root in a round once the review has its id. The review before it is named when
// it rejected the work: this one is told to check its notes. cp, when set, is the review copy the review reads instead of the
// work's worktree (auto_review's plant). depth is the review's (auto_review's sample): a deep one asks for a deep check.
func ReviewAskedFor(s *shift.Shift, root task.Task, byID map[string]task.Task, round, rounds int, depth string, cp review.Copy) func(id string) string {
	prev, _ := review.Made(byID, root.ID, round-1)
	if prev.Review == nil || prev.Review.Verdict != task.VerdictReject {
		prev = task.Task{}
	}

	crewCmd, verify, held := review.Zmina(s), s.Crew.AutoReviewVerify(), review.HeldBeforeOf(byID, root.ID, round)

	return func(id string) string {
		return review.Asked(review.Text{ID: id, Of: root, Round: round, Rounds: rounds, Prev: prev, Crew: crewCmd, Verify: verify, Held: held,
			Marks: reviewMarks(s.Crew.StateDir(), root, crewCmd), Copy: cp, Deep: depth == task.DepthDeep})
	}
}

// TaskAnswer is what a closed task answers: the sections of its result that say something, each named and whole, else the note it
// was closed with; "" when it has neither. A result that does not read is err, and the note answers in its place.
func TaskAnswer(stateDir string, t task.Task) (answer string, err error) {
	if t.Result != nil && t.Result.Revision != "" {
		d, lerr := record.Load(stateDir, "result", RecordTask(t, "result", t.Result.Revision), t.Result.Revision)

		var parts []string

		if lerr == nil {
			for _, sec := range d.Shape.Sections {
				if v := strings.TrimSpace(d.Values[sec.Name]); v != "" {
					parts = append(parts, sec.Name+":\n"+v)
				}
			}
		} else {
			err = fmt.Errorf("the result of %s does not read: %w", t.ID, lerr)
		}

		if len(parts) > 0 {
			return strings.Join(parts, "\n\n"), nil
		}
	}

	if t.Closed != nil {
		return strings.TrimSpace(t.Closed.Note), err
	}

	return "", err
}

// RecordShape is the shape a record is held to: the role's handoff shape without its lessons section. A shape names
// that section to ask the role for lessons; what it writes there is filed as lessons and leaves the record, so the
// record has no such section to carry, and a role with nothing learned may leave it out.
func RecordShape(shape crew.HandoffShape) crew.HandoffShape {
	out := crew.HandoffShape{Sections: make([]crew.Section, 0, len(shape.Sections))}

	for _, sec := range shape.Sections {
		if sec.Name != "lessons" {
			out.Sections = append(out.Sections, sec)
		}
	}

	return out
}
