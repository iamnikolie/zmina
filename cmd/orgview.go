package cmd

import (
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/orgops"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/space"
	"github.com/iamnikolie/zmina/internal/todolist"
	"github.com/iamnikolie/zmina/internal/txt"
)

// recentShared is how many of the newest shared files the overview names.
const recentShared = 5

func (a *app) orgOverviewCommand() *cobra.Command {
	return &cobra.Command{
		Use: "overview <org>",
		Short: "An organization at a glance, what zmina <org> shows: each crew on each of its nodes, its roles up and " +
			"open asks there, another node asked over the mesh; the newest shared files with their age",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error { return a.orgOverview(args[0]) },
	}
}

// glance is how one member crew stands on one node: its roles up and its open asks; err says why it was not read, and
// the rest is then empty. partial is why its list of asks is not all there, so asks may be short.
type glance struct {
	up      []string
	asks    []todolist.Item
	partial []string
	err     error
}

// orgOverview prints the organization name names: a crew in none is an organization of one. A crew that does not
// answer is a row saying why, never the end of the page.
func (a *app) orgOverview(name string) error {
	o, err := cli.OpenOrg(name)
	if err != nil {
		return err
	}

	if decl := o.Decl; decl != nil {
		fmt.Fprintf(a.Out, "organization %s · rev %d · home %s\n", name, decl.Rev, decl.Home)
	} else {
		fmt.Fprintf(a.Out, "crew %s, in no organization\n", name)
	}

	glances, labels := a.glances(o), o.Labels()

	w := tabwriter.NewWriter(a.Out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "CREW\tNODE\tUP\tASKS")

	var unread []string

	for i, p := range o.Places {
		g, short, label := glances[i], cli.ShortOf(name, p.Crew), labels[i]

		if g.err != nil {
			fmt.Fprintf(w, "%s\t%s\tnot read\t-\n", short, p.Node)
			unread = append(unread, fmt.Sprintf("%s not read: %s", label, txt.Clip(cli.PrintableLine(g.err.Error()), 200)))

			continue
		}

		up := fmt.Sprint(len(g.up))
		if len(g.up) > 0 {
			up += ": " + txt.Clip(cli.PrintableLine(strings.Join(g.up, ", ")), 60)
		}

		asks := fmt.Sprint(len(g.asks))
		if len(g.partial) > 0 {
			asks += "+?"
			unread = append(unread, fmt.Sprintf("%s asks not all read: %s", label,
				txt.Clip(cli.PrintableLine(strings.Join(g.partial, "; ")), 200)))
		}

		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", short, p.Node, up, asks)
	}

	if err := w.Flush(); err != nil {
		return err
	}

	for _, u := range unread {
		fmt.Fprintln(a.Out, u)
	}

	if o.Decl != nil {
		a.printRecentShared(o)
	}

	return nil
}

// glances reads every place, a glance each in the same order: the ones here one after another, the far ones at once, so
// nodes that do not answer cost one wait, not one each.
func (a *app) glances(o cli.OrgAt) []glance {
	return orgops.AtPlaces(o.Places, func(p orgops.Place) glance {
		switch {
		case p.Err != nil:
			return glance{err: p.Err}
		case p.File != "":
			return a.glanceHere(p.File)
		}

		return glanceFar(o.Me, p)
	})
}

// glanceHere reads the crew of file on this node.
func (a *app) glanceHere(file string) glance {
	sub := a.copy()
	sub.CrewFile, sub.Config = file, ""

	var g glance

	g.err = sub.ReadState(func(s *shift.Shift) error {
		views := s.Views()
		items, problems := todolist.Todo(s.Crew, s.Now(), views)

		g.up, g.partial = orgops.RolesUp(views), problems
		g.asks = openAsks(items)

		return nil
	})

	return g
}

// glanceFar asks p's node for its ls --json and todo ls --json. What that node answers is data, printed and never run.
func glanceFar(me *mesh.Node, p orgops.Place) glance {
	var g glance

	ask, err := cli.FarAsk(me, p)
	if err != nil {
		g.err = err

		return g
	}

	var views []shift.View
	if g.err = ask(&views, "ls", "--json"); g.err != nil {
		return g
	}

	// Complete is false when the far side did not read every ask; a zmina from before it says nothing of it.
	var list struct {
		Items    []todolist.Item `json:"items"`
		Complete *bool           `json:"complete"`
		Problems []string        `json:"problems"`
	}
	if g.err = ask(&list, "todo", "ls", "--json"); g.err != nil {
		return g
	}

	g.up, g.asks = orgops.RolesUp(views), openAsks(list.Items)
	if list.Complete != nil && !*list.Complete {
		g.partial = list.Problems
		if len(g.partial) == 0 {
			g.partial = []string{"its list says it is not complete"}
		}
	}

	return g
}

// openAsks are the asks that wait on the owner: decisions and checks, not what a role decided or a task waiting.
func openAsks(items []todolist.Item) []todolist.Item {
	var out []todolist.Item

	for _, it := range items {
		if it.Waits() && (it.Kind == string(asks.Decision) || it.Kind == string(asks.Check)) {
			out = append(out, it)
		}
	}

	return out
}

// printRecentShared names the newest files of the space, newest first, with how long ago they changed and who changed
// them: from the space's log where zmina <org> files reads it (this node's copy when a member crew is read here, else a
// far member crew's), so "recent" is by age, never by what anyone saw. A crew's task export is one line, its tasks/
// folder with how many cards it holds, at the age of the newest card it still holds, and does not count among the
// files, so the files the roles share are always there.
func (a *app) printRecentShared(o cli.OrgAt) {
	revs, notes, err := o.SpaceLog()
	if err != nil {
		fmt.Fprintf(a.Out, "shared files not read: %s\n", txt.Clip(cli.PrintableLine(err.Error()), 300))

		return
	}

	files := orgops.LiveFiles(revs)
	cards := map[string]int{}

	for p := range files {
		if space.Reserved(p) {
			cards[space.Shelf(p)]++
		}
	}

	w := tabwriter.NewWriter(a.Out, 0, 0, 2, ' ', 0)
	seen, exports := map[string]bool{}, map[string]bool{}
	lines := 0

	for i := len(revs) - 1; i >= 0 && len(seen) < recentShared; i-- {
		for _, it := range revs[i].Items {
			name := cli.PrintableLine(it.Path)

			if shelf := space.Shelf(it.Path); space.Reserved(it.Path) {
				if _, kept := files[it.Path]; !kept || exports[shelf] {
					continue
				}

				exports[shelf] = true
				name = fmt.Sprintf("%s/%s/, %d %s", cli.PrintableLine(shelf), space.Tasks, cards[shelf],
					txt.Plural(cards[shelf], "task card", "task cards"))
			} else {
				if _, kept := files[it.Path]; !kept || seen[it.Path] || len(seen) == recentShared {
					continue
				}

				seen[it.Path] = true
			}

			if lines == 0 {
				fmt.Fprintln(a.Out, "shared files, newest first:")
			}

			lines++
			fmt.Fprintf(w, "  %s\t%s\t%s/%s\n", txt.Age(time.Since(revs[i].At)), name, cli.PrintableLine(revs[i].Crew),
				cli.PrintableLine(revs[i].Role))
		}
	}

	if lines == 0 {
		fmt.Fprintln(a.Out, "no shared files yet")
	}

	_ = w.Flush()

	for _, n := range notes {
		fmt.Fprintln(a.Out, n)
	}
}
