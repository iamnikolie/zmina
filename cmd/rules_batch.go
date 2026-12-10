package cmd

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// The accept rule's batch form (see Typed asks in shadow, A batch, in the skill reference): one typed decided item about an integration branch
// rather than a task, filed by its lander before the merge. zmina reads the branch's head and main at filing and gathers every fact
// on those two commits later, whatever the repository's checkout or main say by then.

// batchRule is the branch, its head and the base it goes onto, read now for todo decided --rule accept --branch, and the repository
// they were read in: repo (--repo), else the main checkout of the current directory's, as a branch review is filed.
func batchRule(c *crew.Crew, repo, branch string) (*asks.Rule, string, error) {
	if err := worktree.CheckBranch(branch); err != nil {
		return nil, "", fmt.Errorf("--branch: %w", err)
	}

	if repo == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, "", err
		}

		if repo, err = worktree.MainCheckout(wd); err != nil {
			return nil, "", fmt.Errorf("--branch %s: the current directory is in no repository: give --repo", branch)
		}
	}

	repo = routeRepo(c, repo)

	head, err := worktree.Branch(repo, branch)
	if err != nil || head == "" {
		return nil, "", fmt.Errorf("--branch %s: %s has no such branch", branch, repo)
	}

	base, err := worktree.Branch(repo, loop.Main)
	if err != nil || base == "" {
		return nil, "", fmt.Errorf("--branch %s: %s has no %s to go onto", branch, repo, loop.Main)
	}

	return &asks.Rule{Kind: rule.KindAccept, Branch: branch, Head: head, Base: base}, repo, nil
}

// snapshotBatch is what a batch item about r keeps when it is filed, read by zmina under the state's lock from the ledger and git,
// never from the lander's words: the repository it was filed from (where head and base were read), base..head in it and
// batchSnapshot of the ledger. nil and why when the ledger does not read whole or git does not run: nothing is stored, and the
// rule says owner.
func snapshotBatch(ctx context.Context, s *shift.Shift, env loop.Env, r asks.Rule, filedFrom string) (*asks.Snapshot, string) {
	tasks, badTasks, err := taskStore(s.Crew).ScanFiles()
	if err != nil {
		return nil, err.Error()
	}

	items, badAsks, err := askStore(s.Crew).Scan()
	if err != nil {
		return nil, err.Error()
	}

	l := readBatchLedger(s.Crew, filedFrom, r.Branch, tasks, items, unreadableLedger(badTasks, badAsks))
	if len(l.unreadable) > 0 {
		return nil, "not read: " + strings.Join(l.unreadable, ", ")
	}

	out, err := env.Git(ctx, filedFrom, "rev-list", r.Base+".."+r.Head)
	if err != nil {
		return nil, "git rev-list " + r.Base + ".." + r.Head + " failed in " + filedFrom
	}

	return batchSnapshot(filedFrom, strings.Fields(out), l), ""
}

// batchSnapshot is a read ledger of the batch as its item stores it: every member landed at a commit among commits (base..head) as
// batchMember reads it, every review whose head is among them as batchReview reads it with its round, in round order and the
// newest of a round last, every landing still under way, and the repository. A landing of an earlier batch is not this one's.
// The repository is always kept, so a filed snapshot is never empty.
func batchSnapshot(repo string, commits []string, l batchLedger) *asks.Snapshot {
	s := &asks.Snapshot{Repo: repo}

	for _, t := range l.landed {
		if !slices.Contains(commits, t.Landed.Commit) {
			continue
		}

		m := batchMember(t, l.items)
		s.Landed = append(s.Landed, asks.LandedTask{Task: m.Task, Status: m.Status, Seat: m.Seat, Closer: m.Closer, Commit: m.Commit,
			Prev: m.Prev, Criteria: m.Criteria, CriteriaBy: m.CriteriaBy, Check: m.Check, CheckBy: m.CheckBy, CriteriaSum: m.CriteriaSum, CheckSum: m.CheckSum,
			CheckSetBy: m.CheckSetBy, OpenDecided: m.OpenDecided, Repo: m.Repo})
	}

	reviews := slices.DeleteFunc(slices.Clone(l.reviews), func(t task.Task) bool { return !slices.Contains(commits, t.Review.Head) })
	slices.SortStableFunc(reviews, func(a, b task.Task) int {
		return cmp.Or(cmp.Compare(a.Review.Round, b.Review.Round), a.Created.Compare(b.Created))
	})

	for _, t := range reviews {
		r := batchReview(t)
		s.Reviews = append(s.Reviews, asks.BranchReview{Task: r.Task, Head: r.Head, Round: t.Review.Round, Seat: r.Assignee,
			Closer: r.Reviewer, Bound: r.Bound, Passes: r.Passes})
	}

	for _, t := range l.landing {
		s.Landings = append(s.Landings, asks.Landing{Task: t.ID, Commit: t.Landing.Commit})
	}

	return s
}

