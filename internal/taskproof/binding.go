package taskproof

import "github.com/iamnikolie/zmina/internal/task"

// BranchReviewOf says whether t is a review of a whole branch rather than of a task.
func BranchReviewOf(t task.Task) bool { return t.Review != nil && t.Review.Branch != "" }

func RecordTask(t task.Task, kind, revision string) string {
	ref := t.Result
	if kind == "checkpoint" {
		ref = t.Checkpoint
	}
	if ref != nil && ref.Revision == revision && ref.Task != "" {
		return ref.Task
	}
	return t.ID
}
