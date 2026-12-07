package ledger

import (
	"time"

	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/task"
)

// reviewFixture is a ledger with auto_review on for two rounds and a task with a worktree, T-1, held by dev.
func reviewFixture(t *testing.T) (*Ledger, *fakeTrees, task.Task) {
	t.Helper()

	l, trees := fixture(t, "")
	l.Dispatcher = "boss"
	l.AutoReview = 2

	tk, err := l.New(NewTask{Role: "dev", Asked: "fix the login", Repo: "api", Worktree: true})
	require.NoError(t, err)

	return l, trees, tk
}

// madeReview makes a review task of id in a round, as the loop does.
func madeReview(t *testing.T, l *Ledger, of string, round int) task.Task {
	t.Helper()

	rv, err := l.New(NewTask{Role: "reviewer", Asked: "review " + of, Review: &task.Review{Of: of, Round: round}})
	require.NoError(t, err)

	return rv
}

// A task a role closes as done is stamped as due its review, in the same write as the closing.
func TestARoleClosingAWorktreeTaskStampsItsReviewDue(t *testing.T) {
	l, _, tk := reviewFixture(t)

	got, err := l.Set(tk.ID, Change{State: task.Done, By: "dev"})
	require.NoError(t, err)
	require.NotNil(t, got.Closed.Review)
	assert.Equal(t, task.ReviewDue{Round: 1}, *got.Closed.Review)

	read, err := l.Store.Get(tk.ID)
	require.NoError(t, err)
	assert.Equal(t, task.ReviewDue{Round: 1}, *read.Closed.Review, "it is in the file")
}

func TestNoReviewIsDueExceptForARolesCloseOfAWorktreeTask(t *testing.T) {
	l, _, tk := reviewFixture(t)

	plain, err := l.New(NewTask{Role: "dev", Asked: "no worktree"})
	require.NoError(t, err)

	rv := madeReview(t, l, tk.ID, 1)

	for name, c := range map[string]struct {
		id       string
		by       string
		noReview bool
	}{
		"the owner's hand":              {id: tk.ID, by: Hand},
		"the dispatcher with no-review": {id: tk.ID, by: "boss", noReview: true},
		"no worktree":                   {id: plain.ID, by: "dev"},
		"a review task":                 {id: rv.ID, by: "reviewer"},
	} {
		change := Change{State: task.Done, By: c.by, NoReview: c.noReview}
		if c.id == rv.ID {
			change.Verdict = task.VerdictAccept
		}

		got, err := l.Set(c.id, change)
		require.NoError(t, err, name)
		require.NotNil(t, got.Closed, name)
		assert.Nil(t, got.Closed.Review, name)

		// Back to where it was for the next.
		_, err = l.Set(c.id, Change{State: task.Open, By: "boss"})
		require.NoError(t, err, name)
	}

	// The dispatcher closing a role's worktree task is that role's close: reviewed.
	got, err := l.Set(tk.ID, Change{State: task.Done, By: "boss"})
	require.NoError(t, err)
	require.NotNil(t, got.Closed.Review, "the dispatcher's close of dev's task")

	_, err = l.Set(tk.ID, Change{State: task.Open, By: "boss"})
	require.NoError(t, err)

	// Its own task is not.
	own, err := l.New(NewTask{Role: "boss", Asked: "its own", Repo: tk.Repo, Worktree: true})
	require.NoError(t, err)

	got, err = l.Set(own.ID, Change{State: task.Done, By: "boss"})
	require.NoError(t, err)
	assert.Nil(t, got.Closed.Review, "the dispatcher's own task")

	l.AutoReview = 0

	got, err = l.Set(tk.ID, Change{State: task.Done, By: "dev"})
	require.NoError(t, err)
	assert.Nil(t, got.Closed.Review, "with the key off nothing is stamped")
}

