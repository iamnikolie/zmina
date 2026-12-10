package cmd

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// Where a task's work reached its main line (task.Reached): zmina sees it in git and writes it, and what asks whether the work
// is in reads that record instead of ancestry, which a rebased landing, a branch stacked on another task's and a batch taken in
// rebased all lose.

const (
	// reachedLookFor is how long after a task is closed as done the beat still looks for its landing: one that has not reached its
	// line by then is looked for no more (the lander records it by hand: zmina task reached).
	reachedLookFor = 14 * 24 * time.Hour
	// reachedDepth bounds how many stacked branches a line is followed through.
	reachedDepth = 8
)

// reachView is what judging a landing reads of the ledger: the tasks by their repository and branch, to follow a base that is
// another task's branch, and the accept items about a batch (todo decided --rule accept --branch), newest first.
type reachView struct {
	branches map[[2]string]task.Task
	batches  []asks.Ask
}

// newReachView reads the view from the ledger as read: the tasks and the asks.
func newReachView(tasks []task.Task, items []asks.Ask) reachView {
	v := reachView{branches: make(map[[2]string]task.Task)}

	for _, t := range tasks {
		if t.Branch != "" && t.Repo != "" {
			v.branches[[2]string{t.Repo, t.Branch}] = t
		}
	}

	for _, a := range items {
		if r := a.Rule; r != nil && r.Kind == rule.KindAccept && r.Branch != "" && r.Head != "" {
			v.batches = append(v.batches, a)
		}
	}

	slices.SortStableFunc(v.batches, func(a, b asks.Ask) int { return b.Created.Compare(a.Created) })

	return v
}

// line is the branch a task's work goes into: its base, or, when the base is another task's branch in the same repository (a
// branch stacked on it), that task's line, through at most reachedDepth of them.
func (v reachView) line(t task.Task) string {
	line, seen := t.Base, map[string]bool{t.Branch: true}

	for range reachedDepth {
		p, ok := v.branches[[2]string{t.Repo, line}]
		if !ok || p.Base == "" || seen[line] {
			break
		}

		seen[line] = true
		line = p.Base
	}

	return line
}

// knownHeads are the heads a task's branch is known to have had, for when it is gone: the one the check after merge last saw, the
// one its landing put into a batch, the one the merge loop took, the one its done check ran at.
func knownHeads(t task.Task) []string {
	var out []string

	add := func(h string) {
		if h != "" && !slices.Contains(out, h) {
			out = append(out, h)
		}
	}

	if t.AfterMerge != nil {
		add(t.AfterMerge.Head)
	}

	if t.Landed != nil {
		add(t.Landed.Commit)
	}

	if t.Loop != nil {
		add(t.Loop.Head)
	}

	if t.Closed != nil && t.Closed.Check != nil {
		add(t.Closed.Check.Commit)
	}

	return out
}

// seeReached looks in git whether t's work reached its line and says where: the batch it landed in taken into the line (judged
// first, so that a batch says it was one), else its branch's head, or when the branch is gone a head known of it, in the line or
// with every commit of its own there by patch. nil when it is not seen there; head is the head it judged (empty when there is none).
// A head that is the task's fork is nothing of its own. It records nothing.
func seeReached(ctx context.Context, v reachView, t task.Task, by string, now time.Time) (*task.Reached, string, error) {
	line := v.line(t)
	if t.Repo == "" || line == "" {
		return nil, "", nil
	}

	var (
		live string
		err  error
	)

	if t.Branch != "" {
		if live, err = worktree.BranchHead(ctx, t.Repo, t.Branch); err != nil {
			return nil, "", err
		}
	}

	heads := knownHeads(t)
	if live != "" {
		heads = []string{live}
	}

	head := ""
	if len(heads) > 0 {
		head = heads[0]
	}

	if r, err := seeBatch(ctx, v, t, line, live, head); r != nil || err != nil {
		if r != nil {
			r.By, r.At = by, now
		}

		return r, head, err
	}

	for _, h := range heads {
		if h == t.Fork {
			continue
		}

		how, at, err := worktree.Reach(ctx, t.Repo, line, h, t.Fork)
		if err != nil {
			return nil, head, err
		}

		if how != "" {
			return &task.Reached{Into: line, Commit: at, Head: h, How: how, By: by, At: now}, h, nil
		}
	}

	return nil, head, nil
}

