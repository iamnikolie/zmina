package ruling

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

// Decisions by rules, on (see Rules in the skill reference). A kind the crew file sets on acts only when the owner's hand set it so: the newest
// version of the crew file that changed the kind's mode was made by a zmina command from his own shell (crew history, by hand). Any
// other change, an edit zmina only noticed, or one older than the history reads as shadow, and doctor says so. On, a yes of the rule
// closes the ask by the rule, zmina takes what was asked (accept: the merge loop's merge into local main, nothing pushed or
// installed; crew-sync: the asked push, signed with owner.key; seat: one more instance, taken back when nothing queued for
// seatBackAfter) and a decided item lands for the owner's digest. His redo of that item demotes the kind to shadow (rules.json) until
// zmina rules resume <kind>, by his hand.

// takeAccept is the accept rule's yes, on: with the ledger held, the facts zmina keeps are read again and the rule run again on them
// with the git facts the gather found and the head the worktree is at now; only a yes still moves local main to the gate's merge, as
// the merge loop does (the checkout on main and clean, main where the gate found it, a fast-forward). Then the ask is closed by the
// rule, the task records the merge, a decided item lands for the owner's digest, and the role that asked is told. It says why it
// took nothing, "" when it took it. The caller holds the state lock.
func (a *area) takeAccept(ctx context.Context, s *shift.Shift, env loop.Env, ask asks.Ask, f rule.AcceptFacts, g rulework.AcceptGate) (string,
	error) {
	tasks, badTasks, err := cli.TaskStore(s.Crew).ScanFiles()
	if err != nil {
		return "", err
	}

	items, badAsks, err := s.Asks.Scan()
	if err != nil {
		return "", err
	}

	if len(badTasks) > 0 || len(badAsks) > 0 {
		return "the ledger does not all read", nil
	}

	i := slices.IndexFunc(tasks, func(x task.Task) bool { return x.ID == ask.Task })
	if i < 0 {
		return "the task is gone", nil
	}

	t := tasks[i]
	if t.Worktree == "" {
		return "the task has no worktree now", nil
	}

	head, err := env.Git(ctx, t.Worktree, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return "the task's worktree does not read", nil
	}

	// The ledger's facts again, fresh; git's as the gather found them, on the head the worktree is at now.
	now := rule.AcceptFacts{Decide: f.Decide, Security: f.Security, Head: strings.TrimSpace(head), MergeClean: f.MergeClean,
		MergeEmpty: f.MergeEmpty, Verify: f.Verify, VerifyBy: f.VerifyBy, Diff: f.Diff}
	rulework.AcceptLedgerFacts(&now, s.Crew, t, tasks, items)

	if v := rule.Accept(now); v.Answer != rule.Yes || now.Head != g.Head {
		return "the task changed since the facts were gathered", nil
	}

	owners, why := rulework.DoneCheckWhy(s.Crew)
	if why == "" && g.Check != owners {
		why = "the gate ran a done_check other than the one the owner's hand set accept on with"
	}

	if why != "" {
		return why, nil
	}

	if err := rulework.RuleIntent(s, ask, rulework.RulesEntry{Repo: g.Repo, Base: g.Base, Merge: g.Merge, Head: g.Head}); err != nil {
		return "", err
	}

	if err := a.ruleStop("before"); err != nil {
		return "", err
	}

	if why := loop.Advance(ctx, env, g.Repo, g.Base, g.Merge); why != "" {
		return why, rulework.RuleEnd(s, ask.Rule.Kind, ask.ID, rulework.RuleNotTaken, why)
	}

	if err := a.ruleStop("effect"); err != nil {
		return "", err
	}

	if err := rulework.AcceptRecorded(s, ask, g); err != nil {
		return "", err
	}

	return "", rulework.RuleEnd(s, ask.Rule.Kind, ask.ID, rulework.RuleTaken, "")
}

// rulesSetCommand writes a kind's mode in the crew file, by the owner's hand only: the one way a kind counts as on.
func (a *area) rulesSetCommand() *cobra.Command {
	return &cobra.Command{
		Use: "set <kind> <off|shadow|on> | set pings <n>",
		Short: "Set how a kind of typed question is decided, in the crew file (the owner's hand only; on acts only when he set it); " +
			"pings: how many samples of accepted drafts a day reach him at once",
		Args: cobra.ExactArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			kind, mode := args[0], crew.RuleMode(args[1])

			if err := a.OwnerHand("zmina rules set"); err != nil {
				return err
			}

			if kind == "pings" {
				return a.rulesSetPings(args[1])
			}

			return a.WithState(func(s *shift.Shift) error {
				e, err := crew.Open(s.Crew.Path)
				if err != nil {
					return err
				}

				how := "zmina rules set " + kind + " " + string(mode)

				// The file says on already, but not by his hand: the same bytes would keep no version, so his command passes through
				// shadow first and the history has him write on.
				// So does his on over a done_check changed since he wrote accept's: his command is what takes it.
				if mode == crew.RuleOn && rulework.ReadRule(s.Crew, kind).File == crew.RuleOn && (!rulework.RuleOwnerWrote(s.Crew, kind) ||
					kind == rule.KindAccept && !rulework.DoneCheckOwners(s.Crew)) {
					if err := e.SetRule(kind, crew.RuleShadow); err != nil {
						return err
					}

					e.Note(s.By, how+" (from on not set by the owner's hand, or over a done_check he did not)")

					if err := e.SaveCrewKeys(); err != nil {
						return err
					}

					crew.LogVersions(cli.EventLog(s.Crew), e.Saved.Versions)
				}

				if err := e.SetRule(kind, mode); err != nil {
					return err
				}

				e.Note(s.By, how)

				if err := e.SaveCrewKeys(); err != nil {
					return err
				}

				crew.LogVersions(cli.EventLog(s.Crew), e.Saved.Versions)
				a.WarnCrewHistory(e.Saved)

				if len(e.Saved.Versions) == 0 {
					fmt.Fprintf(a.Out, "rules: %s is %s already\n", kind, mode)

					return nil
				}

				c, err := crew.Load(s.Crew.Path)
				if err != nil {
					return err
				}

				r := rulework.ReadRule(c, kind)
				line := fmt.Sprintf("rules: %s %s in %s (the version it replaced is kept: zmina crew history)", kind, mode, s.Crew.Path)

				// The max beside the mode is his now too: say it, so a bound he did not write is not taken unseen.
				if n := c.Rules.SeatMax(); kind == rule.KindSeat && n > 0 {
					line += fmt.Sprintf("; seat max %d", n)
				}

				if r.Mode != r.File {
					line += "; it reads as " + string(r.Mode) + ": " + r.Why
				}

				fmt.Fprintln(a.Out, line)

				return nil
			})
		},
	}
}