// The rounds are the reviews made of a task: when they are used up the close is as it always was.
func TestNoReviewIsDueOncePastTheRounds(t *testing.T) {
	l, _, tk := reviewFixture(t)

	for round := 1; round <= 2; round++ {
		got, err := l.Set(tk.ID, Change{State: task.Done, By: "dev"})
		require.NoError(t, err)
		require.NotNil(t, got.Closed.Review, "round %d", round)
		assert.Equal(t, round, got.Closed.Review.Round)

		rv := madeReview(t, l, tk.ID, round)
		_, err = l.Set(rv.ID, Change{State: task.Done, By: "reviewer", Verdict: task.VerdictReject, Note: "no"})
		require.NoError(t, err)

		// Reopened, as the loop does it.
		_, err = l.Set(tk.ID, Change{State: task.Open, By: "zmina", Note: "again"})
		require.NoError(t, err)
	}

	got, err := l.Set(tk.ID, Change{State: task.Done, By: "dev"})
	require.NoError(t, err)
	assert.Nil(t, got.Closed.Review)
}

// The next round is one over the highest round made, so a review taken up again with the round it had costs none.
func TestTheRoundIsOneOverTheHighestMade(t *testing.T) {
	l, _, tk := reviewFixture(t)

	madeReview(t, l, tk.ID, 1)
	madeReview(t, l, tk.ID, 1)

	got, err := l.reviewRound(tk.ID)
	require.NoError(t, err)
	assert.Equal(t, 2, got)

	madeReview(t, l, tk.ID, 2)

	got, err = l.reviewRound(tk.ID)
	require.NoError(t, err)
	assert.Equal(t, 3, got)
}

// A done task goes back to open through Set, which takes its closing and so its review off: the loop's reject relies on it.
func TestReopeningADoneTaskClearsItsClosing(t *testing.T) {
	l, _, tk := reviewFixture(t)

	_, err := l.Set(tk.ID, Change{State: task.Done, By: "dev", Note: "shipped"})
	require.NoError(t, err)

	got, err := l.Set(tk.ID, Change{State: task.Open, By: "zmina", Note: "review rejected this"})
	require.NoError(t, err)
	assert.Equal(t, task.Open, got.State)
	assert.Nil(t, got.Closed)
	assert.Equal(t, "review rejected this", got.Note)

	read, err := l.Store.Get(tk.ID)
	require.NoError(t, err)
	assert.Nil(t, read.Closed)

	// Its next close is stamped again, for the next round.
	again, err := l.Set(tk.ID, Change{State: task.Done, By: "dev"})
	require.NoError(t, err)
	assert.Equal(t, 1, again.Closed.Review.Round, "no review was made in between, so it is still round 1")
}

// A role closing a done task again, to say more, keeps the review it is due, and with it the review it names. The owner and the
// dispatcher doing it take the loop into their hands: the review is dropped, so nothing waits on one and the worktree is free to
// collect. Closing it again with nothing new changes nothing, whoever does it.
func TestDoneAgainKeepsTheReviewDueForARoleAndEndsItForTheOwnerAndTheDispatcher(t *testing.T) {
	for who, ends := range map[string]bool{"dev": false, "boss": true, Hand: true} {
		l, _, tk := reviewFixture(t)

		_, err := l.Set(tk.ID, Change{State: task.Done, By: "dev"})
		require.NoError(t, err)

		read, _ := l.Store.Get(tk.ID)
		read.Closed.Review.Task = "T-9"
		require.NoError(t, l.Store.Put(read))

		_, err = l.Set(tk.ID, Change{State: task.Done, By: who})
		require.ErrorIs(t, err, ErrAlreadyDone, who)

		got, err := l.Set(tk.ID, Change{State: task.Done, By: who, Note: "merged"})
		require.NoError(t, err, who)
		assert.Equal(t, who, got.Closed.By)

		if ends {
			assert.Nil(t, got.Closed.Review, who)

			continue
		}

		require.NotNil(t, got.Closed.Review, who)
		assert.Equal(t, task.ReviewDue{Round: 1, Task: "T-9"}, *got.Closed.Review)
	}
}

// A done task closed again by the owner that had no review due says nothing of one.
func TestDoneAgainByTheOwnerWithNoReviewDueIsAsItWas(t *testing.T) {
	l, _, tk := reviewFixture(t)
	l.AutoReview = 0

	_, err := l.Set(tk.ID, Change{State: task.Done, By: "dev"})
	require.NoError(t, err)

	got, err := l.Set(tk.ID, Change{State: task.Done, By: Hand, Note: "merged"})
	require.NoError(t, err)
	assert.Nil(t, got.Closed.Review)
}