// seeBatch is t's landing in a batch taken into line: the newest accept item about the branch t landed into whose batch holds t's
// landing (its snapshot lists t at that landing's commit, or, with none stored, its head holds the commit), when its head reached
// line; an older item is never judged in its place. A branch that went on past its landing is judged by its own head, not by the
// batch. The record's head is the task's own (head), the batch's commit is not.
func seeBatch(ctx context.Context, v reachView, t task.Task, line, live, head string) (*task.Reached, error) {
	l := t.Landed
	if l == nil || l.Commit == "" {
		return nil, nil
	}

	if live != "" && live != l.Commit {
		if in, err := worktree.Holds(ctx, t.Repo, live, l.Commit); err != nil || !in {
			return nil, err
		}
	}

	for _, a := range v.batches {
		r := a.Rule
		if r.Branch != l.Into {
			continue
		}

		if !batchHolds(ctx, t, a) {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}

			continue
		}

		how, at, err := worktree.Reach(ctx, t.Repo, line, r.Head, r.Base)
		if err != nil || how == "" {
			return nil, err
		}

		return &task.Reached{Into: line, Commit: at, Head: cmp.Or(head, l.Commit), How: task.ReachedBatch, Batch: r.Branch, Ask: a.ID}, nil
	}

	return nil, nil
}

// batchHolds reports whether the batch of the accept item a holds t's landing: its snapshot lists t at the landing's commit, or,
// with none stored, the batch's head holds that commit in t's repository. One git cannot judge (another repository's batch) does
// not.
func batchHolds(ctx context.Context, t task.Task, a asks.Ask) bool {
	if s := a.Rule.Snapshot; s != nil {
		return slices.ContainsFunc(s.Landed, func(m asks.LandedTask) bool {
			return m.Task == t.ID && (m.Commit == "" || m.Commit == t.Landed.Commit)
		})
	}

	in, err := worktree.Holds(ctx, t.Repo, t.Landed.Commit, a.Rule.Head)

	return err == nil && in
}

// reachedWords is a record in words: `main 1234567 by patch, head 89abcde`, `main 1234567 by batch next (A-3)`.
func reachedWords(r task.Reached) string {
	w := r.Into + " " + txt.ShortSHA(r.Commit) + " by " + r.How
	if r.Batch != "" {
		w += " " + r.Batch
		if r.Ask != "" {
			w += " (" + r.Ask + ")"
		}
	}

	if r.Head != "" && r.Head != r.Commit {
		w += ", head " + txt.ShortSHA(r.Head)
	}

	return w
}

// reachedNow is t's landing as it stands for its branch now: its record while the record covers the branch (the branch is gone,
// or its head is the record's head or one before it), else what seeReached sees. stale is the record it set aside, for keepReached
// to write over; nil when there was none or it stands.
func reachedNow(ctx context.Context, v reachView, t task.Task, by string, now time.Time) (r *task.Reached, head string, stale *task.Reached,
	err error) {
	if r := t.Reached; r != nil {
		covers, err := reachedCovers(ctx, t, *r)
		if err != nil {
			return nil, "", nil, err
		}

		if covers {
			return r, r.Head, nil, nil
		}

		stale = r
	}

	r, head, err = seeReached(ctx, v, t, by, now)

	return r, head, stale, err
}

// reachedCovers reports whether a record still says where t's work is: the branch is gone (what is known of it is what the record
// read), or its head is the record's head or an ancestor of it. A record with no head covers what it can: the branch, unread.
func reachedCovers(ctx context.Context, t task.Task, r task.Reached) (bool, error) {
	if t.Branch == "" || t.Repo == "" || r.Head == "" {
		return true, nil
	}

	live, err := worktree.BranchHead(ctx, t.Repo, t.Branch)
	if err != nil || live == "" || live == r.Head {
		return err == nil, err
	}

	return worktree.Holds(ctx, t.Repo, live, r.Head)
}

// sameReached reports whether two records are one.
func sameReached(a, b task.Reached) bool {
	return a.Into == b.Into && a.Commit == b.Commit && a.Head == b.Head && a.How == b.How && a.At.Equal(b.At)
}

// keepReached records r on the task id under the lock, unless it has a record already or is gone; a record
// the caller found stale (it no longer covers the branch) is written over while it is still the task's. It logs it and says
// whether it did.
func keepReached(s *shift.Shift, id string, r, stale *task.Reached) bool {
	if r == nil {
		return false
	}

	t, err := s.Tasks.Get(id)
	if err != nil || (t.Reached != nil && (stale == nil || !sameReached(*t.Reached, *stale))) {
		return false
	}

	t.Reached = r
	if s.Tasks.Put(t) != nil {
		return false
	}

	s.Log(t.Role, "reached", t.ID, reachedWords(*r))

	return true
}

// reachedCandidates are the tasks a beat looks for the landing of: done with a branch of their own in a repository, not yet
// recorded, closed within reachedLookFor, newest first. A check after merge still waiting looks for its own.
func reachedCandidates(tasks []task.Task, now time.Time) []task.Task {
	var out []task.Task

	for _, t := range tasks {
		if t.State != task.Done || t.Reached != nil || t.Branch == "" || t.Repo == "" || t.AfterMerge.Pending() {
			continue
		}

		if now.Sub(closedAt(t)) > reachedLookFor {
			continue
		}

		out = append(out, t)
	}

	slices.SortStableFunc(out, func(a, b task.Task) int { return closedAt(b).Compare(closedAt(a)) })

	return out
}

