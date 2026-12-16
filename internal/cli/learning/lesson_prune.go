package learning

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/itemview"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/spf13/cobra"
)

// The prune pass: once a week (lessons.prune on), a verdict on each rule lessons added to the instruction files and
// the removals as one draft MR. zmina never merges it: taking a rule away is the owner's.

// pruneFinished asks the remote whether the prune MR is merged or gone; a seam for tests.
var pruneFinished = lesson.FinishedPrune

func (a *area) lessonPruneCommand() *cobra.Command {
	var dry, hand, scheduled bool

	c := &cobra.Command{
		Use:   "prune",
		Short: "Offer the rules to take out of the instruction files as one draft MR now (weekly with lessons.prune); --dry-run prints the verdicts",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.lessonPrune(cmd.Context(), dry, hand, scheduled)
		},
	}

	c.Flags().BoolVar(&dry, "dry-run", false, "run both seats and print the verdicts; nothing is pushed, works with pruning off")
	c.Flags().BoolVar(&hand, "hand", false, "also the rules written by hand, this pass (lessons.prune.hand: every pass)")
	c.Flags().BoolVar(&scheduled, "scheduled", false, "started by the ticker")
	_ = c.Flags().MarkHidden("scheduled")

	return c
}

// lessonPrune runs one pass: the start under the lock, the seats and git outside it, the record under the lock again.
func (a *area) lessonPrune(ctx context.Context, dry, hand, scheduled bool) error {
	var run lesson.PruneRun

	err := a.WithState(func(s *shift.Shift) error {
		r, err := lesson.PruneStart(s, dry, hand, scheduled)
		run = r

		return err
	})
	if err != nil || run.Crew == nil {
		return err
	}

	if ctx == nil {
		ctx = context.Background()
	}

	seat := lesson.ClaudeSeatIn(crew.ExpandHome(run.Crew.Namespace), run.Model)
	if lessonSeat != nil {
		seat = lessonSeat(run.Model)
	}

	res, perr := lesson.PruneRules(ctx, run.Cfg, run.Opt, seat)

	if dry {
		a.printPrune(res, run)

		if err := lesson.DropPruneBranch(run.Cfg.Repo, res); err != nil {
			fmt.Fprintf(a.Err, "zmina: warning: the dry run's %v\n", err)
		}

		return errors.Join(perr, a.WithState(func(s *shift.Shift) error { return lesson.PruneFinish(s, run, res, perr, true) }))
	}

	if perr == nil && len(res.Pruned) > 0 {
		title := fmt.Sprintf("Prune %s: %d rules out of the %s crew's files", run.Cfg.Now.Format("2006-01-02"),
			len(res.Pruned), run.Crew.Name)
		desc := fmt.Sprintf("%d rules taken out, one commit each (its message: the rule, the verdict, the evidence). "+
			"%d bytes fewer for every turn that reads these files. %d held back: zmina todo on the crew's cockpit. Drafted "+
			"by zmina; it never merges this MR.", len(res.Pruned), res.Saved(), len(res.Held))

		perr = lesson.PushPrune(run.Cfg, &res, title, desc)
		if perr == nil && res.MRURL != "" {
			res.Draft, res.DraftVia = lesson.ReadDraft(res.MRURL)
		}
	}

	if !res.Pushed {
		// Nothing pushed: the branch was only the pass's scaffolding. One the pass did not cut is never touched.
		if err := lesson.DropPruneBranch(run.Cfg.Repo, res); err != nil {
			fmt.Fprintf(a.Err, "zmina: warning: %v\n", err)
		}
	}

	err = a.WithState(func(s *shift.Shift) error { return lesson.PruneFinish(s, run, res, perr, false) })
	if perr != nil {
		return perr
	}

	a.printPrune(res, run)

	return err
}

func (a *area) printPrune(res lesson.PruneResult, run lesson.PruneRun) {
	for _, p := range res.Pruned {
		fmt.Fprintf(a.Out, "%s %s (%s, %s): %s\n", p.ID, p.Verdict, p.File, txt.ShortSHA(p.Commit), p.Evidence)
	}

	for _, h := range res.Held {
		fmt.Fprintln(a.Out, "held:", h)
	}

	for _, f := range res.Sizes {
		fmt.Fprintf(a.Out, "%s %d -> %d bytes (%s)\n", f.File, f.Before, f.After, lesson.TurnSaving(f.Before-f.After, lesson.Readers(run.Cfg, f.File)))
	}

	fmt.Fprintf(a.Out, "read %d of %d lesson rules%s, kept %d\n", res.Read, res.Rules, lesson.OnTrialNote(res), len(res.Kept))

	switch {
	case res.MRURL != "":
		fmt.Fprintln(a.Out, "draft MR:", res.MRURL)
	case res.Pushed:
		fmt.Fprintln(a.Out, "pushed", res.Branch+";", res.PushNote)
	}

	fmt.Fprintf(a.Out, "cost $%.2f\n", res.Cost)
}

