package rulework

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// BatchSnapshot is a read ledger of the batch as its item stores it: every member landed at a commit among commits (base..head) as
// batchMember reads it, every review whose head is among them as batchReview reads it with its round, in round order and the
// newest of a round last, every landing still under way, and the repository. A landing of an earlier batch is not this one's.
// The repository is always kept, so a filed snapshot is never empty.
func BatchSnapshot(repo string, commits []string, l BatchLedger) *asks.Snapshot {
	s := &asks.Snapshot{Repo: repo}

	for _, t := range l.Landed {
		if !slices.Contains(commits, t.Landed.Commit) {
			continue
		}

		m := batchMember(t, l.Items)
		s.Landed = append(s.Landed, asks.LandedTask{Task: m.Task, Status: m.Status, Seat: m.Seat, Closer: m.Closer, Commit: m.Commit,
			Prev: m.Prev, Criteria: m.Criteria, CriteriaBy: m.CriteriaBy, Check: m.Check, CheckBy: m.CheckBy, CriteriaSum: m.CriteriaSum, CheckSum: m.CheckSum,
			CheckSetBy: m.CheckSetBy, OpenDecided: m.OpenDecided, Repo: m.Repo})
	}

	reviews := slices.DeleteFunc(slices.Clone(l.Reviews), func(t task.Task) bool { return !slices.Contains(commits, t.Review.Head) })
	slices.SortStableFunc(reviews, func(a, b task.Task) int {
		return cmp.Or(cmp.Compare(a.Review.Round, b.Review.Round), a.Created.Compare(b.Created))
	})

	for _, t := range reviews {
		r := batchReview(t)
		s.Reviews = append(s.Reviews, asks.BranchReview{Task: r.Task, Head: r.Head, Round: t.Review.Round, Seat: r.Assignee,
			Closer: r.Reviewer, Bound: r.Bound, Passes: r.Passes})
	}

	for _, t := range l.Landing {
		s.Landings = append(s.Landings, asks.Landing{Task: t.ID, Commit: t.Landing.Commit})
	}

	return s
}

// taskBase is main of the task's repository, read when a typed accept ask about the task is filed: the base its gate merges onto,
// so that a pass after the merge still sees the work's own changes. "" when it cannot be read: the gate then reads main as before.
func taskBase(c *crew.Crew, id string) string {
	t, err := (&task.Store{Dir: c.Layout().Tasks(), Rename: c.Canonical}).Get(id)
	if err != nil || t.Repo == "" {
		return ""
	}

	base, err := worktree.Branch(crew.ResolvePath(c.Dir, t.Repo), loop.Main)
	if err != nil {
		return ""
	}

	return base
}

// acceptBatchText is what a typed batch item says when it is given no words.
func acceptBatchText(ask *asks.Ask, noText bool) {
	if noText {
		ask.Text = "Took " + ask.Rule.Branch + " into local main"
	}
}

// BatchLedger is what a pass reads of the ledger for a batch item in repo, under the state's lock: the tasks landed into the branch
// (each with its Repo cleared unless it names another repository than repo), those with a landing into it under way unless they
// name another repository, the branch's reviews in repo (dropped ones aside) and every ask, for the decided items still open on a
// member. A branch of the same name elsewhere is not read. unreadable names each task or ask file that did not load: a member, a
// review or a decided item may be among them, so such a ledger is read no further.
type BatchLedger struct {
	Landed, Landing, Reviews []task.Task
	Items                    []asks.Ask
	Unreadable               []string
}

