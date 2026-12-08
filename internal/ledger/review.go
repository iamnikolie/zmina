package ledger

import (
	"errors"
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/findings"
	"github.com/iamnikolie/zmina/internal/task"
)

// ErrNoVerdict is returned when a review task would close as done with no verdict: its reviewer says accept or reject.
var ErrNoVerdict = errors.New("is a review and has no verdict")

// ErrVerdict is returned for a verdict that does not fit: not accept or reject, on a task that is no review, or one that
// differs from the verdict the review was closed with.
var ErrVerdict = errors.New("verdict refused")

// closeReview is what closing t as done asks of a review task: its verdict. One closed with none is refused, unless the
// owner or the dispatcher forces it, which comes back as the Unchecked the closing keeps. A task that is no review takes none.
func (l *Ledger) closeReview(t task.Task, c Change) (*task.Unchecked, error) {
	if err := checkVerdict(t, c.Verdict); err != nil {
		return nil, err
	}

	if t.Review == nil {
		return nil, nil //nolint:nilnil // nothing to wait for is not an error
	}

	if c.Verdict == task.VerdictReject && strings.TrimSpace(c.Note) == "" && t.Result == nil {
		return nil, fmt.Errorf("%s: %w: a reject says what is wrong: save a result (--result <json>) or give --note", t.ID, ErrVerdict)
	}

	if c.Verdict != "" {
		return nil, nil //nolint:nilnil // it has its verdict
	}

	run := "zmina task done " + t.ID + " --verdict accept|reject"

	if c.Force {
		if err := l.refuseSetter(c.By, ErrCheckForce); err != nil {
			return nil, fmt.Errorf("%s: %w", t.ID, err)
		}

		return &task.Unchecked{By: c.By, Run: run}, nil
	}

	return nil, fmt.Errorf("%s: %w: close it with --verdict accept or --verdict reject (--force closes it without one, for the "+
		"owner and the dispatcher)", t.ID, ErrNoVerdict)
}

// ErrNoFindings is returned when a verify task would close as done with no verdict on its findings.
var ErrNoFindings = errors.New("is a verify and has no verdicts on its findings")

// closeVerify is what closing t as done asks of a verify task: a verdict on each of its findings (findings.Verdicts), which
// come back to be kept on it. One closed with none is refused, unless the owner or the dispatcher forces it, which comes back as
// the Unchecked the closing keeps (its findings then go to the author unverified). A task that is no verify takes none.
func (l *Ledger) closeVerify(t task.Task, c Change) ([]task.FindingVerdict, *task.Unchecked, error) {
	if t.Verify == nil {
		if c.Findings != nil {
			return nil, nil, fmt.Errorf("%s: %w: --findings is for a verify task, and this is none", t.ID, ErrVerdict)
		}

		return nil, nil, nil
	}

	if c.Findings != nil {
		verdicts, err := findings.Verdicts(c.Findings, t.Verify.Findings)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w: %w", t.ID, ErrVerdict, err)
		}

		return verdicts, nil, nil
	}

	run := "zmina task done " + t.ID + " --findings <json>"

	if c.Force {
		if err := l.refuseSetter(c.By, ErrCheckForce); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", t.ID, err)
		}

		return nil, &task.Unchecked{By: c.By, Run: run}, nil
	}

	return nil, nil, fmt.Errorf("%s: %w: close it with %s (--force closes it without, for the owner and the dispatcher: "+
		"the findings then go to the author unverified)", t.ID, ErrNoFindings, run)
}

// checkVerdict is the error that says a verdict is no good for t, nil for none and for one that fits.
func checkVerdict(t task.Task, verdict string) error {
	switch {
	case verdict == "":
		return nil
	case verdict != task.VerdictAccept && verdict != task.VerdictReject:
		return fmt.Errorf("%w: --verdict is %s or %s, not %q", ErrVerdict, task.VerdictAccept, task.VerdictReject, verdict)
	case t.Review == nil:
		return fmt.Errorf("%s: %w: --verdict is for a review task, and this is none", t.ID, ErrVerdict)
	}

	return nil
}

// sameVerdict is the error that says a review task already closed as done takes no other verdict than it has: nil for none,
// for the same, and for a task that is no review (which checkVerdict refuses).
func sameVerdict(t task.Task, c Change) error {
	if err := checkVerdict(t, c.Verdict); err != nil || c.Verdict == "" || c.Verdict == t.Review.Verdict {
		return err
	}

	if t.Review.Verdict == "" {
		return fmt.Errorf("%s: %w: it was closed without a verdict", t.ID, ErrVerdict)
	}

	return fmt.Errorf("%s: %w: it was closed with %s already", t.ID, ErrVerdict, t.Review.Verdict)
}