// taskBase is main of the task's repository, read when a typed accept ask about the task is filed: the base its gate merges onto,
// so that a pass after the merge still sees the work's own changes. "" when it cannot be read: the gate then reads main as before.
func taskBase(c *crew.Crew, id string) string {
	t, err := taskStore(c).Get(id)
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

// batchLedger is what a pass reads of the ledger for a batch item in repo, under the state's lock: the tasks landed into the branch
// (each with its Repo cleared unless it names another repository than repo), those with a landing into it under way unless they
// name another repository, the branch's reviews in repo (dropped ones aside) and every ask, for the decided items still open on a
// member. A branch of the same name elsewhere is not read. unreadable names each task or ask file that did not load: a member, a
// review or a decided item may be among them, so such a ledger is read no further.
type batchLedger struct {
	landed, landing, reviews []task.Task
	items                    []asks.Ask
	unreadable               []string
}

func readBatchLedger(c *crew.Crew, repo, branch string, tasks []task.Task, items []asks.Ask, unreadable []string) batchLedger {
	if len(unreadable) > 0 {
		return batchLedger{unreadable: unreadable}
	}

	var l batchLedger

	elsewhere := func(t task.Task) bool { return t.Repo != "" && routeRepo(c, t.Repo) != repo }

	for _, t := range tasks {
		if t.Landed != nil && t.Landed.Into == branch {
			if !elsewhere(t) {
				t.Repo = ""
			} else {
				t.Repo = routeRepo(c, t.Repo)
			}

			l.landed = append(l.landed, t)
		}

		if t.Landing != nil && t.Landing.Into == branch && !elsewhere(t) {
			l.landing = append(l.landing, t)
		}

		if t.Review != nil && t.Review.Branch == branch && t.State != task.Dropped && t.Repo != "" && !elsewhere(t) {
			l.reviews = append(l.reviews, t)
		}
	}

	l.items = items

	return l
}

// batchFacts gathers the batch form's facts on the branch, head and base the ask stored (never main or the checkout now): the
// members, landings and reviews the item stored when it was filed, the same read again from the ledger now, the commits of
// base..head and what each member's landing reaches, one gate run of head onto base with the crew's done_check, and that merge's
// diff. Every git read is in the repository the item stored at filing, never one found now. A fact it cannot gather stays unset,
// and an unset fact never holds. A ledger with a file that did not load gathers nothing more: no member, author or review is
// derived from part of it; nor does an item that stored nothing at filing, or whose repository does not hold head and base now.
func batchFacts(ctx context.Context, c *crew.Crew, env loop.Env, r asks.Rule, l batchLedger) rule.BatchFacts {
	f := rule.BatchFacts{Branch: r.Branch, Head: r.Head, Base: r.Base, MaxRounds: c.AutoReview.Rounds, Unreadable: l.unreadable,
		Filed: batchRecord(r.Snapshot, r.Branch), Was: c.Was()}
	if len(l.unreadable) > 0 || f.Filed == nil {
		return f
	}

	repo := f.Filed.Repo
	if f.RepoUnread = repoUnread(ctx, env, repo, r.Head, r.Base); f.RepoUnread != "" {
		return f
	}

	f.Repo = repo

	revs := func(from, to string) []string {
		out, err := env.Git(ctx, repo, "rev-list", from+".."+to)
		if err != nil {
			return nil
		}

		return strings.Fields(out)
	}

	f.Commits = revs(r.Base, r.Head)
	f.Now = batchRecord(batchSnapshot(repo, f.Commits, l), r.Branch)
	f.Landed, f.Landing = slices.Clone(f.Filed.Members), slices.Clone(f.Filed.Landings)

	// A landing's commit is read only as a full id of a commit here: a short, empty or absent one cannot be proved outside.
	for i := range f.Landing {
		if m := &f.Landing[i]; worktree.IsSHA(m.Commit) {
			out, err := env.Git(ctx, repo, "rev-parse", "--verify", "--quiet", m.Commit+"^{commit}")
			m.Resolved = err == nil && strings.TrimSpace(out) == m.Commit
		}
	}

	for i := range f.Landed {
		if m := &f.Landed[i]; slices.Contains(f.Commits, m.Commit) {
			m.Reaches = revs(r.Base, m.Commit)
		}
	}

	// The stored reviews are those within base..head, in round order and the newest of a round last: the last is the branch's.
	for _, x := range f.Filed.Reviews {
		f.Reviews = append(f.Reviews, x.Head)

		if x.Head == r.Head {
			f.HeadReviews = append(f.HeadReviews, x)
		}
	}

	if n := len(f.Filed.Reviews); n > 0 {
		f.Review = &f.Filed.Reviews[n-1]
	}

	check := acceptCheck(c, env)
	g := loop.GateWith(ctx, env, repo, r.Base, r.Head, "Merge "+r.Branch, check)
	f.Gate = &rule.BatchGate{Base: r.Base, Head: r.Head, Clean: g.Merge != "", Empty: g.Merge == r.Base, By: check.Name}

	if check.Run != nil {
		switch g.Gate {
		case task.GateGreen:
			f.Gate.Verify = &rule.CheckRun{Head: g.Merge, Pass: true}
		case task.GateRed:
			f.Gate.Verify = &rule.CheckRun{Head: g.Merge}
		}
	}

	if g.Merge != "" {
		f.Diff = mergeDiff(ctx, env, repo, r.Base, g.Merge)
	}

	return f
}

// batchRecord is a batch item's snapshot as the rule reads it, each member and landing into branch; nil for none.
func batchRecord(s *asks.Snapshot, branch string) *rule.BatchRecord {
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
		CriteriaSum: valueSum(t.Criteria), CheckSum: valueSum(t.Check), CheckSetBy: t.CheckBy, Repo: t.Repo}

	if cl := t.Closed; cl != nil && !ownerOrZmina(cl.By) {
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

// repoUnread is why repo cannot be read for a batch: it is not the top of a repository (gone, or a directory inside another one),
// or it holds no commit head or base. "" when it can.
func repoUnread(ctx context.Context, env loop.Env, repo, head, base string) string {
	if repo == "" {
		return "does not open"
	}

	if top, err := env.Git(ctx, repo, "rev-parse", "--show-toplevel"); err != nil || crew.ResolvePath("", strings.TrimSpace(top)) != repo {
		return "does not open"
	}

	for _, c := range []string{head, base} {
		if _, err := env.Git(ctx, repo, "cat-file", "-e", c+"^{commit}"); err != nil {
			return "no commit " + shortSHA(c)
		}
	}

	return ""
}

// mergeDiff is every file the merge changes against base, with the heading of every Markdown section it touches.
func mergeDiff(ctx context.Context, env loop.Env, repo, base, merge string) []rule.Change {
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

// rulesWaitTimeout is how long zmina rules wait waits by default: a pass runs one done_check (30m) after its turn on the machine.
const rulesWaitTimeout = 2 * time.Hour

// rulesWaitTimedOut is zmina rules wait's exit code when the pass did not come in time, apart from 1 (an error).
const rulesWaitTimedOut = 124

// rulesWaitEvery is how often zmina rules wait reads the item again.
var rulesWaitEvery = 5 * time.Second

func (a *app) rulesWaitCommand() *cobra.Command {
	var timeout time.Duration

	c := &cobra.Command{
		Use:   "wait <A-n>",
		Short: "Wait until the rule's pass on a typed item is done; it never says the verdict (exit 124: timed out)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := asks.Normalize(args[0])
			deadline := time.Now().Add(timeout)

			for {
				done, err := a.rulePassDone(id)
				if err != nil {
					return err
				}

				if done {
					fmt.Fprintln(a.out, id+": the rule's pass is done")

					return nil
				}

				if !time.Now().Before(deadline) {
					return &exitError{code: rulesWaitTimedOut, msg: fmt.Sprintf("zmina rules wait: %s: no pass in %s", id, timeout)}
				}

				select {
				case <-cmd.Context().Done():
					return cmd.Context().Err()
				case <-time.After(rulesWaitEvery):
				}
			}
		},
	}

	c.Flags().DurationVar(&timeout, "timeout", rulesWaitTimeout, "how long to wait")

	return c
}

// rulePassDone reports whether the rule's pass on typed item id is done (its verdict kept, never said here). An item with no rule,
// or of a kind the crew file sets off (no pass runs for it), is an error: nothing would come.
func (a *app) rulePassDone(id string) (bool, error) {
	c, err := a.loadCrew()
	if err != nil {
		return false, err
	}

	it, err := askStore(c).Get(id)
	if err != nil {
		return false, err
	}

	switch r := it.Rule; {
	case r == nil:
		return false, fmt.Errorf("%s is no typed item: no rule runs on it", id)
	case r.Gathered():
		return true, nil
	case c.Rules.Mode(r.Kind) == crew.RuleOff:
		return false, fmt.Errorf("%s: rules: %s is off in the crew file: no pass runs on it", id, r.Kind)
	}

	return false, nil
}

var errBranchForm = errors.New("--branch is the batch form of --rule accept: zmina todo decided --rule accept --branch <branch>")

// valueSum is a digest of a task's criteria or check as its JSON reads (none is "null"): a value replaced by its own setter moves it.
func valueSum(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "unread"
	}

	sum := sha256.Sum256(b)

	return hex.EncodeToString(sum[:8])
}

// batchMembers is how many tasks a batch item's rule took as members, from its members fact; 0 before the rule ran or with none.
func batchMembers(facts []asks.Fact) int {
	for _, f := range facts {
		if f.Name == "members" && f.Held {
			return len(strings.Split(f.Got, ", "))
		}
	}

	return 0
}
