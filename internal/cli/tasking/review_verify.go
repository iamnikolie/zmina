package tasking

import (
	"fmt"
	"slices"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/assign"
	"github.com/iamnikolie/zmina/internal/cli/ops/delivery"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/findings"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/review"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/taskproof"
	"github.com/iamnikolie/zmina/internal/txt"
)

// auto_review's verify: the findings of a review that rejects are checked against the code at the reviewed head by a second
// seat (verify task, task.Verify) before the author's task is reopened. Only the confirmed ones reach the author; the rest is
// held back and recorded on the review (task.Review.Verify), and a review whose every finding was held back does not reject.
// Whatever keeps the findings from being verified (they do not split, no seat, no verdicts in review.VerifyWait) sends them as the
// reviewer wrote them, as without the key, and is recorded too. The outcome is written on the review before it is acted on,
// so a crash between the two acts on it again, once.

// reviewVerify is the loop's step for a reject while the crew verifies findings: it makes the verify task, or decides on the
// one that was closed or timed out, and acts on what was decided.
func (a *area) reviewVerify(s *shift.Shift, root, rev task.Task, byID map[string]task.Task, rounds int) ([]string, error) {
	if review.VerifyDecided(rev) {
		return a.verifyAct(s, root, rev, byID, rounds)
	}

	// A worktree that is gone has nothing to verify against, and the reject reopens nothing.
	if !isDir(root.Worktree) {
		return a.reviewRejected(s, root, rev, rounds)
	}

	v, made := review.VerifyMade(byID, rev)
	if !made {
		found, err := a.reviewFindings(s, rev)
		if err != nil {
			return a.verifyRecord(s, root, rev, byID, rounds, task.ReviewVerify{Outcome: task.VerifyUnverified, Why: err.Error()})
		}

		// A planted review's finding that names the plant is neither verified nor told to the author; with nothing else found, the
		// work passes.
		rest, planted := review.PlantFilter(s, rev, found)
		if planted && len(rest) == 0 && len(found) > 0 {
			return a.verifyRecord(s, root, rev, byID, rounds, task.ReviewVerify{Outcome: task.VerifyPass, Why: review.PlantOnly})
		}

		return a.startVerify(s, root, rev, rest, rounds, byID)
	}

	n := len(v.Verify.Findings)

	switch {
	case v.State.Active() && s.Now().Sub(v.Created) < review.VerifyWait:
		return nil, nil
	case v.State.Active():
		why := "no verdicts in " + review.VerifyWait.String()
		dropped, err := a.Ledger(s).Set(v.ID, ledger.Change{State: task.Dropped, By: "zmina",
			Note: why + ": the findings went to the author unverified; nothing more is to be done on this task"})
		if err != nil {
			return nil, err
		}

		delivery.AfterDrop(a.Err, s, v, dropped)

		return a.verifyRecord(s, root, rev, byID, rounds, task.ReviewVerify{Task: v.ID, Outcome: task.VerifyUnverified, Why: why, Findings: n,
			Family: v.Verify.Family})
	case v.State != task.Done || len(v.Verify.Verdicts) != n:
		why := v.ID + " was " + string(v.State) + " without verdicts"

		return a.verifyRecord(s, root, rev, byID, rounds, task.ReviewVerify{Task: v.ID, Outcome: task.VerifyUnverified, Why: why, Findings: n,
			Family: v.Verify.Family})
	}

	sent, held, kept := findings.Outcome(v.Verify.Findings, v.Verify.Verdicts)

	rv := task.ReviewVerify{Task: v.ID, Outcome: task.VerifyReopen, Findings: n, Sent: findings.IDs(sent), Held: held, Kept: kept,
		Family: v.Verify.Family}
	if len(sent) == 0 {
		rv.Outcome = task.VerifyPass
	}

	return a.verifyRecord(s, root, rev, byID, rounds, rv)
}

// reviewFindings are the findings of review rev: split from its result's sections, in the order of its shape, else from the
// note it was closed with.
func (a *area) reviewFindings(s *shift.Shift, rev task.Task) ([]task.Finding, error) {
	parts, err := a.reviewParts(s, rev)
	if err != nil {
		return nil, err
	}

	return findings.Split(parts...)
}

// reviewParts is what review rev wrote: its result's sections, in the order of its shape, else the note it was closed with.
func (a *area) reviewParts(s *shift.Shift, rev task.Task) ([]string, error) {
	if rev.Result != nil {
		d, err := record.Load(s.Crew.StateDir(), "result", taskproof.RecordTask(rev, "result", rev.Result.Revision), rev.Result.Revision)
		if err != nil {
			return nil, fmt.Errorf("its result does not read: %w", err)
		}

		parts := make([]string, 0, len(d.Shape.Sections))
		for _, sec := range d.Shape.Sections {
			parts = append(parts, d.Values[sec.Name])
		}

		return parts, nil
	}

	if rev.Closed == nil {
		return nil, fmt.Errorf("%w: no result and no note", findings.ErrSplit)
	}

	return []string{rev.Closed.Note}, nil
}