// reviewDue is the review that closing t as done makes due, nil when none is. It is due when the crew has auto_review, a role
// closes the task (not the owner at the keyboard; the dispatcher only for another role's task, and not with --no-review), the
// task is no worker's (a role with a lead), the task has a worktree to read and is no review itself, and the rounds of its reviews are not used up.
func (l *Ledger) reviewDue(t task.Task, c Change) (*task.ReviewDue, error) {
	dispatcherSkips := c.By == l.Dispatcher && (c.NoReview || t.Role == l.Dispatcher)

	// A worker's task is its lead's to judge: the lead closes it, and no review is made of it.
	if l.AutoReview == 0 || t.Worktree == "" || t.Review != nil || c.By == Hand || dispatcherSkips || l.lead(t.Role) != "" {
		return nil, nil //nolint:nilnil // no review due is not an error
	}

	rounds := l.AutoReview
	if l.ReviewRounds != nil {
		rounds = l.ReviewRounds(t, rounds)
	}

	if rounds == 0 {
		return nil, nil //nolint:nilnil // the task's work says no review
	}

	round, err := l.reviewRound(t.ID)
	if err != nil || round > rounds {
		return nil, err
	}

	// A head a review accepted is not reviewed again: reopened and closed with no new commit, it spends no round.
	tr := tree(t)
	head, _ := tr.Head()
	if by, err := l.acceptedAt(t.ID, head); err != nil || by != "" {
		if by != "" {
			l.log(c.By, "review", t.ID, "no review: "+head[:min(len(head), 10)]+" was accepted by "+by)
		}

		return nil, err
	}

	return &task.ReviewDue{Round: round, Head: head}, nil
}

// acceptedAt is the review of task id that accepted the worktree at head, empty when none did (or head is not known). A
// reject whose every finding was held back by its verify (auto_review's verify) passed the head as an accept does.
func (l *Ledger) acceptedAt(id, head string) (string, error) {
	if head == "" {
		return "", nil
	}

	all, err := l.Store.All()
	if err != nil {
		return "", err
	}

	for _, t := range all {
		if r := t.Review; r != nil && r.Of == id && r.Head == head && r.Passes() {
			return t.ID, nil
		}
	}

	return "", nil
}

// reviewRound is the round the next review of task id is: one over the highest round of the reviews made of it, whatever
// became of them, so that no two stamps have the same round and the review a closing is due is found by it. A review taken
// up again from the later list keeps the round it had.
func (l *Ledger) reviewRound(id string) (int, error) {
	all, err := l.Store.All()
	if err != nil {
		return 0, err
	}

	round := 1

	for _, t := range all {
		if r := t.Review; r != nil && r.Of == id {
			round = max(round, r.Round+1)
		}
	}

	return round, nil
}

// ReviewPending reports whether zmina's own review loop has t's review in hand: due on its close, or made and not closed.
func (l *Ledger) ReviewPending(t task.Task) (bool, error) {
	all, err := l.Store.All()
	if err != nil {
		return false, err
	}

	byID := make(map[string]task.Task, len(all))
	for _, x := range all {
		byID[x.ID] = x
	}

	return l.reviewPending(t, byID), nil
}

// reviewPending reports whether t is a done task whose review is yet to be made or still under way: its worktree is what the
// reviewer reads, so a collection leaves it. A review that is closed, with a verdict or without, is no longer waited for, but
// for a reject whose findings are still being verified (verifyPending).
func (l *Ledger) reviewPending(t task.Task, all map[string]task.Task) bool {
	if l.AutoReview == 0 || t.State != task.Done || t.Closed == nil || t.Closed.Review == nil {
		return false
	}

	if t.Closed.Review.Task == "" {
		return true
	}

	r, ok := all[t.Closed.Review.Task]

	return ok && (r.State.Active() || l.verifyPending(r, all))
}

// verifyPending reports whether rev, a closed review of a done task, is a reject whose findings the loop has yet to verify or
// act on (auto_review's verify): the verifier reads the worktree at the reviewed head, and the author's task is reopened in it.
// That is while no verify task is made yet (for up to task.VerifyWait after the close: a reject from before the key was on is
// not waited for), while it is under way, and once decided to reopen the task until it is (in a round before the last). A pass,
// or a reject in the last round, reopens nothing and keeps nothing. A verify task made of rev whose link a crash kept off the
// review is found by its verify.of, as the loop finds it, and keeps the worktree as a linked one does until its outcome is
// written on the review.
func (l *Ledger) verifyPending(rev task.Task, all map[string]task.Task) bool {
	r := rev.Review
	if !l.AutoReviewVerify || rev.State != task.Done || r == nil || r.Verdict != task.VerdictReject {
		return false
	}

	switch v := r.Verify; {
	case v == nil && verifyOrphan(rev.ID, all):
		return true
	case v == nil:
		return rev.Closed != nil && l.Now().Sub(rev.Closed.At) < task.VerifyWait
	case v.Outcome == "":
		return true
	case v.Outcome == task.VerifyPass:
		return false
	default:
		return r.Round < l.AutoReview
	}
}

// verifyOrphan reports whether a verify task of review id is among all: made, with its link not yet written on the review.
func verifyOrphan(id string, all map[string]task.Task) bool {
	for _, t := range all {
		if t.Verify != nil && t.Verify.Of == id {
			return true
		}
	}

	return false
}
