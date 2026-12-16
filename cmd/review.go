package cmd

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/review"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/workops"
)

// The crew file's auto_review: when a role closes a task that has a worktree as done, zmina makes the review task for the
// seat the routes' review rule picks, and a reject reopens the author's task with the reviewer's notes, up to the rounds the
// key allows. What is due is written in the task files with the closing (task.Closure.Review) and the review task
// (task.Task.Review); reviewStep does what it finds due, and does nothing twice, so the close and the ticker's beat both run it.

// reviewStep is the loop's one step for task id, a task a role closed or a review that was closed: what is due for it is done,
// and what is done is not done twice. It runs under the state lock, from the close and from the ticker's beat, which finds what
// a crash left. It says what it did, one line each; a failure is the error, and the next beat tries again.
func (a *app) reviewStep(s *shift.Shift, id string) (said []string, err error) {
	rounds := s.Crew.AutoReviewRounds()
	if rounds == 0 {
		return nil, nil
	}

	// What zmina makes and says here is its own act, not the closing role's.
	by := s.By
	s.By = "zmina"

	defer func() { s.By = by }()

	all, err := s.Tasks.All()
	if err != nil {
		return nil, err
	}

	byID := make(map[string]task.Task, len(all))
	for _, t := range all {
		byID[t.ID] = t
	}

	t, ok := byID[task.Normalize(id)]
	if !ok || branchReviewOf(t) {
		// A review of a whole branch is of no task: its verdict is the lander's to read (branchReviewClosed).
		return nil, nil
	}

	// A review that was closed is acted on through the task it is of; a verify through the review it verifies.
	root := t

	switch {
	case t.Review != nil:
		root = byID[t.Review.Of]
	case t.Verify != nil:
		root = byID[t.Verify.Task]
	}

	// The work the task is a step of may say fewer rounds, or none.
	if rounds = workops.Rounds(s.Crew, root, rounds); rounds == 0 && root.Closed != nil && root.Closed.Review != nil && root.Closed.Review.Task == "" {
		return nil, nil
	}

	// A light round-1 review (auto_review's sample) runs on one round.
	rounds = review.SampledRounds(byID, root, max(rounds, 1))

	act := review.Decide(s, root, byID, rounds)
	if t.Review != nil && act.Rev.ID != t.ID {
		return review.AfterThe(s, t)
	}

	if t.Verify != nil && act.Rev.ID != t.Verify.Of {
		return nil, nil
	}

	if act.Link {
		if err := review.Link(s, root, act.Rev); err != nil {
			return nil, err
		}
	}

	// A planted review that was closed has its plant decided, and its copy taken away, before its verdict is acted on.
	if act.Rev.ID != "" {
		said = a.plantDecide(s, act.Rev)
	}

	done, err := a.reviewDo(s, root, act, byID, rounds)

	return append(said, done...), err
}

// reviewDo does act, what review.Decide found due for root.
func (a *app) reviewDo(s *shift.Shift, root task.Task, act review.Act, byID map[string]task.Task, rounds int) ([]string, error) {
	switch act.Do {
	case "make":
		return a.startReview(s, root, byID, rounds)
	case "giveup":
		return review.GivenUp(s, root)
	case "stall":
		return review.NoVerdict(s, root, act.Rev)
	case "accept":
		// The minor findings of the accept are kept before the dispatcher is told: a review is filed once, and a retry of the
		// telling (a queue that refused) files nothing again.
		parked := a.parkMinors(s, root, act.Rev)
		said, err := review.Accepted(s, root, act.Rev)

		return append(said, parked...), err
	case "reject":
		if s.Crew.AutoReviewVerify() || review.VerifyDecided(act.Rev) {
			return a.reviewVerify(s, root, act.Rev, byID, rounds)
		}

		return a.reviewRejected(s, root, act.Rev, rounds)
	}

	return nil, nil
}

// reviewLoop runs reviewStep for a close and says what it did on the command's output; its failure is a warning, since the
// close is done and the ticker's beat takes the step again.
func (a *app) reviewLoop(s *shift.Shift, id string) {
	said, err := a.reviewStep(s, id)

	for _, line := range said {
		fmt.Fprintln(a.Out, "review:", line)
	}

	if err != nil {
		fmt.Fprintf(a.Err, "zmina: warning: review of %s: %s (zmina task show says where the review stands)\n", id, cli.RefusalReason(err))
	}
}