// pruneBeat is the ticker's part: follow the open prune MR (hourly) and start the week's pass when one is due, in a
// process of its own.
func (a *area) pruneBeat(now time.Time) {
	var (
		c   *crew.Crew
		pst lesson.PruneState
		due bool
	)

	_ = a.ReadState(func(s *shift.Shift) error {
		c = s.Crew
		pst, _ = lesson.LoadPruneState(itemview.LessonDir(c))
		lst, _ := lesson.LoadState(itemview.LessonDir(c))
		due = lesson.PruneDue(c, pst, lst, now) && !s.PlanHeldFor(limits.PlanClaude, now)

		return nil
	})

	if c == nil {
		return
	}

	// An open MR is followed even once pruning is turned off: the owner's todo must still close with it.
	if pst.Open != nil {
		a.pruneFollow(c, pst, now)

		return
	}

	if due {
		lesson.Spawn(c, "prune")
	}
}

// pruneFollow looks at the open prune MR: merged or gone on the remote (or its todo marked done) settles it, closes the
// todo and brings the roles' checkout up to a merge, or gives the owner the one command.
func (a *area) pruneFollow(c *crew.Crew, pst lesson.PruneState, now time.Time) {
	open := pst.Open

	ownerDone := false
	if ask, err := cli.AskStore(c).Get(open.Todo); err == nil && !ask.Open() {
		ownerDone = true
	}

	look := ownerDone && now.Sub(pst.Checked) >= lesson.Recheck || now.Sub(pst.Checked) >= lesson.CheckEvery
	if !look {
		return
	}

	repo, _, _ := lesson.RepoOf(c)
	done, merged := false, false

	if repo == "" {
		done = ownerDone
	} else if d, m, err := pruneFinished(repo, "origin", open.Branch, open.Target, open.Base, open.Tip, open.Applied); err == nil {
		done, merged = d || ownerDone, m
	}

	var catchupCmd string

	if done && merged && repo != "" {
		if ok, cmdLine := lesson.Catchup(repo, "origin", open.Target); !ok {
			catchupCmd = cmdLine
		}
	}

	err := a.WithState(func(s *shift.Shift) error {
		cur, err := lesson.LoadPruneState(itemview.LessonDir(c))
		if err != nil || cur.Open == nil || cur.Open.Branch != open.Branch {
			return err
		}

		cur.Checked = now

		if !done {
			return lesson.SavePruneState(itemview.LessonDir(c), cur)
		}

		var problems lesson.Problems

		what := "closed"
		if merged {
			what = "merged"
		}

		if ask, err := cli.AskStore(s.Crew).Get(cur.Open.Todo); err == nil && ask.Open() {
			if _, err := cli.AskStore(s.Crew).Close(ask.ID, asks.Done, "the prune MR was "+what, s.Now()); err != nil {
				problems.Add("todo "+ask.ID, err)
			}
		}

		if catchupCmd != "" {
			if _, err := cli.AskStore(s.Crew).Add(asks.Ask{Kind: asks.Check, Title: "Pull the pruned rules",
				Text: "The prune MR is merged, but the checkout the roles read is ahead, dirty or on another branch, so " +
					"zmina left it alone. Bring it up with: " + catchupCmd, Role: "ticker", By: "ticker"}, s.Now()); err != nil {
				problems.Add("the todo to pull the pruned rules", err)
			}
		}

		s.Log("ticker", "prune-"+what, "", txt.IfEmpty(cur.Open.URL, cur.Open.Branch))
		cur.Open, cur.Catchup = nil, catchupCmd

		return shift.Partial(errors.Join(problems.Report(s), lesson.SavePruneState(itemview.LessonDir(c), cur)))
	})
	if err != nil {
		a.PrintTick([]string{"lessons prune: " + strings.ReplaceAll(err.Error(), "\n", "; ")})
	}
}
