package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/criteria"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
)

// criteriaCommand is the owner's criteria for kinds of work read by meaning: he writes them, a checker will hold a draft to
// them, a verdict will name the version and its sum.
func (a *app) criteriaCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "criteria",
		Short: "The owner's criteria for a kind of work read by meaning: set a new version (his hand only), list, show, check a draft",
	}

	c.AddCommand(a.criteriaSetCommand(), a.criteriaLsCommand(), a.criteriaShowCommand(), a.criteriaCheckCommand(),
		a.criteriaDraftsCommand(), a.criteriaChecksCommand())

	return c
}

func (a *app) criteriaStore(s *shift.Shift) criteria.Store {
	return criteria.Store{Dir: s.Crew.Layout().Criteria()}
}

func (a *app) criteriaSetCommand() *cobra.Command {
	var file string

	c := &cobra.Command{
		Use:   "set <kind> --file <md>|-",
		Short: "Write a kind's criteria as its next version, from a file or stdin (the owner's hand; a role is refused)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			kind := args[0]
			if err := criteria.CheckKind(kind); err != nil {
				return err
			}

			if file == "" {
				return errors.New("give the criteria with --file <path>, or --file - for stdin")
			}

			return a.readState(func(s *shift.Shift) error {
				// What a checker holds work to is the owner's word: a role that wrote it would judge its own case.
				if err := a.ownerHandIn(s, "zmina criteria set"); err != nil {
					return err
				}

				var (
					text []byte
					err  error
				)

				if file == "-" {
					text, err = readAllStdin()
				} else {
					text, err = os.ReadFile(file)
				}

				if err != nil {
					return err
				}

				v, changed, err := a.criteriaStore(s).Set(kind, text)
				if err != nil {
					return err
				}

				if !changed {
					fmt.Fprintf(a.out, "criteria %s v%d %s: unchanged (the text is the latest version's)\n", v.Kind, v.N, v.Short())

					return nil
				}

				s.Log("", "criteria-set", "", fmt.Sprintf("%s v%d %s", v.Kind, v.N, v.Short()))
				fmt.Fprintf(a.out, "criteria %s v%d %s · %d bytes\n", v.Kind, v.N, v.Short(), len(v.Text))

				return nil
			})
		},
	}

	c.Flags().StringVar(&file, "file", "", "the criteria, Markdown (- for stdin)")

	return c
}

func (a *app) criteriaLsCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "ls",
		Short: "List the kinds with criteria: the latest version, its sum and age, how many versions",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.readState(func(s *shift.Shift) error {
				st := a.criteriaStore(s)

				kinds, err := st.Kinds()
				if err != nil {
					return err
				}

				if len(kinds) == 0 {
					fmt.Fprintln(a.out, "no criteria (the owner writes a kind's with zmina criteria set <kind> --file <md>)")

					return nil
				}

				for _, k := range kinds {
					vs, err := st.Versions(k)
					if err != nil {
						return err
					}

					v := vs[len(vs)-1]
					fmt.Fprintf(a.out, "%s  v%d  %s  %s  %s\n", k, v.N, v.Short(), txt.Age(max(s.Now().Sub(v.At), 0)), versionsWord(len(vs)))
				}

				return nil
			})
		},
	}
}

func versionsWord(n int) string {
	if n == 1 {
		return "1 version"
	}

	return fmt.Sprintf("%d versions", n)
}

func (a *app) criteriaShowCommand() *cobra.Command {
	var version int

	c := &cobra.Command{
		Use:   "show <kind> [--version <n>]",
		Short: "Print a kind's criteria: the latest version, or --version n",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.readState(func(s *shift.Shift) error {
				st := a.criteriaStore(s)

				var (
					v   criteria.Version
					err error
				)

				if version > 0 {
					v, err = st.Get(args[0], version)
				} else {
					v, err = st.Latest(args[0])
				}

				if errors.Is(err, criteria.ErrNone) {
					return fmt.Errorf("%s has no criteria (the owner writes them with zmina criteria set %s --file <md>)", args[0], args[0])
				}

				if err != nil {
					return err
				}

				fmt.Fprintf(a.out, "criteria %s v%d %s · written %s ago\n\n", v.Kind, v.N, v.Sum, txt.Age(max(s.Now().Sub(v.At), 0)))
				fmt.Fprint(a.out, string(v.Text))

				if !strings.HasSuffix(string(v.Text), "\n") {
					fmt.Fprintln(a.out)
				}

				return nil
			})
		},
	}

	c.Flags().IntVar(&version, "version", 0, "the version to print (default: the latest)")

	return c
}