// startReview makes the review of root for the seat the routes' review rule picks, and gives it to the seat: its hand-out
// when the seat is up, else the seat is started on it. The seat that did the work never reviews it, nor a copy of that seat. When
// no seat takes it the dispatcher is told once, and the next beat asks again.
func (a *app) startReview(s *shift.Shift, root task.Task, byID map[string]task.Task, rounds int) ([]string, error) {
	round := root.Closed.Review.Round

	// The routes are asked for a review, not for the work's repo or project: a project's owner or another crew's repo would
	// answer before the review rule.
	pick, err := a.PickRole(s, cli.RouteAsk{Kind: route.ReviewKind, Of: root.ID, Rereview: round > 1}, true, "", []string{"review of " + root.ID})

	var tell *cli.RouteTellError

	switch {
	case errors.As(err, &tell) && tell.Decision.AwaySeat != "":
		// No seat of this node can take it, and the one the review rule names runs on another node. Nothing is told for the owner:
		// a line to another crew is a decision of the dispatcher's, and this note says which.
		return review.Waits(s, root, fmt.Sprintf("review seat %s is placed on %s: tell %s with what is to be reviewed (zmina does not tell for you)",
			tell.Decision.AwaySeat, tell.Decision.To, tell.Decision.To))
	case err != nil && len(pick.Decision.Trace) > 0 && !pick.Decision.Matched():
		// No rule took it, the pool passing over the author too: the review rule's own why, never "name the role", since a
		// review made by hand would come on top of the one zmina makes.
		return review.Waits(s, root, "no seat takes it: "+review.NoSeat(pick.Decision))
	case err != nil:
		return review.Waits(s, root, "no seat takes it: "+cli.RefusalReason(err))
	case pick.Decision.Rule != route.Review.Number():
		// The review rule found no seat and the routes went on (to the pool, which takes anything): a review is the
		// review rule's, so it waits for its seats.
		return review.Waits(s, root, "no seat takes it: "+review.NoSeat(pick.Decision))
	case route.Base(pick.Role) == route.Base(root.Role):
		// A busy seat gives way to a free one of its plan (the routes' rule 7), and that may be the author.
		return review.Waits(s, root, "the routes pick "+pick.Role+", the seat that did the work")
	}

	// A new copy is never started for a review: the task goes to its seat and queues behind its work.
	if pick.Decision.Action == route.ActionCopy {
		pick.Role = route.Base(pick.Role)
	}

	// auto_review's sample decides the depth of a round-1 review: a trusted author's work gets one round, or a deep check
	// (review_sample.go).
	var depth, depthWhy string
	if round == 1 {
		if depth, depthWhy = reviewDepth(s, root, byID); depth == task.DepthLight {
			rounds = 1
		}
	}

	// One round-1 review in every auto_review plant reads a copy of the work with a defect planted in it (review_plant.go).
	planted := a.plantPrepare(s, root, round)

	t, pane, err := a.OpenTask(s, pick, ledger.NewTask{
		Title:    review.Title(root),
		Note:     fmt.Sprintf("review of %s, round %d of %d", root.ID, round, rounds),
		Repo:     root.Repo,
		Project:  root.Project,
		Review:   &task.Review{Of: root.ID, Round: round, Head: root.Closed.Review.Head, Depth: depth},
		Works:    root.Works,
		AskedFor: reviewAskedFor(s, root, byID, round, rounds, depth, planted.Copy()),
	})

	planted.Done(s, root, t)

	if err != nil && t.ID == "" {
		return review.Waits(s, root, "its task could not be made: "+cli.RefusalReason(err))
	}

	logged := fmt.Sprintf("round %d of %d: %s of %s (rule %d: %s)", round, rounds, t.ID, root.ID, pick.Decision.Rule, pick.Decision.Why)
	if depthWhy != "" {
		logged += "; sample: " + depthWhy
	}

	s.Log(t.Role, "review", t.ID, logged)

	if lerr := review.Link(s, root, t); lerr != nil {
		return nil, lerr
	}

	said := fmt.Sprintf("review %s of %s for %s, round %d of %d", t.ID, root.ID, t.Role, round, rounds)
	if depth == task.DepthDeep {
		said += ", a deep check"
	}

	if err != nil {
		return []string{said}, err
	}

	// A seat that is not started has the task on the ledger: the ticker tells the dispatcher of a task a down role never took.
	if why, started := a.handTo(s, t, pane, true); why != "" {
		said += "; " + t.Role + review.NotHandedWords(started, why)
	}

	return []string{said}, nil
}

