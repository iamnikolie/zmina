package cmd

import (
	"context"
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
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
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

	l := readBatchLedger(s.Crew, filedFrom, r.Branch, tasks, items, rulework.UnreadableLedger(badTasks, badAsks))
	if len(l.Unreadable) > 0 {
		return nil, "not read: " + strings.Join(l.Unreadable, ", ")
	}

	out, err := env.Git(ctx, filedFrom, "rev-list", r.Base+".."+r.Head)
	if err != nil {
		return nil, "git rev-list " + r.Base + ".." + r.Head + " failed in " + filedFrom
	}

	return rulework.BatchSnapshot(filedFrom, strings.Fields(out), l), ""
}

func readBatchLedger(c *crew.Crew, repo, branch string, tasks []task.Task, items []asks.Ask, unreadable []string) rulework.BatchLedger {
	if len(unreadable) > 0 {
		return rulework.BatchLedger{Unreadable: unreadable}
	}

	var l rulework.BatchLedger

	elsewhere := func(t task.Task) bool { return t.Repo != "" && routeRepo(c, t.Repo) != repo }

	for _, t := range tasks {
		if t.Landed != nil && t.Landed.Into == branch {
			if !elsewhere(t) {
				t.Repo = ""
			} else {
				t.Repo = routeRepo(c, t.Repo)
			}

			l.Landed = append(l.Landed, t)
		}

		if t.Landing != nil && t.Landing.Into == branch && !elsewhere(t) {
			l.Landing = append(l.Landing, t)
		}

		if t.Review != nil && t.Review.Branch == branch && t.State != task.Dropped && t.Repo != "" && !elsewhere(t) {
			l.Reviews = append(l.Reviews, t)
		}
	}

	l.Items = items

	return l
}

// batchFacts gathers the batch form's facts on the branch, head and base the ask stored (never main or the checkout now): the
// members, landings and reviews the item stored when it was filed, the same read again from the ledger now, the commits of
// base..head and what each member's landing reaches, one gate run of head onto base with the crew's done_check, and that merge's
// diff. Every git read is in the repository the item stored at filing, never one found now. A fact it cannot gather stays unset,
// and an unset fact never holds. A ledger with a file that did not load gathers nothing more: no member, author or review is
// derived from part of it; nor does an item that stored nothing at filing, or whose repository does not hold head and base now.
func batchFacts(ctx context.Context, c *crew.Crew, env loop.Env, r asks.Rule, l rulework.BatchLedger) rule.BatchFacts {
	f := rule.BatchFacts{Branch: r.Branch, Head: r.Head, Base: r.Base, MaxRounds: c.AutoReview.Rounds, Unreadable: l.Unreadable,
		Filed: rulework.BatchRecord(r.Snapshot, r.Branch), Was: c.Was()}
	if len(l.Unreadable) > 0 || f.Filed == nil {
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
	f.Now = rulework.BatchRecord(rulework.BatchSnapshot(repo, f.Commits, l), r.Branch)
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

	check := rulework.AcceptCheck(c, env)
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
		f.Diff = rulework.MergeDiff(ctx, env, repo, r.Base, g.Merge)
	}

	return f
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
			return "no commit " + txt.ShortSHA(c)
		}
	}

	return ""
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