func (a *app) criteriaCheckCommand() *cobra.Command {
	var (
		taskID, author, model string
		budget                float64
		asJSON                bool
	)

	c := &cobra.Command{
		Use: "check <kind> <draft> [--task T-n] [--author <role>] [--model m] [--budget usd] [--json]",
		Short: "Hold a draft to the kind's latest criteria: a checker of the other model family than the author's answers each " +
			"criterion, zmina keeps the check",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			kind, draft := args[0], args[1]
			if err := criteria.CheckKind(kind); err != nil {
				return err
			}

			return a.readState(func(s *shift.Shift) error {
				ask, err := a.criteriaCheckAsk(s, cmd.Flags().Changed("model") || cmd.Flags().Changed("budget"), taskID, author)
				if err != nil {
					return err
				}

				ask.Kind, ask.Draft, ask.Model, ask.Budget, ask.At = kind, draft, model, budget, s.Now()

				run := a.checker
				if run == nil {
					run = criteria.Exec
				}

				ch, err := a.criteriaStore(s).Hold(cmd.Context(), ask, run)
				if errors.Is(err, criteria.ErrNone) {
					return fmt.Errorf("%s has no criteria (the owner writes them with zmina criteria set %s --file <md>)", kind, kind)
				}

				if err != nil {
					return err
				}

				s.Log(roleOf(s.By), "criteria-check", ch.Task, criteriaCheckLine(ch))

				if asJSON {
					data, err := json.MarshalIndent(ch, "", "  ")
					if err != nil {
						return err
					}

					fmt.Fprintln(a.out, string(data))
				} else {
					printCriteriaCheck(a, ch)
				}

				if ch.Outcome == criteria.Error {
					return fmt.Errorf("criteria check %s %d: no answer: %s", ch.Kind, ch.N, ch.Problem)
				}

				return nil
			})
		},
	}

	c.Flags().StringVar(&taskID, "task", "", "the task the draft is for")
	c.Flags().StringVar(&author, "author", "", "the role that wrote the draft (the owner's hand; a role checks its own drafts)")
	c.Flags().StringVar(&model, "model", "", "the checker's model (the owner's hand; default: sonnet for Claude, Codex's own for Codex)")
	c.Flags().Float64Var(&budget, "budget", criteria.DefaultBudget, fmt.Sprintf("what the check may spend, USD (the owner's hand; at most %.2f)", criteria.MaxBudget))
	c.Flags().BoolVar(&asJSON, "json", false, "print the kept check as JSON")

	return c
}

// criteriaCheckAsk is who a check is for: the draft's author and its model family, who runs it, the task. A role checks its
// own drafts at the default model and budget: naming another author, a model or a budget would let it pick its own
// checker, so those are the owner's hand. The owner names the author, or the task's role is.
func (a *app) criteriaCheckAsk(s *shift.Shift, tuned bool, taskID, author string) (criteria.Ask, error) {
	by := s.By
	role := roleOf(by)

	if tuned || (author != "" && author != role) {
		if err := a.ownerHandIn(s, "naming a check's author, model or budget"); err != nil {
			return criteria.Ask{}, err
		}
	}

	ask := criteria.Ask{By: by, Namespace: crew.ExpandHome(s.Crew.Namespace)}

	var t task.Task

	if taskID != "" {
		var err error

		t, err = taskStore(s.Crew).Get(taskID)
		if err != nil {
			return criteria.Ask{}, err
		}

		ask.Task = t.ID
	}

	switch {
	case author != "":
		ask.Author = author
	case role != "":
		ask.Author = role
	case t.Role != "":
		ask.Author = t.Role
	default:
		return criteria.Ask{}, errors.New("name the draft's author: --author <role>, or --task T-n of the role that wrote it")
	}

	r, err := s.Crew.Role(seatBase(ask.Author))
	if err != nil {
		return criteria.Ask{}, err
	}

	ask.AuthorFamily = criteria.Claude
	if r.IsCodex() {
		ask.AuthorFamily = criteria.Codex
	}

	return ask, nil
}

// roleOf is the role an actor is, "" for the owner's hand and for a Codex thread that is no seat's.
func roleOf(by string) string {
	if by == "" || by == "hand" || by == shift.ActorCodexThread {
		return ""
	}

	return by
}

// seatBase is a role name without its copy number: dev#2 runs as dev's copy, on dev's settings.
func seatBase(name string) string {
	b, _, _ := strings.Cut(name, "#")

	return b
}

// criteriaCheckLine is a check in one line, as the log keeps it.
func criteriaCheckLine(c criteria.Check) string {
	head := fmt.Sprintf("%s %d v%d %s: %s", c.Kind, c.N, c.Version, txt.Short12(c.Sum), c.Outcome)

	switch c.Outcome {
	case criteria.Error:
		return head + " (" + c.Problem + ")"
	default:
		return fmt.Sprintf("%s, %d of %d met, checker %s for %s", head, len(c.Results)-len(c.Failed()), len(c.Results), c.Family, c.Author)
	}
}

func printCriteriaCheck(a *app, c criteria.Check) {
	checker := string(c.Family)
	if c.Model != "" {
		checker += " " + c.Model
	}

	cost := ""
	if c.Cost > 0 {
		cost = fmt.Sprintf(" · $%.2f", c.Cost)
	}

	fmt.Fprintf(a.out, "criteria check %s %d: %s · criteria v%d %s · checker %s for %s (%s)%s\n", c.Kind, c.N, c.Outcome, c.Version,
		txt.Short12(c.Sum), checker, c.Author, c.AuthorFamily, cost)

	for _, r := range c.Results {
		mark := "pass"
		if !r.Pass {
			mark = "fail"
		}

		line := fmt.Sprintf("  %s  %d  %s", mark, r.N, r.Text)
		if r.Quote != "" {
			line += fmt.Sprintf("  · %q", r.Quote)
		}

		if r.Why != "" {
			line += "  (" + r.Why + ")"
		}

		fmt.Fprintln(a.out, line)
	}
}
