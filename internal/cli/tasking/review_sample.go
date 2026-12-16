package tasking

import (
	"fmt"
	"math/rand/v2"

	"github.com/iamnikolie/zmina/internal/review"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

// auto_review's sample (docs/review-sampled-depth.md): the work of a role whose done has held gets one round of review, and one
// such task in sample is drawn for a deep check on the crew's rounds. The decision is made once, when the round-1 review is
// made, and kept on it (task.Review.Depth).

// SampleDraw is the sample's random draw: SampleDraw(k) is in [0, k). Tests set it.
var SampleDraw = rand.IntN

// reviewDepth is what the sample decides for the round-1 review of root about to be made: DepthLight when its author is trusted,
// DepthDeep when it is and the draw picks it, empty when the key is off or the author is not trusted. why says it, for the log.
func reviewDepth(s *shift.Shift, root task.Task, byID map[string]task.Task) (depth, why string) {
	n := s.Crew.AutoReviewSample()
	if n == 0 {
		return "", ""
	}

	trusted, why := review.RoleTrusted(byID, root.Role, s.Now())

	switch {
	case !trusted:
		return "", route.Base(root.Role) + " not trusted: " + why
	case SampleDraw(n) == 0:
		return task.DepthDeep, fmt.Sprintf("%s trusted (%s), drawn for a deep check (1 in %d)", route.Base(root.Role), why, n)
	}

	return task.DepthLight, fmt.Sprintf("%s trusted (%s): one round", route.Base(root.Role), why)
}