// rulesResumeCommand ends a kind's demotion, by the owner's hand only.
func (a *area) rulesResumeCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "resume <kind>",
		Short: "Put a kind the owner's redo demoted to shadow back to what the crew file says (the owner's hand only)",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			kind := args[0]
			if !crew.ValidKind(kind) {
				return fmt.Errorf("%s: no such kind (%s)", kind, crew.KindsWord())
			}

			if err := a.OwnerHand("zmina rules resume"); err != nil {
				return err
			}

			return a.WithState(func(s *shift.Shift) error {
				j := rulework.ReadRulesJournal(s.Crew)

				// A journal that does not read is not written over: it may hold other kinds' demotions, seats the rule added and
				// takes under way, all of which a resume would lose.
				if j.Unread {
					return fmt.Errorf("rules resume %s: %s does not read; mend or move it first, nothing written over it", kind,
						s.Crew.Layout().RulesJournal())
				}

				d, ok := rulework.RuleDemotion(s.Crew, kind)
				if !ok {
					fmt.Fprintf(a.Out, "rules: %s is not demoted; it is %s\n", kind, rulework.ReadRule(s.Crew, kind).Mode)

					return nil
				}

				if d.Mend != "" {
					return fmt.Errorf("rules resume %s: %s: mend or move %s first; nothing written, the demotion ends once it reads",
						kind, d.Item, d.Mend)
				}

				if err := j.Add(s.Crew, rulework.RulesEntry{Kind: kind, What: rulework.RuleResumed, At: s.Now(), By: s.By}); err != nil {
					return err
				}

				s.Log(s.By, "rule-resumed", "", fmt.Sprintf("%s: demoted since %s (%s) no more", kind, d.At.Local().Format("2006-01-02 15:04"),
					d.Item))

				r := rulework.ReadRule(s.Crew, kind)
				line := fmt.Sprintf("rules: %s resumed: %s", kind, r.Mode)

				if r.Why != "" {
					line += " (" + r.Why + ")"
				}

				fmt.Fprintln(a.Out, line)

				return nil
			})
		},
	}
}

// rulesSetPings writes rules.pings, by the owner's hand (the caller checked it): how many samples of drafts a rule accepted reach
// him at once a day, as decides; the rest are looks for his digest.
func (a *area) rulesSetPings(word string) error {
	n, err := strconv.Atoi(word)
	if err != nil {
		return fmt.Errorf("rules pings: %q: a whole number of pings a day, 0 to %d", word, crew.MaxPings)
	}

	return a.WithState(func(s *shift.Shift) error {
		e, err := crew.Open(s.Crew.Path)
		if err != nil {
			return err
		}

		how := "zmina rules set pings " + strconv.Itoa(n)

		// The file says n already, but not by his hand: the same bytes would keep no version, so his command passes through none
		// first and the history has him write n.
		if _, r, err := rulework.FreshRules(s.Crew); err == nil && n > 0 && r.Pings() == n && !rulework.RuleOwnerWrote(s.Crew, crew.RulePings) {
			if err := e.SetPings(0); err != nil {
				return err
			}

			e.Note(s.By, how+" (from pings not set by the owner's hand)")

			if err := e.SaveCrewKeys(); err != nil {
				return err
			}

			crew.LogVersions(cli.EventLog(s.Crew), e.Saved.Versions)
		}

		if err := e.SetPings(n); err != nil {
			return err
		}

		e.Note(s.By, how)

		if err := e.SaveCrewKeys(); err != nil {
			return err
		}

		crew.LogVersions(cli.EventLog(s.Crew), e.Saved.Versions)
		a.WarnCrewHistory(e.Saved)

		if len(e.Saved.Versions) == 0 {
			fmt.Fprintf(a.Out, "rules: pings is %d already\n", n)

			return nil
		}

		fmt.Fprintf(a.Out, "rules: pings %d in %s: up to %d samples a day reach the owner at once, the rest wait for his digest "+
			"(the version it replaced is kept: zmina crew history)\n", n, s.Crew.Path, n)

		return nil
	})
}
