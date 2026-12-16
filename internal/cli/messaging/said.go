package messaging

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/orgview"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/word"
	"github.com/spf13/cobra"
)

// The owner's word, given once (zmina said): a role that hears him decide in its own chat records the quote, the topic,
// where and when; every node of the organization reads those records and his answers on the todo (said ls), and a new
// question to him that repeats one of them is refused with it (todo add).

func init() { commands.Add(cli.GroupDispatcher, build((*area).saidCommand)) }

func (a *area) saidCommand() *cobra.Command {
	var w word.Word

	c := &cobra.Command{
		Use: `said "<quote>" --about "<topic>" [--task T-n] [--from <role>] | said ls [--about "<topic>"] [--here] [--json]`,
		Short: "Record the owner's word you heard in your own chat (the quote, the topic it settles), for every node of the " +
			"organization to read instead of asking him again; prints its id (S-3)",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			w.Quote = strings.TrimSpace(strings.Join(args, " "))
			w.About = cli.OneLine(w.About)

			switch {
			case w.Quote == "":
				return errors.New("said: the owner's words, as he said them")
			case word.Key(w.About) == "":
				return errors.New(`said: --about "<topic>": the few words his word settles, the key a later question is matched by`)
			}

			return a.WithState(func(s *shift.Shift) error {
				if w.Role == "" {
					w.Role = s.By
				}

				if w.Task != "" {
					w.Task = task.Normalize(w.Task)
				}

				w.Session, w.Entered, w.At = cli.DocSession(), s.Entered, s.Now()

				added, err := orgview.SaidStore(s.Crew).Add(w)
				if err != nil {
					return err
				}

				s.Log(added.Role, "said", added.Task, added.ID+" about "+added.About+": "+added.Quote)
				fmt.Fprintln(a.Out, added.ID)

				return nil
			})
		},
	}

	c.Flags().StringVar(&w.About, "about", "", "the topic his word settles, in a few words (required): a question to him on the same topic, on any node of the organization, is refused with this word")
	c.Flags().StringVar(&w.Task, "task", "", "the task it is about")
	c.Flags().StringVar(&w.Role, "from", "", "the role that heard it (default $ZMINA_ROLE, else hand)")
	c.AddCommand(a.saidLsCommand())

	return c
}

func (a *area) saidLsCommand() *cobra.Command {
	var (
		about        string
		here, asJSON bool
	)

	c := &cobra.Command{
		Use: "ls",
		Short: "The owner's word across the organization, newest first: what roles heard him say (zmina said) and his answers " +
			"on the todo, each with its crew and node; a node that does not answer is named, not fatal",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			var (
				all      []word.Said
				problems []string
			)

			if here {
				var err error
				if all, problems, err = orgview.SaidHere(a.App, a.CrewPath()); err != nil {
					return err
				}
			} else {
				all, problems = orgview.SaidOrg(a.App, cmd.Context())
			}

			if k := word.Key(about); k != "" {
				all = slices.DeleteFunc(all, func(s word.Said) bool { return word.Key(s.About) != k })
			}

			slices.SortStableFunc(all, func(x, y word.Said) int { return y.At.Compare(x.At) })

			if asJSON {
				if all == nil {
					all = []word.Said{}
				}

				return a.PrintJSON(struct {
					Said     []word.Said `json:"said"`
					Complete bool        `json:"complete"`
					Problems []string    `json:"problems,omitempty"`
				}{all, len(problems) == 0, problems})
			}

			return a.printSaid(all, problems)
		},
	}

	c.Flags().StringVar(&about, "about", "", "only the word on this topic")
	c.Flags().BoolVar(&here, "here", false, "only this crew on this node (what another node asks of this one)")
	c.Flags().BoolVar(&asJSON, "json", false, "JSON output: {said, complete, problems}")

	return c
}

// printSaid prints the owner's word a line each, newest first, every cell one printable line (a far crew's text is data);
// then what was not read.
func (a *area) printSaid(all []word.Said, problems []string) error {
	if len(all) == 0 {
		fmt.Fprintln(a.Out, "no word of the owner's recorded")
	}

	w := tabwriter.NewWriter(a.Out, 0, 0, 2, ' ', 0)

	for i, s := range all {
		if i == 0 {
			fmt.Fprintln(w, "CREW\tNODE\tREF\tAGE\tROLE\tABOUT\tWORD")
		}

		said := s.Words
		if s.Kind == word.KindAnswer {
			said = cmp.Or(s.Question, "?") + " → " + s.Words
		}

		row := []string{s.Crew, txt.Dash(s.Node), s.Ref, txt.Age(time.Since(s.At)), txt.Dash(s.Role), txt.Dash(s.About), txt.Clip(said, 140)}
		for j := range row {
			row[j] = cli.PrintableLine(row[j])
		}

		fmt.Fprintln(w, strings.Join(row, "\t"))
	}

	if err := w.Flush(); err != nil {
		return err
	}

	for _, p := range problems {
		fmt.Fprintln(a.Out, txt.Clip(cli.PrintableLine(p), 300))
	}

	return nil
}
