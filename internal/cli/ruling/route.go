package ruling

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/assign"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/spf13/cobra"
)

// ExitNoRoute is the exit code of zmina route when no rule matched: nothing is picked, pick by hand.
const ExitNoRoute = 2

func init() { commands.Add(cli.GroupDispatcher, build((*area).routeCommand)) }

func (a *area) routeCommand() *cobra.Command {
	var (
		ask             assign.RouteAsk
		explain, asJSON bool
	)

	c := &cobra.Command{
		Use:   "route [<asked...>]",
		Short: "Which seat takes this work, by the crew file's routes (--repo, --project, --kind, --after, --of); exit 2: no rule matched",
		Long: `The crew file's routes: say which seat takes a piece of work: the first rule that matches and yields a seat wins.
The answer is advice, nothing is recorded; zmina task new --route records the task for the seat. The work is what the
flags say, never parsed from words; the asked text only goes into the command lines printed under the answer.

Exit 0 with an answer, 2 when no rule matched (pick by hand) or the crew file has no routes.`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.ReadState(func(s *shift.Shift) error {
				d, err := assign.DecideRoute(a.Err, s, ask)
				if err != nil {
					return err
				}

				if asJSON {
					err = a.printRouteJSON(d.JSON(explain))
				} else {
					err = a.writeRoute(d, ask, strings.Join(args, " "), explain)
				}

				if err == nil && !d.Matched() {
					cmd.SilenceErrors = true

					return &cli.ExitError{Code: ExitNoRoute}
				}

				return err
			})
		},
	}

	c.Flags().StringVar(&ask.Repo, "repo", "", "the repository the work is in: a directory under the crew's dir, or a path")
	c.Flags().StringVar(&ask.Project, "project", "", "the project it is for (default: the repo's directory name)")
	ask.Flags(c)
	c.Flags().BoolVar(&explain, "explain", false, "every rule asked, in order, with why it did or did not answer")
	c.Flags().BoolVar(&asJSON, "json", false, "JSON output: to, action, rule, name, why, alternatives, limits, stale (--explain adds the rules asked)")

	return c
}

// printRouteJSON prints the answer's JSON as it reads: a < in a reason (claude 7d 41% < codex week 50%) stays one.
func (a *area) printRouteJSON(v any) error {
	enc := json.NewEncoder(a.Out)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)

	return enc.Encode(v)
}

// writeRoute prints the answer: with explain the rules asked first, then the answer's line, then the commands that
// carry it out.
func (a *area) writeRoute(d route.Decision, ask assign.RouteAsk, asked string, explain bool) error {
	if explain {
		if err := d.WriteExplain(a.Out); err != nil {
			return err
		}

		if len(d.Trace) > 0 {
			fmt.Fprintln(a.Out)
		}
	}

	fmt.Fprintln(a.Out, d.Headline())

	for _, line := range a.routeCommands(d, ask, asked) {
		fmt.Fprintln(a.Out, "  "+line)
	}

	return nil
}

// crewArgs are the flags that aim a printed command at the crew this one was aimed at; none for the default crew.
func (a *area) crewArgs() string {
	switch {
	case a.CrewFile != "":
		return " --crew " + cli.ShellWord(a.CrewFile)
	case a.Config != "":
		return " --config " + cli.ShellWord(a.Config)
	}

	return ""
}

// routeCommands are the command lines that carry the answer out, ready to run.
func (a *area) routeCommands(d route.Decision, ask assign.RouteAsk, asked string) []string {
	text := txt.QuoteArg("…")
	if asked != "" {
		text = txt.QuoteArg(asked)
	}

	zmina := "zmina" + a.crewArgs()

	switch d.Action {
	case route.ActionTell:
		return []string{fmt.Sprintf("%s tell %s %s", zmina, cli.ShellWord(d.To), text)}
	case route.ActionTask, route.ActionUpTask, route.ActionCopy:
	default:
		return nil
	}

	line := fmt.Sprintf("%s task new %s", zmina, cli.ShellWord(d.To))

	if ask.Repo != "" {
		line += " --repo " + cli.ShellWord(ask.Repo)
		// Work in a repo goes in its own worktree, unless it goes on from or reviews a task.
		if ask.After == "" && ask.Of == "" && ask.Branch == "" {
			line += " --worktree"
		}
	}

	if ask.Project != "" {
		line += " --project " + cli.ShellWord(ask.Project)
	}

	// A review says it is one: task new asks the routes again, and without them rule 5 is not the rule that answers it.
	if strings.TrimSpace(ask.Kind) == route.ReviewKind && ask.Of != "" {
		line += " --kind review --of " + cli.ShellWord(ask.Of)
		if ask.Rereview {
			line += " --rereview"
		}
	}

	if strings.TrimSpace(ask.Kind) == route.ReviewKind && ask.Branch != "" {
		line += " --kind review --branch " + cli.ShellWord(ask.Branch)
	}

	line += " --title " + txt.QuoteArg("…") + " " + text
	lines := []string{line}

	switch d.Action {
	case route.ActionUpTask:
		lines = append(lines, fmt.Sprintf("%s is down: then  %s", d.To, upLine(zmina, d.To)))
	case route.ActionCopy:
		lines = append(lines, fmt.Sprintf("%s is a new copy: then  %s", d.To, upLine(zmina, d.To)))
	}

	return lines
}

// upLine starts a seat on a task not recorded yet: a copy is started as its role with --as.
func upLine(zmina, seat string) string {
	base, n, ok := shift.SplitInstance(seat)
	if !ok {
		return fmt.Sprintf("%s up %s --task T-<n>", zmina, cli.ShellWord(seat))
	}

	return fmt.Sprintf("%s up %s --as %d --task T-<n>", zmina, cli.ShellWord(base), n)
}