// BatchRecord is a batch item's snapshot as the rule reads it, each member and landing into branch; nil for none.
func BatchRecord(s *asks.Snapshot, branch string) *rule.BatchRecord {
	if s.IsZero() {
		return nil
	}

	rec := &rule.BatchRecord{Repo: s.Repo}

	for _, m := range s.Landed {
		rec.Members = append(rec.Members, rule.BatchMember{Task: m.Task, Status: m.Status, Seat: m.Seat, Closer: m.Closer, Into: branch,
			Commit: m.Commit, Prev: m.Prev, Criteria: m.Criteria, CriteriaBy: m.CriteriaBy, Check: m.Check, CheckBy: m.CheckBy,
			CriteriaSum: m.CriteriaSum, CheckSum: m.CheckSum, CheckSetBy: m.CheckSetBy, OpenDecided: m.OpenDecided, Repo: m.Repo})
	}

	for _, x := range s.Reviews {
		rec.Reviews = append(rec.Reviews, rule.BatchReview{Task: x.Task, Reviewer: x.Closer, Assignee: x.Seat, Bound: x.Bound,
			Passes: x.Passes, Head: x.Head, Round: x.Round})
	}

	for _, x := range s.Landings {
		rec.Landings = append(rec.Landings, rule.BatchMember{Task: x.Task, Into: branch, Commit: x.Commit})
	}

	return rec
}

// batchMember is a landed task as the batch rule sees it: its seat and closer, its landing, who set its criteria and check, the
// seat of every decided item still open on it (typed accept items aside: the merge decided is the very thing judged), and the
// repository its task names when that is not the batch's (as readBatchLedger leaves it).
func batchMember(t task.Task, items []asks.Ask) rule.BatchMember {
	m := rule.BatchMember{Task: t.ID, Status: string(t.State), Seat: t.Role, Into: t.Landed.Into, Commit: t.Landed.Commit,
		Prev: t.Landed.Prev, Criteria: len(t.Criteria) > 0, CriteriaBy: t.CriteriaBy, Check: t.Check != nil, CheckBy: t.CheckBy,
		CriteriaSum: ValueSum(t.Criteria), CheckSum: ValueSum(t.Check), CheckSetBy: t.CheckBy, Repo: t.Repo}

	if cl := t.Closed; cl != nil && !OwnerOrZmina(cl.By) {
		m.Closer = cl.By
	}

	if cl := t.Closed; cl != nil && cl.State == task.Done && cl.CheckBy != "" {
		m.CheckBy = cl.CheckBy
	}

	for _, it := range items {
		if it.Rule != nil && it.Rule.Kind == rule.KindAccept {
			continue
		}

		if it.Kind == asks.Decided && it.Open() && task.Normalize(it.Task) == t.ID {
			m.OpenDecided = append(m.OpenDecided, it.Role)
		}
	}

	return m
}

// batchReview is one review task as the batch rule sees it: passed only when done with an accept.
func batchReview(t task.Task) rule.BatchReview {
	r := rule.BatchReview{Task: t.ID, Assignee: t.Role, Passes: t.State == task.Done && t.Review.Passes(), Head: t.Review.Head}
	if cl := t.Closed; cl != nil {
		r.Reviewer, r.Bound = cl.By, !cl.Unbound
	}

	return r
}

// MergeDiff is every file the merge changes against base, with the heading of every Markdown section it touches.
func MergeDiff(ctx context.Context, env loop.Env, repo, base, merge string) []rule.Change {
	git := func(args ...string) (string, bool) {
		out, err := env.Git(ctx, repo, args...)

		return out, err == nil
	}

	diff, ok := git("-c", "core.quotePath=false", "diff", "--no-color", "--no-ext-diff", "--unified=0", "-M", base, merge)
	if !ok {
		return nil
	}

	return rule.Changes(diff, func(side rule.Side, path string) (string, bool) {
		rev := merge
		if side == rule.Old {
			rev = base
		}

		return git("show", rev+":"+path)
	})
}

// ValueSum is a digest of a task's criteria or check as its JSON reads (none is "null"): a value replaced by its own setter moves it.
func ValueSum(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "unread"
	}

	sum := sha256.Sum256(b)

	return hex.EncodeToString(sum[:8])
}

// BatchMembers is how many tasks a batch item's rule took as members, from its members fact; 0 before the rule ran or with none.
func BatchMembers(facts []asks.Fact) int {
	for _, f := range facts {
		if f.Name == "members" && f.Held {
			return len(strings.Split(f.Got, ", "))
		}
	}

	return 0
}