func TestAReviewTaskClosesOnAVerdict(t *testing.T) {
	l, _, tk := reviewFixture(t)
	rv := madeReview(t, l, tk.ID, 1)

	_, err := l.Set(rv.ID, Change{State: task.Done, By: "reviewer"})
	require.ErrorIs(t, err, ErrNoVerdict)
	assert.ErrorContains(t, err, "--verdict")

	got, _ := l.Store.Get(rv.ID)
	assert.Equal(t, task.Open, got.State)

	_, err = l.Set(rv.ID, Change{State: task.Done, By: "reviewer", Verdict: "maybe"})
	require.ErrorIs(t, err, ErrVerdict)

	_, err = l.Set(rv.ID, Change{State: task.Done, By: "reviewer", Verdict: task.VerdictReject})
	require.ErrorIs(t, err, ErrVerdict, "a reject says what is wrong")

	got, err = l.Set(rv.ID, Change{State: task.Done, By: "reviewer", Verdict: task.VerdictReject, Note: "the token is logged"})
	require.NoError(t, err)
	assert.Equal(t, task.VerdictReject, got.Review.Verdict)
	assert.Nil(t, got.Closed.Unchecked)

	read, _ := l.Store.Get(rv.ID)
	assert.Equal(t, task.VerdictReject, read.Review.Verdict, "it is in the file")
}

func TestARejectWithASavedResultNeedsNoNote(t *testing.T) {
	l, _, tk := reviewFixture(t)
	rv := madeReview(t, l, tk.ID, 1)

	// Closing the task checks only that a result is there, as it does for criteria.
	saved, _ := l.Store.Get(rv.ID)
	saved.Result = &record.Ref{Revision: "r1"}
	require.NoError(t, l.Store.Put(saved))

	got, err := l.Set(rv.ID, Change{State: task.Done, By: "reviewer", Verdict: task.VerdictReject})
	require.NoError(t, err)
	assert.Equal(t, task.VerdictReject, got.Review.Verdict)
}

// The owner and the dispatcher close a review with no verdict; a role cannot, and the closing says what was bypassed.
func TestOnlyTheOwnerAndTheDispatcherCloseAReviewWithoutAVerdict(t *testing.T) {
	l, _, tk := reviewFixture(t)
	rv := madeReview(t, l, tk.ID, 1)

	_, err := l.Set(rv.ID, Change{State: task.Done, By: "reviewer", Force: true})
	require.ErrorIs(t, err, ErrCheckForce)

	got, err := l.Set(rv.ID, Change{State: task.Done, By: "boss", Force: true})
	require.NoError(t, err)
	assert.Empty(t, got.Review.Verdict)
	require.NotNil(t, got.Closed.Unchecked)
	assert.Equal(t, "boss", got.Closed.Unchecked.By)
	assert.Equal(t, "zmina task done "+rv.ID+" --verdict accept|reject", got.Closed.Unchecked.Run)
}

func TestAVerdictIsForAReviewTaskAndStaysTheOneGiven(t *testing.T) {
	l, _, tk := reviewFixture(t)

	_, err := l.Set(tk.ID, Change{State: task.Done, By: "dev", Verdict: task.VerdictAccept})
	require.ErrorIs(t, err, ErrVerdict)
	assert.ErrorContains(t, err, "is for a review task")

	_, err = l.Set(tk.ID, Change{State: task.Open, Verdict: task.VerdictAccept})
	require.Error(t, err, "a verdict goes with a close")

	got, _ := l.Store.Get(tk.ID)
	assert.Equal(t, task.Open, got.State)

	rv := madeReview(t, l, tk.ID, 1)
	_, err = l.Set(rv.ID, Change{State: task.Done, By: "reviewer", Verdict: task.VerdictAccept})
	require.NoError(t, err)

	_, err = l.Set(rv.ID, Change{State: task.Done, By: "reviewer", Verdict: task.VerdictAccept})
	require.ErrorIs(t, err, ErrAlreadyDone, "the same verdict again is nothing")

	_, err = l.Set(rv.ID, Change{State: task.Done, By: "reviewer", Verdict: task.VerdictReject, Note: "wait"})
	require.ErrorIs(t, err, ErrVerdict)
	assert.ErrorContains(t, err, "accept already")
}

