package meshing

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crewname"
	"github.com/iamnikolie/zmina/internal/orgops"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/spf13/cobra"
)

// The organization's lists, what zmina <org> tasks|asks|files prints: one table of the rows of every member crew, its
// short first, each crew read where the overview reads it. A crew not read is a line under the table, never its end.

func (a *area) orgListCommands() []*cobra.Command {
	list := func(use, short string, run func(string) error) *cobra.Command {
		return &cobra.Command{Use: use + " <org>", Short: short, Args: cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error { return run(args[0]) }}
	}

	return []*cobra.Command{
		list("tasks", "What zmina <org> tasks shows: the active tasks of every member crew, its short first", a.orgTasks),
		list("asks", "What zmina <org> asks shows: the open asks (decisions, checks) of every member crew, its short first", a.orgAsks),
		list("files", "What zmina <org> files shows: the shared space's files, newest first, with the crew that changed each last", a.orgFiles),
	}
}

func (a *area) orgTasks(name string) error {
	o, err := crewname.OpenOrg(name)
	if err != nil {
		return err
	}

	got := orgops.AtPlaces(o.Places, func(p orgops.Place) (g placeRows) {
		var tasks []task.Task

		switch {
		case p.Err != nil:
			g.err = p.Err
		case p.File != "":
			sub := a.Copy()
			sub.CrewFile, sub.Config = p.File, ""
			g.err = sub.ReadState(func(s *shift.Shift) error {
				all, problems, err := cli.TaskStore(s.Crew).Scan()
				tasks, g.partial = all, problems

				return err
			})
		default:
			var ask func(any, ...string) error
			if ask, g.err = farAsk(o.Me, p); g.err == nil {
				g.err = ask(&tasks, "task", "ls", "--json")
			}
		}

		for _, t := range tasks {
			if t.State.Active() {
				g.rows = append(g.rows, []string{t.ID, txt.Dash(t.Role), t.Status(), txt.Age(time.Since(t.Created)), txt.Clip(t.Headline(), 70)})
			}
		}

		return g
	})

	return a.orgRows(o, "ID\tROLE\tSTATE\tAGE\tWORK", "no active tasks", got)
}

// orgAsks lists the asks the overview counts.
func (a *area) orgAsks(name string) error {
	o, err := crewname.OpenOrg(name)
	if err != nil {
		return err
	}

	glances := a.glances(o)
	got := make([]placeRows, len(glances))

	for i, g := range glances {
		got[i].partial, got[i].err = g.partial, g.err

		for _, it := range g.asks {
			kind := it.Kind
			if it.Decide {
				kind += "!"
			}

			got[i].rows = append(got[i].rows, []string{it.ID, kind, txt.Age(time.Since(it.Created)), txt.Dash(it.Role), txt.Clip(cmp.Or(it.Title, it.Text), 100)})
		}
	}

	return a.orgRows(o, "ID\tKIND\tAGE\tROLE\tASK", "nothing waits on you", got)
}

// placeRows is what a list read at one place: its rows, why they are not all there (partial), or why none were read.
type placeRows struct {
	rows    [][]string
	partial []string
	err     error
}

// orgRows prints under head the rows got holds for each of o's places, the crew's short and the node first; a place not
// read, or not read whole, is a line under the table.
func (a *area) orgRows(o crewname.OrgAt, head, none string, got []placeRows) error {
	var rows [][]string

	var notes []string

	for i, label := range o.Labels() {
		p, g := o.Places[i], got[i]

		switch {
		case g.err != nil:
			notes = append(notes, label+" not read: "+txt.Clip(cli.PrintableLine(g.err.Error()), 200))
		case len(g.partial) > 0:
			notes = append(notes, label+" not all read: "+txt.Clip(cli.PrintableLine(strings.Join(g.partial, "; ")), 200))
		}

		for _, r := range g.rows {
			rows = append(rows, append([]string{crewname.ShortOf(o.Name, p.Crew), p.Node}, r...))
		}
	}

	return a.printOrgRows("CREW\tNODE\t"+head, none, rows, notes)
}

// printOrgRows prints rows under head, or none when there is none, each cell one printable line (a far crew's text is
// data, never let reach the terminal); then the notes.
func (a *area) printOrgRows(head, none string, rows [][]string, notes []string) error {
	if len(rows) == 0 {
		notes = append([]string{none}, notes...)
	}

	w := tabwriter.NewWriter(a.Out, 0, 0, 2, ' ', 0)
	for i, r := range rows {
		if i == 0 {
			fmt.Fprintln(w, head)
		}

		for j := range r {
			r[j] = cli.PrintableLine(r[j])
		}

		fmt.Fprintln(w, strings.Join(r, "\t"))
	}

	if err := w.Flush(); err != nil {
		return err
	}

	for _, n := range notes {
		fmt.Fprintln(a.Out, n)
	}

	return nil
}

// orgFiles lists the shared space's files as its log has them, newest first, with the crew and role that changed each
// last. Every node of a member crew keeps a full copy and reads its own; a node with none asks the first member crew on
// another node that answers for the log there.
func (a *area) orgFiles(name string) error {
	o, err := crewname.OpenOrg(name)
	if err != nil {
		return err
	} else if o.Decl == nil {
		return fmt.Errorf("crew %s is in no organization: it has no shared space", name)
	}

	revs, notes, err := spaceLog(o)
	if err != nil {
		return a.printOrgRows("", "shared files not read: "+txt.Clip(cli.PrintableLine(err.Error()), 300), nil, nil)
	}

	live := orgops.LiveFiles(revs)

	var rows [][]string

	for _, p := range slices.SortedFunc(maps.Keys(live), func(x, y string) int {
		return cmp.Or(live[y].At.Compare(live[x].At), strings.Compare(x, y))
	}) {
		rows = append(rows, []string{crewname.ShortOf(name, live[p].Crew), txt.Age(time.Since(live[p].At)), txt.Dash(live[p].Role), p})
	}

	return a.printOrgRows("CREW\tAGE\tROLE\tFILE", "no shared files yet", rows, notes)
}
