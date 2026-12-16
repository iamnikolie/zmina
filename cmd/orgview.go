package cmd

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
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

// farPlace is how to ask the zmina of p's node about p's crew: its address and the words that pick the crew there, over
// the owner's command line to that node, the one zmina ls <node>/<crew> takes. me is nil when this machine is no node.
// ctx can end the lookup sooner than zmina's own deadline.
func farPlace(ctx context.Context, me *mesh.Node, p orgops.Place) (mesh.Addr, []string, error) {
	if me == nil {
		return mesh.Addr{}, nil, fmt.Errorf("%s: this machine is no node of the mesh, so no other node is asked", p.Node)
	}

	addr, err := peerAddr(me, p.Node)
	if err != nil {
		return mesh.Addr{}, nil, err
	}

	sel, err := farCrewCtx(ctx, addr, mesh.Address{Node: p.Node, Crew: p.Crew})

	return addr, sel, err
}

// farAsk is how to ask p's node about p's crew: ask runs words in that crew there and reads its answer as JSON into v,
// data, printed and never run; its error names the node.
func farAsk(me *mesh.Node, p orgops.Place) (ask func(v any, words ...string) error, err error) {
	return farAskCtx(context.Background(), me, p)
}

// farAskCtx is farAsk whose lookups and asks end with ctx too: a reader in a hurry (a question checked against the owner's
// word) gives a far node less time than zmina's own deadline.
func farAskCtx(ctx context.Context, me *mesh.Node, p orgops.Place) (ask func(v any, words ...string) error, err error) {
	addr, sel, err := farPlace(ctx, me, p)
	if err != nil {
		return nil, err
	}

	return func(v any, words ...string) error {
		if err := farJSON(ctx, addr, append(slices.Clone(sel), words...), v); err != nil {
			return fmt.Errorf("%s: %w", p.Node, err)
		}

		return nil
	}, nil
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
	o, err := openOrg(name)
	if err != nil {
		return err
	}

	if decl := o.decl; decl != nil {
		fmt.Fprintf(a.Out, "organization %s · rev %d · home %s\n", name, decl.Rev, decl.Home)
	} else {
		fmt.Fprintf(a.Out, "crew %s, in no organization\n", name)
	}

	glances, labels := a.glances(o), o.labels()

	w := tabwriter.NewWriter(a.Out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "CREW\tNODE\tUP\tASKS")

	var unread []string

	for i, p := range o.places {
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

	if o.decl != nil {
		a.printRecentShared(o)
	}

	return nil
}

// glances reads every place, a glance each in the same order: the ones here one after another, the far ones at once, so
// nodes that do not answer cost one wait, not one each.
func (a *app) glances(o orgAt) []glance {
	return orgops.AtPlaces(o.places, func(p orgops.Place) glance {
		switch {
		case p.Err != nil:
			return glance{err: p.Err}
		case p.File != "":
			return a.glanceHere(p.File)
		}

		return glanceFar(o.me, p)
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

	ask, err := farAsk(me, p)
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

// farJSON runs the far zmina with words and reads its output as JSON into v; an error is the far side's last word on
// stderr when it said one. parent can end it sooner than zmina's own deadline.
func farJSON(parent context.Context, addr mesh.Addr, words []string, v any) error {
	ctx, cancel := context.WithTimeout(parent, remoteLookup)
	defer cancel()

	c, err := mesh.OwnerCommand(ctx, addr, false, words...)
	if err != nil {
		return err
	}

	var errb bytes.Buffer
	c.Stderr = &errb

	out, err := c.Output()
	if err != nil {
		if lines := strings.Split(strings.TrimSpace(dropOldNameNotices(errb.String())), "\n"); lines[len(lines)-1] != "" {
			last := lines[len(lines)-1]
			if strings.Contains(last, "unknown flag") || strings.Contains(last, "unknown command") {
				last += " (a zmina there older than this one?)"
			}

			return fmt.Errorf("zmina %s: %s", strings.Join(words, " "), last)
		}

		return fmt.Errorf("zmina %s: %w", strings.Join(words, " "), err)
	}

	if err := json.Unmarshal(out, v); err != nil {
		return fmt.Errorf("zmina %s: its output does not read: %w", strings.Join(words, " "), err)
	}

	return nil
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
func (a *app) printRecentShared(o orgAt) {
	revs, notes, err := o.spaceLog()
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

// spaceLog is the space's log, oldest first, this node's copy's when a member crew is read here, else the first far
// place's that answers; notes name the places asked that did not.
func (o orgAt) spaceLog() ([]space.Revision, []string, error) {
	if slices.ContainsFunc(o.places, func(p orgops.Place) bool { return p.File != "" }) {
		revs, err := space.Open(cli.OrgStore().Dir, o.name).Log()

		return revs, nil, err
	}

	var notes []string

	for i, label := range o.labels() {
		var revs []space.Revision

		err := o.places[i].Err
		if err == nil {
			var ask func(any, ...string) error
			if ask, err = farAsk(o.me, o.places[i]); err == nil {
				// The old word, which a far zmina from before org space knows too.
				err = ask(&revs, "space", "log", "--limit", "0", "--json")
			}
		}

		if err == nil {
			slices.Reverse(revs)

			return revs, notes, nil
		}

		notes = append(notes, label+" not read: "+txt.Clip(cli.PrintableLine(err.Error()), 200))
	}

	return nil, nil, errors.New(cmp.Or(strings.Join(notes, "; "), "no member crew to read it from"))
}

// orgAt is organization name as this node reads it: its declaration (nil for a lone crew, an organization of one), its
// member crews' places, where each is read, and this node (nil when this machine is no node).
type orgAt struct {
	name   string
	decl   *org.Declaration
	places []orgops.Place
	me     *mesh.Node
}

func openOrg(name string) (orgAt, error) {
	n := cli.NameIndex{}
	paths := n.Read()

	members, ok := n.OrgMembers()[name]
	if !ok {
		return orgAt{}, fmt.Errorf("no organization or crew %s on this node (zmina org show)", name)
	}

	o := orgAt{name: name}
	if i := slices.IndexFunc(n.Orgs, func(d org.Declaration) bool { return d.Name == name }); i >= 0 {
		o.decl = &n.Orgs[i]
	}

	o.me, _ = mesh.Open(cli.MeshDir())

	here := "here"
	if o.me != nil {
		here = o.me.Name
	}

	o.places = orgops.Places(o.decl, members, paths, here)

	return o, nil
}

// labels name each place in a line under a table: the crew's short, and the node when the crew has several places.
func (o orgAt) labels() []string {
	rows := map[string]int{}

	for _, p := range o.places {
		rows[p.Crew]++
	}

	out := make([]string, len(o.places))

	for i, p := range o.places {
		out[i] = cli.ShortOf(o.name, p.Crew)
		if rows[p.Crew] > 1 {
			out[i] += " on " + p.Node
		}
	}

	return out
}