// A done task whose review is still to come keeps its worktree through a collection: the reviewer reads it.
func TestGCLeavesTheWorktreeOfATaskWhoseReviewIsPending(t *testing.T) {
	l, trees, tk := reviewFixture(t)
	trees.merged[tk.Branch] = true

	_, err := l.Set(tk.ID, Change{State: task.Done, By: "dev"})
	require.NoError(t, err)

	got, err := l.GC(true, false)
	require.NoError(t, err)
	assert.Empty(t, got, "the review is not made yet")

	rv := madeReview(t, l, tk.ID, 1)
	read, _ := l.Store.Get(tk.ID)
	read.Closed.Review.Task = rv.ID
	require.NoError(t, l.Store.Put(read))

	got, err = l.GC(true, false)
	require.NoError(t, err)
	assert.Empty(t, got, "the review is under way")

	_, err = l.Set(rv.ID, Change{State: task.Done, By: "reviewer", Verdict: task.VerdictAccept, Note: "ok"})
	require.NoError(t, err)

	got, err = l.GC(true, false)
	require.NoError(t, err)
	require.Len(t, got, 1, "the review is over: the merged work goes as any")
	assert.Equal(t, tk.ID, got[0].ID)

	// With the key off nothing waits on a review.
	l.AutoReview = 0
	read.Closed.Review.Task = ""
	require.NoError(t, l.Store.Put(read))

	got, err = l.GC(true, false)
	require.NoError(t, err)
	assert.Len(t, got, 1)
}

// A verify task closes on a verdict for every finding, kept on it; the owner and the dispatcher close it without, by force.
func TestAVerifyTaskClosesOnAVerdictForEachFinding(t *testing.T) {
	l, _, tk := reviewFixture(t)
	rv := madeReview(t, l, tk.ID, 1)

	v, err := l.New(NewTask{Role: "checker", Asked: "verify", Verify: &task.Verify{Of: rv.ID, Task: tk.ID, Round: 1,
		Findings: []task.Finding{{ID: "F1", Text: "F1 — a.go:1. x"}, {ID: "F2", Text: "F2 — b.go:2. y"}}}})
	require.NoError(t, err)

	_, err = l.Set(v.ID, Change{State: task.Done, By: "checker"})
	require.ErrorIs(t, err, ErrNoFindings)

	_, err = l.Set(v.ID, Change{State: task.Done, By: "checker", Findings: []byte(`[{"id":"F1","verdict":"confirmed"}]`)})
	require.ErrorIs(t, err, ErrVerdict)
	assert.ErrorContains(t, err, "no verdict on F2")

	_, err = l.Set(v.ID, Change{State: task.Open, By: "checker", Findings: []byte(`[]`)})
	require.ErrorContains(t, err, "--findings goes with closing")

	_, err = l.Set(tk.ID, Change{State: task.Done, By: "dev", Findings: []byte(`[]`)})
	require.ErrorIs(t, err, ErrVerdict, "a task that is no verify takes no findings")

	_, err = l.Set(v.ID, Change{State: task.Done, By: "checker", Force: true})
	require.ErrorIs(t, err, ErrCheckForce, "a role does not force it")

	got, err := l.Set(v.ID, Change{State: task.Done, By: "checker",
		Findings: []byte(`[{"id":"F1","verdict":"confirmed"},{"id":"F2","verdict":"cosmetic","why":"wording"}]`)})
	require.NoError(t, err)
	assert.Equal(t, []task.FindingVerdict{{ID: "F1", Verdict: "confirmed"}, {ID: "F2", Verdict: "cosmetic", Why: "wording"}}, got.Verify.Verdicts)

	read, _ := l.Store.Get(v.ID)
	assert.Len(t, read.Verify.Verdicts, 2, "they are in the file")

	_, err = l.Set(v.ID, Change{State: task.Done, By: "checker", Findings: []byte(`[]`)})
	require.ErrorIs(t, err, ErrVerdict, "closed already")

	v2, err := l.New(NewTask{Role: "checker", Asked: "verify", Verify: &task.Verify{Of: rv.ID, Task: tk.ID, Round: 1,
		Findings: []task.Finding{{ID: "F1"}}}})
	require.NoError(t, err)

	got, err = l.Set(v2.ID, Change{State: task.Done, By: "boss", Force: true})
	require.NoError(t, err)
	assert.Empty(t, got.Verify.Verdicts)
	assert.Equal(t, "zmina task done "+v2.ID+" --findings <json>", got.Closed.Unchecked.Run)
}

