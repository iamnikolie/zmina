package asking

import (
	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/worklist"
	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/review"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/taskproof"
	"github.com/iamnikolie/zmina/internal/work"
)

// continueReview makes the task a parked review becomes a review again (later take): the same round of the same task, its text
// built afresh for the new task, and, once it is made, the closing of the task it is of names it (review.Link), so that the loop
// follows it and its verdict is acted on. It does so only while the task is waiting on that review and the seat is not the author's;
// any other is taken as the plain task it then is. It returns the task it is a review of. A review of a whole branch is taken up as
// the same review of the branch and returns no task.
func continueReview(s *shift.Shift, n *ledger.NewTask, it later.Item, role string) (task.Task, bool) {
	if it.From == "" {
		return task.Task{}, false
	}

	from, err := s.Tasks.Get(it.From)
	if err != nil || from.Review == nil {
		return task.Task{}, false
	}

	// A review of a branch is taken up as the same review, auto_review or not: of the head it was filed at, which its close
	// compares with the branch's. It is of no task: nothing follows it.
	if taskproof.BranchReviewOf(from) {
		n.Review = &task.Review{Branch: from.Review.Branch, Head: from.Review.Head, Round: from.Review.Round}
		n.Title = from.Title

		if n.Repo == "" {
			n.Repo, n.Project = from.Repo, from.Project
		}

		return task.Task{}, false
	}

	rounds := s.Crew.AutoReviewRounds()
	if rounds == 0 {
		return task.Task{}, false
	}

	root, err := s.Tasks.Get(from.Review.Of)
	if err != nil || root.State != task.Done || root.Closed == nil || root.Closed.Review == nil || root.Closed.Review.Task != from.ID ||
		route.Base(role) == route.Base(root.Role) {
		return task.Task{}, false
	}

	all, err := s.Tasks.All()
	if err != nil {
		return task.Task{}, false
	}

	byID := make(map[string]task.Task, len(all))
	for _, t := range all {
		byID[t.ID] = t
	}

	// The review taken up again keeps the depth the sample gave it, and so its rounds.
	n.Review = &task.Review{Of: root.ID, Round: from.Review.Round, Depth: from.Review.Depth}
	n.Title = review.Title(root)
	n.AskedFor = taskproof.ReviewAskedFor(s, root, byID, from.Review.Round, review.SampledRounds(byID, root, rounds), from.Review.Depth, review.Copy{})

	if n.Repo == "" {
		n.Repo, n.Project = from.Repo, from.Project
	}

	return root, true
}

// askWork checks the work an ask is about (todo add --work), or takes it from the ask's task when that is a step of one work
// of this crew.
func (a *area) askWork(s *shift.Shift, ask *asks.Ask) error {
	if ask.Work != "" {
		// A work of another crew is taken as written: this crew cannot look it up, and its write (work done <node>/<crew>/W-n
		// --yes) names it so.
		r, err := work.ParseRef(ask.Work)
		if err != nil {
			return err
		}

		if !r.Local(localnode.NodeHere(), a.CrewKey()) {
			ask.Work = r.String()

			return nil
		}

		w, err := worklist.WorkStore(s.Crew).Get(r.ID)
		if err != nil {
			return err
		}

		ask.Work = w.ID

		return nil
	}

	if ask.Task == "" {
		return nil
	}

	t, err := cli.TaskStore(s.Crew).Get(ask.Task)
	if err != nil || len(t.Works) != 1 {
		return nil
	}

	if r, err := work.ParseRef(t.Works[0]); err == nil && r.Local(localnode.NodeHere(), a.CrewKey()) {
		ask.Work = r.ID
	}

	return nil
}