// closedAt is when a task was closed, or last changed when it does not say.
func closedAt(t task.Task) time.Time {
	if t.Closed != nil && !t.Closed.At.IsZero() {
		return t.Closed.At
	}

	return t.Updated
}

// reachedFound is a landing a look saw: the task and its record, with the record it found stale and writes over (nil: none).
type reachedFound struct {
	id    string
	r     *task.Reached
	stale *task.Reached
}

// reachedLook is the beat's look with no lock for the landings of candidates, newest first, bounded by ctx: what it saw. A task
// git cannot read now (a repository gone, a git that failed) is looked at again on the next pass, and said nowhere: the look is
// a record of what is seen, not a check.
func reachedLook(ctx context.Context, v reachView, candidates []task.Task, now time.Time) []reachedFound {
	var out []reachedFound

	for _, t := range candidates {
		if ctx.Err() != nil {
			break
		}

		if r, _, err := seeReached(ctx, v, t, "ticker", now); err == nil && r != nil {
			out = append(out, reachedFound{id: t.ID, r: r})
		}
	}

	return out
}

// taskReachedCommand is zmina task reached T-n <commit>: the lander records a landing git cannot show (a squash, a merge that
// rewrote the work), the commit of the line that holds it. It is refused while the task has a record.
func (a *app) taskReachedCommand() *cobra.Command {
	var into string

	c := &cobra.Command{
		Use:   "reached <id> <commit> [--into <branch>]",
		Short: "Record where the task's work reached its main line when git cannot show it (a squash): the line's commit that holds it",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if os.Getenv(donecheck.InCheckEnv) != "" {
				return ledger.ErrInCheck
			}

			return a.withState(func(s *shift.Shift) error {
				t, err := s.Tasks.Get(args[0])
				if err != nil {
					return err
				}

				if who := s.By; who != ledger.Hand && who != s.Crew.Dispatcher && who != t.Role && who != t.By {
					return fmt.Errorf("only the task's role (%s), who filed it, the dispatcher or the owner records where it landed", t.Role)
				}

				if r := t.Reached; r != nil {
					return fmt.Errorf("%s reached %s already (%s): a record is not written over by hand", t.ID, r.Into, reachedWords(*r))
				}

				if t.Repo == "" {
					return fmt.Errorf("%s has no repository: there is no line for its work to reach", t.ID)
				}

				if into == "" {
					tasks, _, err := taskStore(s.Crew).ScanFiles()
					if err != nil {
						return err
					}

					into = newReachView(tasks, nil).line(t)
				}

				if into == "" {
					return fmt.Errorf("%s has no base: give the branch with --into", t.ID)
				}

				ctx, cancel := context.WithTimeout(cmd.Context(), landGit)
				defer cancel()

				r, err := handReached(ctx, t, into, args[1])
				if err != nil {
					return err
				}

				r.By, r.At = s.By, s.Now()
				t.Reached = r

				if err := s.Tasks.Put(t); err != nil {
					return err
				}

				s.Log(t.Role, "reached", t.ID, reachedWords(*r))
				fmt.Fprintf(a.out, "%s reached: %s\n", t.ID, reachedWords(*r))

				return nil
			})
		},
	}

	c.Flags().StringVar(&into, "into", "", "the line the work reached (default: the task's base, past a base that is another task's branch)")

	return c
}

// handReached is the record of a landing the lander names by commit: the commit must be in into, a branch of the task's
// repository. Its head is the branch's head, or, the branch gone, the first head known of it.
func handReached(ctx context.Context, t task.Task, into, rev string) (*task.Reached, error) {
	at, err := worktree.BranchHead(ctx, t.Repo, into)
	if err != nil {
		return nil, err
	}

	if at == "" {
		return nil, fmt.Errorf("%s has no branch %s", t.Repo, into)
	}

	commit, err := worktree.Commit(ctx, t.Repo, rev)
	if err != nil {
		return nil, err
	}

	in, err := worktree.Holds(ctx, t.Repo, commit, at)
	if err != nil {
		return nil, err
	}

	if !in {
		return nil, fmt.Errorf("%s is not in %s (%s): name the commit of %s that holds the work", txt.ShortSHA(commit), into, txt.ShortSHA(at), into)
	}

	head := ""
	if t.Branch != "" {
		if head, err = worktree.BranchHead(ctx, t.Repo, t.Branch); err != nil {
			return nil, err
		}
	}

	if known := knownHeads(t); head == "" && len(known) > 0 {
		head = known[0]
	}

	return &task.Reached{Into: into, Commit: commit, Head: head, How: task.ReachedHand}, nil
}