// startVerify makes the verify task of rev's findings for the seat route.Verifier picks, and gives it to the seat as the review
// was given. No seat, or a task that could not be made: the findings go unverified.
func (a *area) startVerify(s *shift.Shift, root, rev task.Task, found []task.Finding, rounds int, byID map[string]task.Task) ([]string, error) {
	unverified := func(why string) ([]string, error) {
		return a.verifyRecord(s, root, rev, byID, rounds, task.ReviewVerify{Outcome: task.VerifyUnverified, Why: why, Findings: len(found)})
	}

	seat, same, why, ok := route.Verifier(s.Crew.RouteTable(), route.Env{Seats: assign.RouteSeats(s, s.Now()), Dispatcher: s.Crew.Dispatcher,
		MaxCopy: crew.MaxInstance}, root.Role, rev.Role)
	if !ok {
		return unverified("no seat verifies: " + why)
	}

	family := "other"
	if same {
		family = "same"
	}

	ask := task.Verify{Of: rev.ID, Task: root.ID, Round: rev.Review.Round, Head: rev.Review.Head, Findings: found, Family: family}
	crewCmd := review.Zmina(s)

	t, pane, err := assign.OpenTask(a.App, s, assign.RolePick{Role: seat.Name}, ledger.NewTask{
		Title:    fmt.Sprintf("Verify the findings of review %s of %s", rev.ID, root.ID),
		Note:     fmt.Sprintf("verify of review %s of %s, round %d of %d", rev.ID, root.ID, rev.Review.Round, rounds),
		Repo:     root.Repo,
		Project:  root.Project,
		Verify:   &ask,
		Works:    root.Works,
		AskedFor: func(id string) string { return review.VerifyAsked(id, root, rev, ask, crewCmd) },
	})
	if err != nil && t.ID == "" {
		return unverified("its task could not be made: " + cli.RefusalReason(err))
	}

	rev.Review.Verify = &task.ReviewVerify{Task: t.ID, Findings: len(found), Family: family}
	if perr := s.Tasks.Put(rev); perr != nil {
		return nil, perr
	}

	s.Log(t.Role, "review-verify", t.ID, fmt.Sprintf("%d %s of %s (%s, round %d) at %s, family: %s: %s", len(found),
		txt.Plural(len(found), "finding", "findings"), rev.ID, root.ID, rev.Review.Round, review.ShortHead(ask.Head), family, why))

	said := fmt.Sprintf("verify %s of review %s for %s: %d %s", t.ID, rev.ID, t.Role, len(found), txt.Plural(len(found), "finding", "findings"))

	if err != nil {
		return []string{said}, err
	}

	if why, started := assign.HandTo(a.Err, s, t, pane, true); why != "" {
		said += "; " + t.Role + review.NotHandedWords(started, why)
	}

	return []string{said}, nil
}

// verifyRecord writes what became of the findings of rev on it, with its event, and acts on it. Written first, the outcome is
// acted on once more after a crash, and decided only once.
func (a *area) verifyRecord(s *shift.Shift, root, rev task.Task, byID map[string]task.Task, rounds int, rv task.ReviewVerify) ([]string, error) {
	rev.Review.Verify = &rv
	if err := s.Tasks.Put(rev); err != nil {
		return nil, err
	}

	byID[rev.ID] = rev

	if rv.Outcome == task.VerifyUnverified {
		s.Log(rev.Role, "review-unverified", rev.ID, fmt.Sprintf("round %d of %s: %s; the findings go to %s as written",
			rev.Review.Round, root.ID, rv.Why, root.Role))
	} else {
		s.Log(rev.Role, "review-held", rev.ID, fmt.Sprintf("round %d of %s, verify %s", rev.Review.Round, root.ID, review.VerifyLine(rv)))
	}

	return a.verifyAct(s, root, rev, byID, rounds)
}

// verifyAct does what the recorded outcome of rev's findings says: a pass is told as an accept is, a reopen hands the author
// the confirmed findings alone, and unverified findings are a reject as without the key.
func (a *area) verifyAct(s *shift.Shift, root, rev task.Task, byID map[string]task.Task, rounds int) ([]string, error) {
	rv := rev.Review.Verify

	switch rv.Outcome {
	case task.VerifyPass:
		return review.Passed(s, root, rev)
	case task.VerifyReopen:
		v := &review.VerifiedFindings{Record: *rv}

		if vt, ok := byID[rv.Task]; ok && vt.Verify != nil {
			for _, f := range vt.Verify.Findings {
				if slices.Contains(rv.Sent, f.ID) {
					v.Sent = append(v.Sent, f)
				}
			}
		}

		return a.reviewReopen(s, root, rev, rounds, v)
	}

	return a.reviewRejected(s, root, rev, rounds)
}