// reviewAskedFor builds the text of the review of root in a round once the review has its id. The review before it is named when
// it rejected the work: this one is told to check its notes. cp, when set, is the review copy the review reads instead of the
// work's worktree (auto_review's plant). depth is the review's (auto_review's sample): a deep one asks for a deep check.
func reviewAskedFor(s *shift.Shift, root task.Task, byID map[string]task.Task, round, rounds int, depth string, cp review.Copy) func(id string) string {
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
	if branchReviewOf(from) {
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
	n.AskedFor = reviewAskedFor(s, root, byID, from.Review.Round, review.SampledRounds(byID, root, rounds), from.Review.Depth, review.Copy{})

	if n.Repo == "" {
		n.Repo, n.Project = from.Repo, from.Project
	}

	return root, true
}

// handTo gives task t to its role: the hand-out when the role is up, else, with start, the role is started on it (StartOnTask). It
// says why the role is not up on the task when it is not: a start that was refused or failed, or a hand-out that failed; started is
// true when it started the role. A role that was started and not handed its packet is started with a why, which is the hand-out's
// error: up, not "not started". Without start a role that is down is left down, with no reason and not started: the caller says how
// it is started.
func (a *app) handTo(s *shift.Shift, t task.Task, pane tmux.Pane, start bool) (why string, started bool) {
	if pane.State != tmux.Up {
		if !start {
			return "", false
		}

		started, why = s.StartOnTask(t)

		return why, started
	}

	if _, err := a.handOut(s, t); err != nil {
		return cli.RefusalReason(err), false
	}

	return "", false
}

// reviewRejected hands a reject back: the author's task is reopened with the reviewer's notes, and the author gets it. A
// reject in the last round, or of a task whose worktree is gone, reopens nothing and tells the dispatcher once.
func (a *app) reviewRejected(s *shift.Shift, root, rev task.Task, rounds int) ([]string, error) {
	return a.reviewReopen(s, root, rev, rounds, nil)
}

// reviewReopen is reviewRejected with what a verify left of the findings: nil hands the reject back as the reviewer wrote it;
// otherwise only v's confirmed findings are handed to the author, and the rest is counted, not quoted.
func (a *app) reviewReopen(s *shift.Shift, root, rev task.Task, rounds int, v *review.VerifiedFindings) ([]string, error) {
	round := rev.Review.Round

	var why string

	light := round == 1 && rounds == 1 && rev.Review.Depth == task.DepthLight

	switch {
	case light:
		// A trusted author's work had one round (auto_review's sample): its reject is the last, and the dispatcher decides.
		why = fmt.Sprintf("%s had one round of review, its author %s being trusted (auto_review sample), and %s rejected it: %s (zmina task show %s); "+
			"%s is done, its worktree is as %s left it; zmina task set %s open has its fix reviewed in round 2",
			root.ID, route.Base(root.Role), rev.ID, review.CloseNote(rev)+v.Counted(), rev.ID, root.ID, root.Role, root.ID)
	case round >= rounds:
		why = fmt.Sprintf("review of %s did not converge after %d %s: %s rejected: %s (zmina task show %s); %s is done, its worktree is as %s left it",
			root.ID, round, txt.Plural(round, "round", "rounds"), rev.ID, review.CloseNote(rev)+v.Counted(), rev.ID, root.ID, root.Role)
	case !isDir(root.Worktree):
		why = fmt.Sprintf("%s rejected %s in round %d: %s (zmina task show %s); its worktree %s is gone, so it is not reopened",
			rev.ID, root.ID, round, review.CloseNote(rev), rev.ID, root.Worktree)
	}

	if why != "" {
		told, err := s.NoteOnce(review.ToldKey(rev), rev.Role, why, false)
		if told {
			s.Log(rev.Role, "review-verdict", rev.ID, fmt.Sprintf("reject, round %d: %s", round, review.CloseNote(rev)))

			// The last round, light included: a step of a work that is not reopened would let its work close as done with
			// the step rejected, so the work waits on the owner, as with rounds: 1.
			if round >= rounds {
				a.workLimitAsk(s, root, "review", fmt.Sprintf("The review of %q did not agree after %d %s", root.Headline(), round,
					txt.Plural(round, "round", "rounds")), why)
			}
		}

		return nil, err
	}

	// An instance busy with another task by now hands the reopened one to a free instance of its role.
	role, full := a.reopenSeat(s, root)
	if role == root.Role {
		role = ""
	}

	note := review.FollowUp(s, root, rev, rounds)
	if v != nil {
		note = v.FollowUp(rev, rounds)
	} else {
		// The reviewer's notes reach the author as written: a planted review's say which line of what it read was not the work's.
		note += review.PlantNote(s, rev)
	}

	back, err := a.Ledger(s).Set(root.ID, ledger.Change{State: task.Open, Note: note, Role: role, By: "zmina"})
	if err != nil {
		return nil, err
	}

	a.TellFull(s, cli.RolePick{Full: full}, back)

	// The reject is dealt with: a verdict said again, by the reviewer, is not news.
	s.MarkNoted(review.ToldKey(rev))
	s.Log(rev.Role, "review-verdict", rev.ID, fmt.Sprintf("reject, round %d: %s", round, review.CloseNote(rev)))
	if v == nil {
		s.Log(root.Role, "review-reopened", root.ID, fmt.Sprintf("%s rejected it (round %d of %d)", rev.ID, round, rounds))
	} else {
		// The author reads its task's events: they name neither the review nor what was held back of it.
		s.Log(root.Role, "review-reopened", root.ID, fmt.Sprintf("rejected in round %d of %d: %s", round, rounds, v.SentLine()))
	}

	said := fmt.Sprintf("review %s rejected %s: reopened for %s", rev.ID, root.ID, back.Role)

	var (
		notStarted string
		started    bool
	)

	if pane, err := s.Tmux.Probe(back.Role); err != nil {
		notStarted = cli.RefusalReason(err)
	} else {
		notStarted, started = a.handTo(s, back, pane, true)
	}

	if notStarted == "" {
		return []string{said}, nil
	}

	// A reopened task keeps the mark that its old hand-out was accepted, so the ticker's note about a task a down role never took
	// does not come: this is the one.
	said += "; " + back.Role + review.NotHandedWords(started, notStarted)

	state := "not started"
	if started {
		state = "up, its packet not handed"
	}

	text := fmt.Sprintf("%s reopened after a reject in review %s, %s %s: %s; %s", root.ID, rev.ID, back.Role, state, notStarted, a.upTaskLine(s, back))

	_, err = s.NoteOnce("review-reopened/"+root.ID+"/"+strconv.Itoa(round), "zmina", text, false)

	return []string{said}, err
}

func isDir(path string) bool {
	st, err := os.Stat(path)

	return err == nil && st.IsDir()
}

// reviewBeat is the ticker's step for the loop: it finds what a crash left (a closing with its review due and no review made,
// a verdict nobody acted on) and runs reviewStep for each, and sweeps the plants of reviews the loop did not reach (plantSweep).
// With auto_review off it reads nothing but the crew file, the state and the plants' directory.
func (a *app) reviewBeat() {
	var (
		ids   []string
		sweep bool
	)

	if a.ReadState(func(s *shift.Shift) error {
		ids = a.reviewDue(s)
		sweep = review.PlantsWait(s)

		return nil
	}) != nil || len(ids) == 0 && !sweep {
		return
	}

	_ = a.WithState(func(s *shift.Shift) error {
		if sweep {
			a.PrintTick(a.plantSweep(s))
		}

		for _, id := range ids {
			said, err := a.reviewStep(s, id)
			if err != nil {
				said = append(said, id+": review: "+cli.RefusalReason(err))
			}

			a.PrintTick(said)
		}

		return nil
	})
}

// reviewDue are the done tasks whose review has something due, read with no lock held.
func (a *app) reviewDue(s *shift.Shift) []string {
	rounds := s.Crew.AutoReviewRounds()
	if rounds == 0 || s.Crew.IsRetired() {
		return nil
	}

	all, err := s.Tasks.All()
	if err != nil {
		return nil
	}

	byID := make(map[string]task.Task, len(all))
	for _, t := range all {
		byID[t.ID] = t
	}

	var ids []string

	for _, t := range all {
		r := workops.Rounds(s.Crew, t, rounds)
		if r == 0 && t.Closed != nil && t.Closed.Review != nil && t.Closed.Review.Task == "" {
			continue
		}

		if act := review.Decide(s, t, byID, max(r, 1)); act.Do != "" || act.Link {
			ids = append(ids, t.ID)
		}
	}

	return ids
}

// refuseHandReview refuses a review made by hand (task new --kind review --of T-n) of a task whose review is zmina's own: with
// auto_review on, a role's worktree task is reviewed when it is closed, and one made by hand beside it is the same review twice.
// A task still open has its review to come; a closed one has it while it is due or under way. Once the loop is over (or the
// task was closed with none) a review by hand is the owner's or the dispatcher's own, and made.
func (a *app) refuseHandReview(s *shift.Shift, ask cli.RouteAsk) error {
	if strings.TrimSpace(ask.Kind) != route.ReviewKind || ask.Of == "" || s.Crew.AutoReviewRounds() == 0 {
		return nil
	}

	t, err := s.Tasks.Get(ask.Of)
	if err != nil || t.Worktree == "" || t.Review != nil || t.Role == s.Crew.Dispatcher {
		return nil //nolint:nilerr // a task that does not read is routeInput's to say
	}

	if t.State.Active() {
		return fmt.Errorf("%s is a worktree task of %s and auto_review is on: zmina makes its review itself when it is closed "+
			"(by %s, or by the dispatcher without --no-review); do not make one by hand", t.ID, t.Role, t.Role)
	}

	pending, err := a.Ledger(s).ReviewPending(t)
	if err != nil || !pending {
		return err
	}

	return fmt.Errorf("%s: its review is zmina's own and under way (zmina task show %s): do not make one by hand", t.ID, t.ID)
}
