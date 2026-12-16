package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
)

// Lessons: roles file the rules they learned; a daily triage (lessons: on in the crew file) sorts them into one
// draft merge request on the crew's agentic-os, which only the owner's merge applies.

// lessonSeat, when set, is the seat a run uses in place of Claude Code under the crew's namespace (tests set it).
var lessonSeat func(model string) lesson.Seat

// lessonTrigger stands in for the trigger test (claude plugin eval) in tests.
var lessonTrigger lesson.TriggerTest

func lessonDir(c *crew.Crew) string { return filepath.Join(c.StateDir(), "lessons") }

func lessonStore(c *crew.Crew) *lesson.Store {
	return &lesson.Store{Dir: filepath.Join(lessonDir(c), "items")}
}

func init() { register(groupPlumbing, (*app).lessonCommand) }

func (a *app) lessonCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "lesson",
		Short: "Lessons the roles learned: add one, list them; a daily triage offers them as one draft MR (lessons: on)",
	}

	c.AddCommand(a.lessonAddCommand(), a.lessonLsCommand(), a.lessonShowCommand(), a.lessonDropCommand(),
		a.lessonTriageCommand(), a.lessonRevertCommand(), a.lessonPruneCommand())

	return c
}

func (a *app) lessonAddCommand() *cobra.Command {
	var (
		why, applies, inFile, taskID, file, role string
	)

	c := &cobra.Command{
		Use:   "add [<rule>]",
		Short: "File a lesson (--why, --applies every|role|task|unsure) or --file in the ### rule / Why: / Applies to: format",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var items []lesson.Lesson

			switch {
			case file != "":
				raw, err := readInput(file)
				if err != nil {
					return err
				}

				if items, err = lesson.ParseMarkdown(string(raw)); err != nil {
					return err
				}
			case len(args) == 1:
				ap, err := lesson.ParseApplies(applies)
				if err != nil {
					return err
				}

				if strings.TrimSpace(why) == "" {
					return errors.New("a lesson needs --why")
				}

				items = []lesson.Lesson{{Rule: args[0], Why: why, Applies: ap, InFile: inFile}}
			default:
				return errors.New("give the rule, or --file")
			}

			if taskID != "" {
				taskID = task.Normalize(taskID)
			}

			return a.WithState(func(s *shift.Shift) error {
				if role == "" {
					role = s.By
				}

				added, again, err := lesson.AddLessons(s, items, role, taskID)
				for _, l := range added {
					fmt.Fprintln(a.Out, l.ID)

					switch {
					case again[l.ID] && l.State == lesson.Reverted:
						fmt.Fprintf(a.Err, "zmina: %s: the owner reverted this rule; nothing new is filed\n", l.ID)
					case again[l.ID]:
						fmt.Fprintf(a.Err, "zmina: %s: you filed this rule already (%s); nothing new is filed\n", l.ID, l.State)
					}
				}

				return err
			})
		},
	}

	c.Flags().StringVar(&why, "why", "", "why it holds (what went wrong without it)")
	c.Flags().StringVar(&applies, "applies", "unsure", "every (every seat), role (this role), task (one task) or unsure")
	c.Flags().StringVar(&inFile, "in-file", "", "the instruction file that says it already, if one does")
	c.Flags().StringVar(&taskID, "task", "", "the task it came from")
	c.Flags().StringVar(&file, "file", "", "lessons in the markdown format (- for stdin)")
	c.Flags().StringVar(&role, "from", "", "the role that learned it (default $ZMINA_ROLE, else hand)")

	return c
}

func readInput(file string) ([]byte, error) {
	if file == "-" {
		return readAllStdin()
	}

	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("lessons: %w", err)
	}

	return raw, nil
}

func readAllStdin() ([]byte, error) {
	var b strings.Builder

	buf := make([]byte, 32<<10)

	for {
		n, err := os.Stdin.Read(buf)
		b.Write(buf[:n])

		if err != nil {
			break
		}
	}

	return []byte(b.String()), nil
}

func (a *app) lessonLsCommand() *cobra.Command {
	var all bool

	c := &cobra.Command{
		Use:   "ls",
		Short: "The lessons waiting (--all: every one), the open lessons MR and the last run",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.ReadState(func(s *shift.Shift) error {
				items, err := lessonStore(s.Crew).All()
				if err != nil {
					return err
				}

				for _, l := range items {
					if all || l.State == lesson.New {
						fmt.Fprintf(a.Out, "%-6s %-7s %-10s %-12s %s\n", l.ID, l.State, l.Role, l.Applies, l.Rule)
					}
				}

				if line := lesson.Line(s.Crew); line != "" {
					fmt.Fprintln(a.Out, line)
				}

				return nil
			})
		},
	}

	c.Flags().BoolVar(&all, "all", false, "every lesson, also those in an MR, merged, dropped or reverted")

	return c
}

