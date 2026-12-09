package cmd

import (
	"fmt"
	"math/rand/v2"
	"sort"
	"time"

	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

// auto_review's sample (docs/review-sampled-depth.md): the work of a role whose done has held gets one round of review, and one
// such task in sample is drawn for a deep check on the crew's rounds. The decision is made once, when the round-1 review is
// made, and kept on it (task.Review.Depth).

const (
	// trustWindow is how many of a role's reviewed tasks, the newest, must each have been accepted in round 1 for it to be
	// trusted; a role with fewer is new.
	trustWindow = 5
	// trustAfterMerge is how far back a failed after-merge check of a role's task takes its trust away.
	trustAfterMerge = 7 * 24 * time.Hour
)

// sampleDraw is the sample's random draw: sampleDraw(k) is in [0, k). Tests set it.
var sampleDraw = rand.IntN

// roleTrusted reports whether the work of role has held, from the task files: its last trustWindow tasks the loop reviewed were
// each accepted in round 1 (or passed it, every finding held back by verify), and none of its tasks failed a check after merge
// that ran within trustAfterMerge of now. why says which signal decided.
func roleTrusted(byID map[string]task.Task, role string, now time.Time) (trusted bool, why string) {
	base := route.Base(role)

	// The newest round-1 review with a verdict of each of the role's tasks (a parked review taken again has the round of the one
	// it replaced).
	first := map[string]task.Task{}

	for _, t := range byID {
		r := t.Review
		if r == nil || r.Branch != "" || r.Round != 1 || r.Verdict == "" {
			continue
		}

		if root, ok := byID[r.Of]; !ok || route.Base(root.Role) != base {
			continue
		}

		if cur, ok := first[r.Of]; !ok || taskNumber(t.ID) > taskNumber(cur.ID) {
			first[r.Of] = t
		}
	}

	failed := ""

	for _, t := range byID {
		if route.Base(t.Role) != base || t.AfterMerge == nil || t.AfterMerge.Ran == nil {
			continue
		}

		ran := t.AfterMerge.Ran
		if !ran.Passed() && !ran.Environment() && now.Sub(ran.At) < trustAfterMerge && (failed == "" || taskNumber(t.ID) > taskNumber(failed)) {
			failed = t.ID
		}
	}

	if failed != "" {
		return false, fmt.Sprintf("%s failed its check after merge", failed)
	}

	revs := make([]task.Task, 0, len(first))
	for _, rev := range first {
		revs = append(revs, rev)
	}

	if len(revs) < trustWindow {
		return false, fmt.Sprintf("new: %d of %d reviewed tasks", len(revs), trustWindow)
	}

	sort.Slice(revs, func(i, j int) bool { return taskNumber(revs[i].ID) > taskNumber(revs[j].ID) })

	for _, rev := range revs[:trustWindow] {
		if !passedFirstTime(rev) {
			return false, fmt.Sprintf("%s rejected %s in round 1", rev.ID, rev.Review.Of)
		}
	}

	return true, fmt.Sprintf("its last %d reviewed tasks passed round 1", trustWindow)
}

// passedFirstTime reports whether a round-1 review let its task through: an accept, or a reject whose every finding verify held
// back.
func passedFirstTime(rev task.Task) bool {
	r := rev.Review

	return r.Verdict == task.VerdictAccept || r.Verify != nil && r.Verify.Outcome == task.VerifyPass
}

// reviewDepth is what the sample decides for the round-1 review of root about to be made: DepthLight when its author is trusted,
// DepthDeep when it is and the draw picks it, empty when the key is off or the author is not trusted. why says it, for the log.
func reviewDepth(s *shift.Shift, root task.Task, byID map[string]task.Task) (depth, why string) {
	n := s.Crew.AutoReviewSample()
	if n == 0 {
		return "", ""
	}

	trusted, why := roleTrusted(byID, root.Role, s.Now())

	switch {
	case !trusted:
		return "", route.Base(root.Role) + " not trusted: " + why
	case sampleDraw(n) == 0:
		return task.DepthDeep, fmt.Sprintf("%s trusted (%s), drawn for a deep check (1 in %d)", route.Base(root.Role), why, n)
	}

	return task.DepthLight, fmt.Sprintf("%s trusted (%s): one round", route.Base(root.Role), why)
}

// sampledRounds is the rounds root's review runs on: one while its round-1 review is light and round 1 is the one due, else
// rounds. Round 2 of a light task the dispatcher reopened after its reject is on the crew's rounds.
func sampledRounds(byID map[string]task.Task, root task.Task, rounds int) int {
	if root.Closed == nil || root.Closed.Review == nil || root.Closed.Review.Round != 1 {
		return rounds
	}

	if rev, ok := reviewMade(byID, root.ID, 1); ok && rev.Review.Depth == task.DepthLight {
		return min(rounds, 1)
	}

	return rounds
}

// depthLine says a review's depth for task show.
func depthLine(depth string) string {
	switch depth {
	case task.DepthLight:
		return "light (its author's work has held: one round; auto_review sample)"
	case task.DepthDeep:
		return "deep check (drawn from a trusted author's work: the crew's rounds; auto_review sample)"
	}

	return ""
}