// A head whose reject had every finding held back is passed, as an accepted one: not reviewed again.
func TestAHeadPassedByVerifyIsNotReviewedAgain(t *testing.T) {
	l, _, tk := reviewFixture(t)

	rv := madeReview(t, l, tk.ID, 1)
	rv.Review.Head, rv.Review.Verdict = "abc123", task.VerdictReject
	require.NoError(t, l.Store.Put(rv))

	by, err := l.acceptedAt(tk.ID, "abc123")
	require.NoError(t, err)
	assert.Empty(t, by, "a reject passes nothing")

	rv.Review.Verify = &task.ReviewVerify{Outcome: task.VerifyReopen}
	require.NoError(t, l.Store.Put(rv))
	by, _ = l.acceptedAt(tk.ID, "abc123")
	assert.Empty(t, by, "nor one that reopened it")

	rv.Review.Verify = &task.ReviewVerify{Outcome: task.VerifyPass}
	require.NoError(t, l.Store.Put(rv))
	by, _ = l.acceptedAt(tk.ID, "abc123")
	assert.Equal(t, rv.ID, by)
}

// While a reject's findings are verified, the worktree they are read in stays out of a collection: before the verify task is
// made (up to task.VerifyWait), while it is under way, and once decided to reopen the task until it is. A pass, a reject in the
// last round, one from long before, or the key off keep nothing.
func TestAWorktreeIsKeptWhileItsRejectIsVerified(t *testing.T) {
	l, trees, tk := reviewFixture(t)
	l.AutoReviewVerify = true
	trees.merged[tk.Branch] = true

	root, err := l.Set(tk.ID, Change{State: task.Done, By: "dev"})
	require.NoError(t, err)

	rv := madeReview(t, l, tk.ID, 1)
	rv, err = l.Set(rv.ID, Change{State: task.Done, By: "reviewer", Verdict: task.VerdictReject, Note: "F1 — major — a.go:1. wrong"})
	require.NoError(t, err)

	root.Closed.Review.Task = rv.ID
	require.NoError(t, l.Store.Put(root))

	pendingAs := func(v *task.ReviewVerify, round int, closed time.Time) bool {
		t.Helper()

		r := rv
		rr := *r.Review
		rr.Verify, rr.Round = v, round
		r.Review = &rr
		c := *r.Closed
		c.At = closed
		r.Closed = &c
		require.NoError(t, l.Store.Put(r))

		pending, err := l.ReviewPending(root)
		require.NoError(t, err)

		return pending
	}

	at := l.Now()

	assert.True(t, pendingAs(nil, 1, at), "no verify task made yet")
	assert.False(t, pendingAs(nil, 1, at.Add(-2*task.VerifyWait)), "a reject from long before is not waited for")
	assert.True(t, pendingAs(&task.ReviewVerify{Task: "T-9", Findings: 1}, 1, at), "the verify is under way")
	assert.True(t, pendingAs(&task.ReviewVerify{Task: "T-9", Outcome: task.VerifyReopen, Findings: 1}, 1, at), "decided, not yet reopened")
	assert.True(t, pendingAs(&task.ReviewVerify{Outcome: task.VerifyUnverified, Findings: 1}, 1, at), "unverified, not yet reopened")
	assert.False(t, pendingAs(&task.ReviewVerify{Task: "T-9", Outcome: task.VerifyReopen, Findings: 1}, 2, at), "the last round reopens nothing")
	assert.False(t, pendingAs(&task.ReviewVerify{Task: "T-9", Outcome: task.VerifyPass, Findings: 1}, 1, at), "a pass reopens nothing")

	assert.True(t, pendingAs(&task.ReviewVerify{Task: "T-9", Findings: 1}, 1, at))

	got, err := l.GC(true, false)
	require.NoError(t, err)
	assert.Empty(t, got, "a collection leaves the worktree a verify reads")

	l.AutoReviewVerify = false
	assert.False(t, pendingAs(&task.ReviewVerify{Task: "T-9", Findings: 1}, 1, at), "without the key nothing waits for a verify")

	got, err = l.GC(true, false)
	require.NoError(t, err)
	assert.Len(t, got, 1)
}

