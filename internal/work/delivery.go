package work

import (
	"strings"

	"github.com/iamnikolie/zmina/internal/task"
)

// Delivery requirements apply to automatic closure. The default follows
// ordinary steps, including integration for work accepted by a merge loop.
const (
	Auto     = "auto"
	Artifact = "artifact"
	Merge    = "merge"
	Out      = "out"
)

// StepProof pins the handoff the work closed on. A review supplies a verdict,
// never the author's artifact. A task may have several result revisions.
type StepProof struct {
	Task     string `json:"task"`
	Revision string `json:"revision,omitempty"`
	Head     string `json:"head,omitempty"`
	Into     string `json:"into,omitempty"`
	Commit   string `json:"commit,omitempty"`
	ReviewOf string `json:"review_of,omitempty"`
	Verdict  string `json:"verdict,omitempty"`
}

// Author reports whether a step can deliver a result for the work.
func Author(t task.Task) bool {
	return t.State == task.Done && t.Review == nil && t.Verify == nil
}

// ResultRevision rejects a handoff left by a previous assignment.
func ResultRevision(t task.Task) string {
	if !Author(t) || t.Result == nil || t.Closed == nil || t.Result.Task != "" && t.Result.Task != t.ID {
		return ""
	}
	if t.Result.Gen != 0 && t.Closed.Gen != 0 && t.Result.Gen != t.Closed.Gen {
		return ""
	}
	return t.Result.Revision
}

// Head is the revision at which the task was reviewed or checked.
func Head(t task.Task) string {
	if t.Closed != nil {
		if r := t.Closed.Review; r != nil && r.Head != "" {
			return r.Head
		}
		if c := t.Closed.Check; c != nil {
			return c.Commit
		}
	}
	return ""
}

// Proof keeps each author separately, including multiple deliverables and
// their reviews. A later edit to a task cannot change this receipt.
func Proof(steps []task.Task) []StepProof {
	var out []StepProof
	for _, t := range steps {
		if t.State != task.Done || t.Verify != nil {
			continue
		}
		p := StepProof{Task: t.ID, Revision: ResultRevision(t), Head: Head(t)}
		if r := t.Review; r != nil {
			p.ReviewOf, p.Verdict, p.Head = r.Of, r.Verdict, r.Head
			if r.Verify != nil && r.Verify.Outcome != "" {
				p.Verdict += " (verify " + r.Verify.Outcome + ")"
			}
		} else if r := t.Reached; r != nil && (p.Head == "" || p.Head == r.Head) {
			p.Head, p.Into, p.Commit = r.Head, r.Into, r.Commit
		}
		out = append(out, p)
	}
	return out
}

// OutReceipt returns the most recent owner-approved delivery in this opening.
func (w Work) OutReceipt() string {
	if len(w.Out) == 0 {
		return ""
	}
	o := w.Out[len(w.Out)-1]
	if o.Yes == w.PriorOut || strings.TrimSpace(o.What) == "" || strings.TrimSpace(o.To) == "" {
		return ""
	}
	return o.Yes
}