func (a *app) lessonShowCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "show <id>",
		Short: "One lesson whole",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.ReadState(func(s *shift.Shift) error {
				l, err := lessonStore(s.Crew).Get(args[0])
				if err != nil {
					return err
				}

				fmt.Fprintf(a.Out, "%s · %s · from %s %s · %s\nrule: %s\nwhy: %s\napplies to: %s\n", l.ID, l.State, l.Role,
					l.Task, l.At.Local().Format(time.DateTime), l.Rule, l.Why, l.Applies)

				for _, kv := range [][2]string{{"in a file already", l.InFile}, {"verdict", l.Verdict},
					{"reason", l.Reason}, {"mr", l.MR}} {
					if kv[1] != "" {
						fmt.Fprintf(a.Out, "%s: %s\n", kv[0], kv[1])
					}
				}

				return nil
			})
		},
	}
}

func (a *app) lessonDropCommand() *cobra.Command {
	var reason string

	c := &cobra.Command{
		Use:   "drop <id...>",
		Short: "Drop lessons still waiting (--reason)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.WithState(func(s *shift.Shift) error {
				for _, id := range args {
					l, err := lessonStore(s.Crew).Get(id)
					if err != nil {
						return err
					}

					if l.State != lesson.New {
						return fmt.Errorf("%s is %s, not waiting", l.ID, l.State)
					}

					l.State, l.Reason, l.Updated = lesson.Dropped, txt.IfEmpty(reason, "dropped by "+s.By), s.Now()
					if err := lessonStore(s.Crew).Put(l); err != nil {
						return err
					}

					s.Log(s.By, "lesson-drop", l.Task, l.ID+": "+l.Reason)
				}

				return nil
			})
		},
	}

	c.Flags().StringVar(&reason, "reason", "", "why")

	return c
}

func (a *app) lessonTriageCommand() *cobra.Command {
	var dry, scheduled bool

	c := &cobra.Command{
		Use:   "triage",
		Short: "Sort the waiting lessons now and open the draft MR (the ticker does it daily); --dry-run prints the plan",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.lessonTriage(cmd.Context(), dry, scheduled)
		},
	}

	c.Flags().BoolVar(&dry, "dry-run", false, "run the seat and print its plan; no branch is pushed, nothing changes")
	c.Flags().BoolVar(&scheduled, "scheduled", false, "started by the ticker")
	_ = c.Flags().MarkHidden("scheduled")

	return c
}

func (a *app) lessonRevertCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "revert <id>",
		Short: "Take back a lesson zmina merged itself (lessons.merge: auto): revert its commit on the branch (owner's hand); its rule is not filed or merged again",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// It pushes onto the branch every role reads its rules from: the owner's hand, never a role's (ownerHand).
			if err := a.OwnerHand("zmina lesson revert"); err != nil {
				return err
			}

			var (
				l    lesson.Lesson
				c    *crew.Crew
				repo string
			)

			err := a.ReadState(func(s *shift.Shift) error {
				var err error

				c = s.Crew
				if l, err = lessonStore(c).Get(args[0]); err != nil {
					return err
				}

				switch {
				case l.State == lesson.Reverted:
					return fmt.Errorf("%s is reverted already (%s)", l.ID, l.Reason)
				case l.State != lesson.Merged || l.Commit == "":
					return fmt.Errorf("%s is %s, not a lesson zmina merged itself: only those have a commit of their own to "+
						"revert; take a lesson merged through an MR back in the repository", l.ID, l.State)
				}

				// The prune pass works the same repository and pushes to it: one at a time, as the lessons run waits for it.
				if pst, _ := lesson.LoadPruneState(lessonDir(c)); !pst.Running.IsZero() && s.Now().Sub(pst.Running) < lesson.RunStale {
					return fmt.Errorf("a prune pass is going since %s: zmina lesson revert %s once it ends",
						pst.Running.Local().Format(time.TimeOnly), l.ID)
				}

				repo, err = lesson.Repo(c)

				return err
			})
			if err != nil {
				return err
			}

			branch := txt.IfEmpty(c.Lessons.Branch, lesson.DefaultBranch(repo, "origin"))

			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}

			sha, rerr := lesson.Revert(ctx, repo, "origin", branch, filepath.Join(lessonDir(c), "work"), l)
			if rerr != nil && !errors.Is(rerr, lesson.ErrReverted) {
				return rerr
			}

			catchup := ""
			if ok, cmdLine := lesson.Catchup(repo, "origin", branch); !ok {
				catchup = cmdLine
			}

			err = a.WithState(func(s *shift.Shift) error {
				cur, err := lessonStore(s.Crew).Get(l.ID)
				if err != nil {
					return err
				}

				cur.State, cur.Reason, cur.Updated = lesson.Reverted, "reverted by "+txt.ShortSHA(sha), s.Now()
				s.Log(a.Actor(), "lesson-reverted", "", l.ID+" by "+txt.ShortSHA(sha))

				return lessonStore(s.Crew).Put(cur)
			})
			if err != nil {
				return err
			}

			if errors.Is(rerr, lesson.ErrReverted) {
				fmt.Fprintf(a.Out, "%s was reverted on %s already by %s; marked reverted\n", l.ID, branch, txt.ShortSHA(sha))
			} else {
				fmt.Fprintf(a.Out, "%s reverted on %s: %s\n", l.ID, branch, txt.ShortSHA(sha))
			}

			if catchup != "" {
				fmt.Fprintln(a.Out, "the roles' checkout is ahead, dirty or on another branch; bring it up with:", catchup)
			}

			return nil
		},
	}
}