// A crash between making the verify task and writing its link on the review leaves a verify task the review does not name.
// It is found by its verify.of, as the loop finds it, and keeps the worktree after the reject's own wait is over, as a linked
// one does.
func TestAWorktreeIsKeptForAVerifyWhoseLinkWasLost(t *testing.T) {
	l, trees, tk := reviewFixture(t)
	l.AutoReviewVerify = true
	trees.merged[tk.Branch] = true

	root, err := l.Set(tk.ID, Change{State: task.Done, By: "dev"})
	require.NoError(t, err)

	rv := madeReview(t, l, tk.ID, 1)
	rv, err = l.Set(rv.ID, Change{State: task.Done, By: "reviewer", Verdict: task.VerdictReject, Note: "F1 — major — a.go:1. wrong"})
	require.NoError(t, err)

	at := l.Now()
	l.Now = func() time.Time { return at.Add(59 * time.Minute) }

	v, err := l.New(NewTask{Role: "checker", Asked: "verify", Verify: &task.Verify{Of: rv.ID, Task: tk.ID, Round: 1,
		Findings: []task.Finding{{ID: "F1", Text: "a.go:1 wrong"}}}})
	require.NoError(t, err)

	l.Now = func() time.Time { return at.Add(65 * time.Minute) }
	require.Greater(t, l.Now().Sub(rv.Closed.At), task.VerifyWait, "the reject's own wait is over")

	root.Closed.Review.Task = rv.ID
	require.NoError(t, l.Store.Put(root))

	for _, linked := range []bool{false, true} {
		if linked {
			rv.Review.Verify = &task.ReviewVerify{Task: v.ID, Findings: 1}
			require.NoError(t, l.Store.Put(rv))
		}

		pending, err := l.ReviewPending(root)
		require.NoError(t, err)
		assert.True(t, pending, "linked %v", linked)

		got, err := l.GC(true, false)
		require.NoError(t, err)
		assert.Empty(t, got, "linked %v: a collection leaves the worktree a verify reads", linked)
	}

	rv.Review.Verify = nil
	require.NoError(t, l.Store.Put(rv))
	require.NoError(t, l.Store.Remove(v.ID))

	pending, err := l.ReviewPending(root)
	require.NoError(t, err)
	assert.False(t, pending, "no verify task and the reject's wait over: nothing to keep")
}

// A closed task made active again is logged apart, with the state it had (ReopenedEvent); a task that stays active, or
// goes from one active state to another, is not.
func TestReopenIsLoggedWithTheStateItHad(t *testing.T) {
	l, _, tk := reviewFixture(t)

	var logged []string

	l.Log = func(_, event, id, detail string) {
		if event == ReopenedEvent {
			logged = append(logged, id+" "+detail)
		}
	}

	_, err := l.Set(tk.ID, Change{State: task.Waiting, By: "dev", Note: "on the owner"})
	require.NoError(t, err)
	_, err = l.Set(tk.ID, Change{State: task.Open, By: "dev"})
	require.NoError(t, err)
	assert.Empty(t, logged, "active to active")

	_, err = l.Set(tk.ID, Change{State: task.Done, By: "dev", Note: "shipped"})
	require.NoError(t, err)
	_, err = l.Set(tk.ID, Change{State: task.Open, By: "zmina", Note: "review rejected this"})
	require.NoError(t, err)
	assert.Equal(t, []string{tk.ID + " done -> open"}, logged)
}
