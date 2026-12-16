package asking

import (
	"errors"
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/orgview"
	"github.com/iamnikolie/zmina/internal/cli/ops/worklist"
	"github.com/iamnikolie/zmina/internal/decisions"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/recovery"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/todoanswer"
	"github.com/iamnikolie/zmina/internal/todolist"
	"github.com/iamnikolie/zmina/internal/word"
	"github.com/spf13/cobra"
)

func init() { commands.Add(cli.GroupOwner, build((*area).decisionsCommand)) }

func (a *area) decisionsCommand() *cobra.Command {
	root := &cobra.Command{Use: "decisions", Short: "Review impact, changes, equivalent questions and owner decisions for this crew"}
	var five, mark, allRecords bool
	for _, spec := range []struct{ name, desc string }{
		{"queue", "Rank open requests by the observable impact of delay"},
		{"changes", "Changes in asks, tasks and work since the last saved visit"},
		{"why", "Show a decision's recommendation, evidence, rule and recorded answer"},
		{"groups", "Inspect equivalent low-stakes choices and their exact group token"},
		{"interventions", "Owner actions by delivered work, including direct task answers"},
		{"conflicts", "Compare different recorded answers on the same explicit topic"},
		{"commitments", "Find overdue follow-ups and untracked dated promises in task notes or handoffs"},
	} {
		c := &cobra.Command{Use: spec.name, Short: spec.desc, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
			read := a.ReadState
			if spec.name == "changes" && mark {
				read = a.WithState
			}
			return read(func(s *shift.Shift) error {
				if spec.name == "changes" && mark {
					if err := a.OwnerHandIn(s, "mark a decision visit"); err != nil {
						return err
					}
				}
				return a.readDecisions(s, spec.name, args, five, mark, allRecords)
			})
		}}
		switch spec.name {
		case "commitments":
			c.Flags().BoolVar(&allRecords, "all", false, "include undated follow-ups and unavailable handoffs")
		case "queue":
			c.Flags().BoolVar(&five, "five", false, "up to five highest-impact decisions and waiting tasks")
		case "changes":
			c.Flags().BoolVar(&mark, "mark", false, "save this complete view as the next comparison point")
		case "why":
			c.Use += " <A-n>"
			c.Args = cobra.ExactArgs(1)
		}
		root.AddCommand(c)
	}
	var option string
	answer := &cobra.Command{Use: "answer <token>", Short: "Apply one explicit offered option to the inspected group", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		return a.answerDecisionGroup(args[0], option)
	}}
	answer.Flags().StringVar(&option, "option", "", "exact answer from the group's shared options")
	_ = answer.MarkFlagRequired("option")
	root.AddCommand(answer)
	return root
}

func (a *area) readDecisions(s *shift.Shift, op string, args []string, five, mark, allRecords bool) error {
	now := s.Now()
	if op == "why" {
		q, err := cli.AskStore(s.Crew).Get(args[0])
		if err != nil {
			return err
		}
		e, err := decisions.Explain(s.Crew, q, now)
		if err != nil {
			return err
		}
		return a.PrintJSON(e)
	}
	if op == "commitments" {
		st, err := recovery.Load(s.Crew.StateDir())
		if err != nil {
			return err
		}
		tasks, err := cli.TaskStore(s.Crew).All()
		if err != nil {
			return err
		}
		rows, err := decisions.Commitments(s.Crew.StateDir(), st, tasks, now)
		if err != nil {
			return err
		}
		if !allRecords {
			undated, unreadable := 0, 0
			dated := rows[:0]
			for _, r := range rows {
				switch r.Status {
				case "undated":
					undated++
				case "handoff unavailable":
					unreadable++
				default:
					dated = append(dated, r)
				}
			}
			if undated+unreadable > 0 {
				fmt.Fprintf(a.Err, "%d undated follow-ups and %d unreadable handoffs omitted, inspect with --all\n", undated, unreadable)
			}
			rows = dated
		}
		return a.PrintJSON(rows)
	}
	all, bad, err := cli.AskStore(s.Crew).Scan()
	if err != nil {
		return err
	}
	if len(bad) > 0 {
		return fmt.Errorf("incomplete asks: %s", bad[0])
	}
	switch op {
	case "groups":
		works, err := worklist.WorkStore(s.Crew).All()
		if err != nil {
			return err
		}
		return a.PrintJSON(decisions.Groups(s.Crew, all, works, now))
	case "conflicts":
		words, bad, err := orgview.SaidStore(s.Crew).Scan()
		if err != nil {
			return err
		}
		if len(bad) > 0 {
			return fmt.Errorf("incomplete decisions: %s", bad[0])
		}
		var said []word.Said
		for _, w := range words {
			said = append(said, word.FromWord(w, s.Crew.Name))
		}
		for _, q := range all {
			if x, ok := word.FromAsk(q, s.Crew.Name); ok && q.ClosedBy != "" {
				said = append(said, x)
			}
		}
		return a.PrintJSON(decisions.Conflicts(said))
	}
	b, err := worklist.WorkBook(a.App, s)
	if err != nil {
		return err
	}
	if b.Incomplete {
		return errors.New("incomplete ledger, visit cursor unchanged")
	}
	switch op {
	case "changes":
		var rows []decisions.Explanation
		for _, q := range all {
			if e, err := decisions.Explain(s.Crew, q, now); err == nil {
				rows = append(rows, e)
			}
		}
		d, err := decisions.Changes(s.Crew.StateDir(), b, rows, now, mark)
		if err != nil {
			return err
		}
		return a.PrintJSON(d)
	case "interventions":
		log, err := (&events.Log{Path: s.Crew.Layout().Events()}).Read(events.Filter{})
		if err != nil {
			return err
		}
		return a.PrintJSON(decisions.Interventions(b, all, log))
	default:
		items, bad := todolist.Todo(s.Crew, now, s.Views())
		if len(bad) > 0 {
			return fmt.Errorf("incomplete queue: %s", bad[0])
		}
		todolist.Rank(items, b.Works, b.Tasks, b.Node, b.Crew, now)
		return a.PrintJSON(decisions.Queue(items, five))
	}
}

func (a *area) answerDecisionGroup(token, option string) error {
	return a.WithState(func(s *shift.Shift) error {
		if err := a.OwnerHandIn(s, "answer a group of decisions"); err != nil {
			return err
		}
		all, bad, err := cli.AskStore(s.Crew).Scan()
		if err != nil {
			return err
		}
		if len(bad) > 0 {
			return errors.New("incomplete asks, no answer attempted")
		}
		works, err := worklist.WorkStore(s.Crew).All()
		if err != nil {
			return err
		}
		g, err := decisions.Select(decisions.Groups(s.Crew, all, works, s.Now()), token, option)
		if err != nil {
			return err
		}
		var done []string
		for _, id := range g.IDs {
			// Each first answer keeps the normal role notification, queue and
			// audit behavior. Do not retry a partially successful group blindly.
			if _, err := todoanswer.AnswerTodo(s, "hand", "", "answer", id, option, ""); err != nil {
				return shift.Partial(fmt.Errorf("answered %v, stopped at %s: %w", done, id, err))
			}
			done = append(done, id)
		}
		s.Log("hand", "decision-group", "", token+" "+strings.Join(done, " "))
		return a.PrintJSON(done)
	})
}
