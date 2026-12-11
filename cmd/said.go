package cmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/orgops"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/todoflow"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/word"
)

// The owner's word, given once (zmina said): a role that hears him decide in its own chat records the quote, the topic,
// where and when; every node of the organization reads those records and his answers on the todo (said ls), and a new
// question to him that repeats one of them is refused with it (todo add).

// repeatWait is how long todo add waits for the far nodes of the organization while it checks a question against the
// owner's word: a node that has not answered by then is not read, and the question is asked.
const repeatWait = 10 * time.Second

func init() { register(groupDispatcher, (*app).saidCommand) }

func (a *app) saidCommand() *cobra.Command {
	var w word.Word

	c := &cobra.Command{
		Use: `said "<quote>" --about "<topic>" [--task T-n] [--from <role>] | said ls [--about "<topic>"] [--here] [--json]`,
		Short: "Record the owner's word you heard in your own chat (the quote, the topic it settles), for every node of the " +
			"organization to read instead of asking him again; prints its id (S-3)",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			w.Quote = strings.TrimSpace(strings.Join(args, " "))
			w.About = oneLine(w.About)

			switch {
			case w.Quote == "":
				return errors.New("said: the owner's words, as he said them")
			case word.Key(w.About) == "":
				return errors.New(`said: --about "<topic>": the few words his word settles, the key a later question is matched by`)
			}

			return a.withState(func(s *shift.Shift) error {
				if w.Role == "" {
					w.Role = s.By
				}

				if w.Task != "" {
					w.Task = task.Normalize(w.Task)
				}

				w.Session, w.Entered, w.At = docSession(), s.Entered, s.Now()

				added, err := saidStore(s.Crew).Add(w)
				if err != nil {
					return err
				}

				s.Log(added.Role, "said", added.Task, added.ID+" about "+added.About+": "+added.Quote)
				fmt.Fprintln(a.out, added.ID)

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

func saidStore(c *crew.Crew) word.Store { return word.Store{Dir: c.Layout().Words()} }

func (a *app) saidLsCommand() *cobra.Command {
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
				if all, problems, err = a.saidHere(a.crewPath()); err != nil {
					return err
				}
			} else {
				all, problems = a.saidOrg(cmd.Context())
			}

			if k := word.Key(about); k != "" {
				all = slices.DeleteFunc(all, func(s word.Said) bool { return word.Key(s.About) != k })
			}

			slices.SortStableFunc(all, func(x, y word.Said) int { return y.At.Compare(x.At) })

			if asJSON {
				if all == nil {
					all = []word.Said{}
				}

				return a.printJSON(struct {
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
func (a *app) printSaid(all []word.Said, problems []string) error {
	if len(all) == 0 {
		fmt.Fprintln(a.out, "no word of the owner's recorded")
	}

	w := tabwriter.NewWriter(a.out, 0, 0, 2, ' ', 0)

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
			row[j] = printableLine(row[j])
		}

		fmt.Fprintln(w, strings.Join(row, "\t"))
	}

	if err := w.Flush(); err != nil {
		return err
	}

	for _, p := range problems {
		fmt.Fprintln(a.out, txt.Clip(printableLine(p), 300))
	}

	return nil
}

// saidHere is the owner's word in the crew of file on this node: its records and his answers on its todo.
func (a *app) saidHere(file string) (out []word.Said, problems []string, err error) {
	sub := *a
	sub.crew, sub.config = file, ""

	err = sub.readState(func(s *shift.Shift) error {
		words, bad, err := saidStore(s.Crew).Scan()
		if err != nil {
			return err
		}

		all, badAsks, err := askStore(s.Crew).Scan()
		if err != nil {
			return err
		}

		problems = append(bad, badAsks...)

		for _, w := range words {
			out = append(out, word.FromWord(w, s.Crew.Name))
		}

		for _, it := range all {
			if said, ok := word.FromAsk(it, s.Crew.Name); ok {
				out = append(out, said)
			}
		}

		return nil
	})

	return out, problems, err
}

// saidOrg is the owner's word on every node of the organization this crew is a member of (a crew in none is one of its
// own), each read where zmina <org> asks reads it: the places here from their files, the far ones over the owner's command
// line to their node (said ls --here --json there) within ctx. problems name what was not read, or not read whole.
func (a *app) saidOrg(ctx context.Context) (out []word.Said, problems []string) {
	o := a.ownOrg()

	type got struct {
		said     []word.Said
		problems []string
		err      error
	}

	read := orgops.AtPlaces(o.places, func(p orgops.Place) (g got) {
		switch {
		case p.Err != nil:
			g.err = p.Err
		case p.File != "":
			g.said, g.problems, g.err = a.saidHere(p.File)
		default:
			var list struct {
				Said     []word.Said `json:"said"`
				Complete *bool       `json:"complete"`
				Problems []string    `json:"problems"`
			}

			ask, err := farAskCtx(ctx, o.me, p)
			if err == nil {
				err = ask(&list, "said", "ls", "--here", "--json")
			}

			g.said, g.problems, g.err = list.Said, list.Problems, err
		}

		for i := range g.said {
			g.said[i].Crew, g.said[i].Node = p.Crew, p.Node
		}

		return g
	})

	labels := o.labels()

	for i, g := range read {
		out = append(out, g.said...)

		switch {
		case g.err != nil:
			problems = append(problems, labels[i]+" not read: "+g.err.Error())
		case len(g.problems) > 0:
			problems = append(problems, labels[i]+" not all read: "+strings.Join(g.problems, "; "))
		}
	}

	return out, problems
}

// ownOrg is the organization the crew of this command is a member of, as zmina <org> reads it, with this crew's own file
// among its places whatever the declaration binds it to; a crew of no organization, or one not under ~/.zmina, is an
// organization of one on this node.
func (a *app) ownOrg() orgAt {
	path := a.crewPath()

	n := names{}
	paths := n.read()

	key := ""

	for k, files := range paths {
		if slices.ContainsFunc(files, func(f string) bool { return samePath(f, path) }) {
			key = k
		}
	}

	name := key
	if o := n.memberOrg(key); o != "" {
		name = o
	}

	o, err := openOrg(name)
	if key == "" || err != nil {
		o = orgAt{name: cmp.Or(key, "here")}
		o.me, _ = mesh.Open(meshDir())
		o.places = nil
	}

	if !slices.ContainsFunc(o.places, func(p orgops.Place) bool { return p.File != "" && samePath(p.File, path) }) {
		here := "here"
		if o.me != nil {
			here = o.me.Name
		}

		c := key
		if cr, err := crew.Load(path); err == nil && cr.Name != "" {
			c = cr.Name
		}

		o.places = append([]orgops.Place{{Crew: cmp.Or(c, "here"), Node: here, File: path}}, o.places...)
	}

	return o
}

// refuseRepeat refuses ask, a new question to the owner, when it repeats his word anywhere in the organization: the same
// topic as a record or an answered ask (--about), or nearly the same words as a question he answered. The role is told
// his word. A node not read in time is passed over: what was not read never refuses a question.
func (a *app) refuseRepeat(ctx context.Context, ask asks.Ask) error {
	ctx, cancel := context.WithTimeout(ctx, repeatWait)
	defer cancel()

	all, _ := a.saidOrg(ctx)

	s, ok := word.Repeat(ask.About, ask.Text, all)
	if !ok {
		return nil
	}

	where := s.Crew
	if s.Node != "" {
		where += " on " + s.Node
	}

	var what string

	if s.Kind == word.KindWord {
		what = fmt.Sprintf(word.Refused+" said it (%s about «%s», heard by %s in %s, %s ago): «%s»", s.Ref,
			todoflow.Quoted(s.About, 120), txt.Dash(s.Role), where, txt.Age(time.Since(s.At)), todoflow.Quoted(s.Words, 600))
	} else {
		what = fmt.Sprintf(word.Refused+" answered it (%s in %s, %s ago, «%s»): «%s»", s.Ref, where,
			txt.Age(time.Since(s.At)), todoflow.Quoted(cmp.Or(s.Question, s.About), 200), todoflow.Quoted(s.Words, 600))
	}

	return fmt.Errorf("%s. Go on by his word. If something changed since, ask again and say what changed; a "+
		"question only he may settle now goes with --decide", what)
}
