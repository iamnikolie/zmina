package board

import (
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
)

// An empty author revision is meaningful. A result added after delivery
// cannot become the work's first artifact retroactively.
func authorRevision(w work.Work, id string) (string, bool) {
	if w.Closed != nil {
		for _, proof := range w.Closed.Proof {
			if proof.Task == id && proof.ReviewOf == "" {
				return proof.Revision, true
			}
		}
	}
	return "", false
}

// DeliveredStep reads one author's result as of this work's closure. Other
// parents, the task itself, reviews and verification keep their own records.
func DeliveredStep(w work.Work, t task.Task) (task.Task, bool) {
	if t.Review != nil || t.Verify != nil {
		return t, false
	}
	rev, pinned := authorRevision(w, t.ID)
	if !pinned {
		return t, false
	}
	if t.Updated.After(w.Closed.At) || t.Result != nil && t.Result.Revision != rev {
		t.Note = ""
	}
	t.Result = nil
	if rev != "" {
		t.Result = &record.Ref{Task: t.ID, Revision: rev}
	}
	return t, true
}

// StepHandoff reads exactly the selected revision, including from the archive.
func StepHandoff(dir string, t task.Task) (map[string]string, []string) {
	if t.Result == nil {
		return nil, nil
	}
	d, err := record.Load(dir, "result", t.ID, t.Result.Revision)
	if err != nil {
		return nil, nil
	}
	var keys []string
	for _, f := range d.Shape.Sections {
		keys = append(keys, f.Name)
	}
	return d.Values, keys
}