// lessonTriage runs one triage: the start under the lock (is one due, which lessons, mark it running), the seat and
// the git work outside it, then the record under the lock again.
func (a *app) lessonTriage(ctx context.Context, dry, scheduled bool) error {
	var run lesson.Run

	err := a.WithState(func(s *shift.Shift) error {
		r, err := lesson.Start(s, dry, scheduled)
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

	// A lesson that changes when a skill fires lands only after its trigger test (lessons.merge: auto).
	if run.Cfg.Auto {
		run.Cfg.Trigger = lesson.ClaudeTriggerIn(crew.ExpandHome(run.Crew.Namespace), run.Model)
		if lessonTrigger != nil {
			run.Cfg.Trigger = lessonTrigger
		}
	}

	res, terr := lesson.Triage(ctx, run.Cfg, run.Lessons, seat)

	if dry {
		a.printPlan(res)

		// The dry run's branch is only the plan's scaffolding: one left behind is said, and the run goes on.
		if _, err := lesson.Git(run.Cfg.Repo, "branch", "-D", res.Branch); err != nil && res.Branch != "" {
			fmt.Fprintf(a.Err, "zmina: warning: the dry run's branch %s was not deleted: %v\n", res.Branch, err)
		}

		return a.WithState(func(s *shift.Shift) error { return lesson.Finish(s, run, res, terr, true) })
	}

	// The lessons that need nothing of the owner land first; refused, they join the MR's (lesson.PushAuto).
	if terr == nil && len(res.Merged) > 0 {
		lesson.PushAuto(ctx, run.Cfg, &res)

		if res.AutoPushed {
			_, _ = lesson.Git(run.Cfg.Repo, "fetch", "-q", "origin", run.Cfg.Branch)
			if ok, cmdLine := lesson.Catchup(run.Cfg.Repo, "origin", run.Cfg.Branch); !ok {
				run.Catchup = cmdLine
			}
		}
	}

	if terr == nil && len(res.Applied) > 0 {
		title := fmt.Sprintf("Lessons %s: %d rules from the %s crew", run.Cfg.Now.Format("2006-01-02"), len(res.Applied),
			run.Crew.Name)
		desc := fmt.Sprintf("%d lessons as one commit each (its message: the rule, why, from whom). %d dropped, %d "+
			"questions: zmina todo on the crew's cockpit. Drafted by zmina; it never merges.",
			len(res.Applied), len(res.Dropped), len(res.Questions))

		terr = lesson.Push(run.Cfg, &res, title, desc)
		if terr == nil && res.MRURL != "" && run.Cfg.Onto == nil {
			res.Draft, res.DraftVia = lesson.ReadDraft(res.MRURL)
		}
	}

	// A branch that only carried what landed is not pushed: it goes.
	if terr == nil && !res.Pushed && run.Cfg.Onto == nil && res.Branch != "" && len(res.Merged) > 0 {
		_, _ = lesson.Git(run.Cfg.Repo, "branch", "-D", res.Branch)
	}

	err = a.WithState(func(s *shift.Shift) error { return lesson.Finish(s, run, res, terr, false) })
	if terr != nil {
		return terr
	}

	a.printPlan(res)

	return err
}

// quietRefusal is a reason a run does not go: an error by hand, nothing for the ticker.
func quietRefusal(scheduled bool, why string) error {
	if scheduled {
		return nil
	}

	return errors.New(why)
}

func (a *app) printPlan(res lesson.Result) {
	for _, ap := range res.Merged {
		state := "to land"
		if res.AutoPushed {
			state = "merged"
		}

		fmt.Fprintf(a.Out, "%s -> %s (%s) %s\n", ap.ID, ap.File, txt.ShortSHA(ap.Commit), state)
	}

	if res.AutoRefused != "" {
		fmt.Fprintln(a.Out, "auto merge refused:", res.AutoRefused)
	}

	for _, r := range res.Reverted {
		fmt.Fprintf(a.Out, "%s reverted on the branch by %s\n", r.ID, txt.ShortSHA(r.Commit))
	}

	for _, g := range res.Gated {
		fmt.Fprintln(a.Out, "not merged by zmina,", g)
	}

	for _, ap := range res.Applied {
		fmt.Fprintf(a.Out, "%s -> %s (%s)\n", ap.ID, ap.File, txt.ShortSHA(ap.Commit))
	}

	for _, d := range res.Dropped {
		fmt.Fprintf(a.Out, "%s %s: %s\n", d.ID, d.Verdict, d.Reason)
	}

	for _, q := range res.Questions {
		fmt.Fprintln(a.Out, "question:", q)
	}

	switch {
	case res.MRURL != "":
		fmt.Fprintln(a.Out, "draft MR:", res.MRURL)
	case res.Pushed:
		fmt.Fprintln(a.Out, "pushed", res.Branch+";", res.PushNote)
	}

	fmt.Fprintf(a.Out, "cost $%.2f\n", res.Cost)
}

// lessonsBeat is the ticker's part: follow the open lessons MR (hourly) and start the day's run when one is due. The
// run goes in a process of its own, so a beat never waits for the seat.
func (a *app) lessonsBeat(now time.Time) {
	var (
		c       *crew.Crew
		st      lesson.RunState
		due     bool
		waiting int
	)

	_ = a.ReadState(func(s *shift.Shift) error {
		c = s.Crew
		st, _ = lesson.LoadState(lessonDir(c))
		items, _ := lessonStore(c).All()

		for _, l := range items {
			if l.State == lesson.New {
				waiting++
			}
		}

		// The day's run is a model call: none while the Claude plan is held, nor while the prune pass works the repository.
		pst, _ := lesson.LoadPruneState(lessonDir(c))
		pruning := !pst.Running.IsZero() && now.Sub(pst.Running) < lesson.RunStale
		due = lesson.Due(c, st, waiting, now) && !pruning && !s.PlanHeldFor(limits.PlanClaude, now)

		return nil
	})

	if c == nil || !c.Lessons.On {
		return
	}

	if st.Open != nil {
		a.lessonsFollow(c, st, waiting, now)

		// The day's new lessons go into the open MR rather than wait for it: once the look above left it open and its
		// todo still waits on the owner (one he marked done is closing).
		if cur, err := lesson.LoadState(lessonDir(c)); err != nil || cur.Open == nil || !lesson.OpenTodo(c, cur.Open) {
			return
		}
	}

	if due {
		a.spawnLessonRun(c)
	}
}

// lessonFinished asks the remote whether the open MR is merged or gone; a seam for tests.
var lessonFinished = lesson.Finished

// lessonsFollow looks at the open MR: the owner marked its todo done, or it is merged or gone on the remote. Then
// its lessons are settled, the todo is done, and the roles' checkout is brought up to it (or the owner gets the one
// command). While it is open, its todo tells how many new lessons wait.
func (a *app) lessonsFollow(c *crew.Crew, st lesson.RunState, waiting int, now time.Time) {
	open := st.Open

	ownerDone := false
	if ask, err := cli.AskStore(c).Get(open.Todo); err == nil && !ask.Open() {
		ownerDone = true
	}

	done, merged := false, false

	// The owner's tick on the todo ends it, but whether it was merged is the forge's to say: asked then too (every
	// few minutes while the forge cannot be reached, rather than filing a merged MR as closed).
	if ownerDone && now.Sub(st.Checked) >= lesson.Recheck || now.Sub(st.Checked) >= lesson.CheckEvery {
		repo := c.Lessons.Repo
		if repo == "" {
			repo, _ = lesson.FindRepo(c.Agents)
		}

		if repo == "" {
			done = ownerDone
		} else if d, m, err := lessonFinished(repo, "origin", open.Branch, open.Target, open.Base, open.Tip, open.Applied); err == nil {
			done, merged = d || ownerDone, m
		}

		st.Checked = now
	}

	var catchupCmd string

	if done && merged {
		repo := c.Lessons.Repo
		if repo == "" {
			repo, _ = lesson.FindRepo(c.Agents)
		}

		if ok, cmdLine := lesson.Catchup(repo, "origin", open.Target); !ok {
			catchupCmd = cmdLine
		}
	}

	// A beat has nobody to return an error to: what could not be saved is an event of the log and a note for the
	// dispatcher (lesson.Problems), and what stopped the record altogether a line of the beat's output.
	err := a.WithState(func(s *shift.Shift) error {
		cur, err := lesson.LoadState(lessonDir(c))
		if err != nil || cur.Open == nil || cur.Open.Branch != open.Branch {
			return err
		}

		// A run folded lessons into the MR while the remote was asked: the answer is about the tip and lessons read
		// before, and would settle the new ones, unmerged, as merged. Nothing is recorded; the next beat asks again.
		if done && !lesson.SameOpenMR(*cur.Open, *open) {
			s.Log("ticker", "lessons-recheck", "", "the MR moved while it was looked at: "+txt.IfEmpty(cur.Open.URL, cur.Open.Branch))

			return nil
		}

		cur.Checked = st.Checked

		var problems lesson.Problems

		if !done {
			if waiting != cur.Open.Waiting {
				if ask, err := cli.AskStore(s.Crew).Get(cur.Open.Todo); err == nil && ask.Open() {
					ask.Text = lesson.WithWaiting(ask.Text, waiting)
					ask.Updated = s.Now()

					// Said once, not at every beat: the count is remembered whether or not the todo took it.
					if err := cli.AskStore(s.Crew).Put(ask); err != nil {
						problems.Add("todo "+ask.ID, err)
					}
				}

				cur.Open.Waiting = waiting
			}

			return shift.Partial(errors.Join(problems.Report(s), lesson.SaveState(lessonDir(c), cur)))
		}

		store := lessonStore(s.Crew)

		for _, id := range cur.Open.IDs {
			l, err := store.Get(id)
			if err != nil {
				problems.Add("lesson "+id, err)

				continue
			}

			if l.State != lesson.InMR {
				continue
			}

			l.State, l.Updated = lesson.Dropped, s.Now()
			if merged && l.Verdict == "applied" {
				l.State = lesson.Merged
			} else if !merged {
				l.Reason = "the MR was closed without a merge"
			}

			if err := store.Put(l); err != nil {
				problems.Add("lesson "+id, err)
			}
		}

		what := "closed"
		if merged {
			what = "merged"
		}

		if ask, err := cli.AskStore(s.Crew).Get(cur.Open.Todo); err == nil && ask.Open() {
			if _, err := cli.AskStore(s.Crew).Close(ask.ID, asks.Done, "the MR was "+what, s.Now()); err != nil {
				problems.Add("todo "+ask.ID, err)
			}
		}

		if catchupCmd != "" {
			_, err := cli.AskStore(s.Crew).Add(asks.Ask{Kind: asks.Check, Title: "Pull the merged lessons",
				Text: "The lessons MR is merged, but the checkout the roles read is ahead, dirty or on another branch, " +
					"so zmina left it alone. Bring it up with: " + catchupCmd, Role: "ticker", By: "ticker"}, s.Now())
			if err != nil {
				problems.Add("the todo to pull the merged lessons", err)
			}
		}

		s.Log("ticker", "lessons-"+what, "", txt.IfEmpty(cur.Open.URL, cur.Open.Branch))
		cur.Open, cur.Catchup = nil, catchupCmd

		return shift.Partial(errors.Join(problems.Report(s), lesson.SaveState(lessonDir(c), cur)))
	})
	if err != nil {
		a.printTick([]string{"lessons: " + strings.ReplaceAll(err.Error(), "\n", "; ")})
	}
}

// spawnLessonRun starts `zmina lesson triage --scheduled` for the crew in a process of its own, its output in the
// lessons dir.
func (a *app) spawnLessonRun(c *crew.Crew) { lesson.Spawn(c, "triage") }
