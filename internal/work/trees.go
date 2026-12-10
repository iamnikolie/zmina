package work

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/task"
)

const (
	// TreesEvery is how often the branches a closed work kept are looked at again.
	TreesEvery = time.Hour
	// TreesFor is how long after a work's close its branches are looked at: the daily sweep has the rest.
	TreesFor = 14 * 24 * time.Hour
	// TreesPass bounds one pass over the works whose branches are due; what it did not reach is the next beat's.
	TreesPass = 3 * time.Minute
)

// TreesDue reports whether the branches of w are to be looked at now: it was closed as done within TreesFor, and they were
// not looked at since, or some stayed and TreesEvery has passed.
func TreesDue(w Work, now time.Time) bool {
	if w.State != Done || w.Closed == nil || now.Sub(w.Closed.At) > TreesFor {
		return false
	}

	return w.TreesAt.IsZero() || w.Stays() && now.Sub(w.TreesAt) >= TreesEvery
}

// MergeTrees is what a pass found over what an earlier one recorded: a branch that went earlier keeps that record (it is gone
// now, and this pass knows no more of it).
func MergeTrees(was, now []Tree) []Tree {
	out := make([]Tree, 0, len(now))

	for _, t := range now {
		i := slices.IndexFunc(was, func(o Tree) bool { return o.Task == t.Task && o.Branch == t.Branch })
		if i >= 0 && was[i].State == TreeWent {
			t = was[i]
		}

		out = append(out, t)
	}

	return out
}

// SameTree reports whether a and b say the same of a branch: its step, branch, state and why.
func SameTree(a, b Tree) bool {
	return a.Task == b.Task && a.Branch == b.Branch && a.State == b.State && a.Why == b.Why
}

// TreesWords is a work's branches in a few words: `2 went; stayed: zmina/t-3 (did not land in main)`.
func TreesWords(trees []Tree) string {
	went := 0

	var stayed []string

	for _, t := range trees {
		if t.State == TreeWent {
			went++
		} else {
			stayed = append(stayed, t.Branch+" ("+t.Why+")")
		}
	}

	w := fmt.Sprintf("%d went", went)
	if len(stayed) > 0 {
		w += "; stayed: " + strings.Join(stayed, "; ")
	}

	return w
}

// SameTreeRecord reports whether a task's record still names the branch and worktree it was judged by, in the same state.
func SameTreeRecord(a, b task.Task) bool {
	return a.State == b.State && a.Repo == b.Repo && a.Worktree == b.Worktree && a.Branch == b.Branch && a.Base == b.Base
}
