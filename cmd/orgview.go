package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/space"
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

// orgPlace is one member crew on one node, where the organization's pages read it: file is its crew file when the node
// is this one; err says why it cannot be read at all. The overview reads each place; the organization's lists build on
// the same places.
type orgPlace struct {
	crew, node, file string
	err              error
}

// orgPlaces are the places of members: a crew on each node the declaration binds it to, in its order, else (a crew bound
// to no node, a lone crew) here. A crew is read here only from its one file on this node.
func orgPlaces(decl *org.Declaration, members []string, paths map[string][]string, here string) []orgPlace {
	var out []orgPlace

	for _, c := range members {
		var nodes []string
		if decl != nil {
			nodes = decl.Crews[c].Nodes
		}

		if len(nodes) == 0 {
			nodes = []string{here}
		}

		for _, n := range nodes {
			p := orgPlace{crew: c, node: n}

			switch files := paths[c]; {
			case n != here:
			case len(files) == 1:
				p.file = files[0]
			case len(files) > 1:
				p.err = fmt.Errorf("two crews are named %s here, %s", c, strings.Join(files, " and "))
			default:
				p.err = errors.New("its crew file is not on this node")
			}

			out = append(out, p)
		}
	}

	return out
}

// farPlace is how to ask the zmina of p's node about p's crew: its address and the words that pick the crew there, over
// the owner's command line to that node, the one zmina ls <node>/<crew> takes. me is nil when this machine is no node.
func farPlace(me *mesh.Node, p orgPlace) (mesh.Addr, []string, error) {
	if me == nil {
		return mesh.Addr{}, nil, fmt.Errorf("%s: this machine is no node of the mesh, so no other node is asked", p.node)
	}

	addr, err := peerAddr(me, p.node)
	if err != nil {
		return mesh.Addr{}, nil, err
	}

	sel, err := farCrew(addr, mesh.Address{Node: p.node, Crew: p.crew})

	return addr, sel, err
}

// farAsk is how to ask p's node about p's crew: ask runs words in that crew there and reads its answer as JSON into v,
// data, printed and never run; its error names the node.
func farAsk(me *mesh.Node, p orgPlace) (ask func(v any, words ...string) error, err error) {
	addr, sel, err := farPlace(me, p)
	if err != nil {
		return nil, err
	}

	return func(v any, words ...string) error {
		if err := farJSON(addr, append(slices.Clone(sel), words...), v); err != nil {
			return fmt.Errorf("%s: %w", p.node, err)
		}

		return nil
	}, nil
}

// atPlaces reads every place with read, a result each in the same order: the places here (and those not to be read at
// all) one after another, the far ones at once, so nodes that do not answer cost one wait, not one each.
func atPlaces[T any](places []orgPlace, read func(orgPlace) T) []T {
	out := make([]T, len(places))

	var wg sync.WaitGroup

	for i, p := range places {
		if p.err != nil || p.file != "" {
			out[i] = read(p)

			continue
		}

		wg.Go(func() { out[i] = read(p) })
	}

	wg.Wait()

	return out
}

// orgAt is organization name as this node reads it: its declaration (nil for a lone crew, an organization of one), its
// member crews' places, where each is read, and this node (nil when this machine is no node).
type orgAt struct {
	name   string
	decl   *org.Declaration
	places []orgPlace
	me     *mesh.Node
}

func openOrg(name string) (orgAt, error) {
	n := names{}
	paths := n.read()

	members, ok := n.orgs()[name]
	if !ok {
		return orgAt{}, fmt.Errorf("no organization or crew %s on this node (zmina org show)", name)
	}

	o := orgAt{name: name}
	if i := slices.IndexFunc(n.Orgs, func(d org.Declaration) bool { return d.Name == name }); i >= 0 {
		o.decl = &n.Orgs[i]
	}

	o.me, _ = mesh.Open(meshDir())

	here := "here"
	if o.me != nil {
		here = o.me.Name
	}

	o.places = orgPlaces(o.decl, members, paths, here)

	return o, nil
}

// labels name each place in a line under a table: the crew's short, and the node when the crew has several places.
func (o orgAt) labels() []string {
	rows := map[string]int{}

	for _, p := range o.places {
		rows[p.crew]++
	}

	out := make([]string, len(o.places))

	for i, p := range o.places {
		out[i] = shortOf(o.name, p.crew)
		if rows[p.crew] > 1 {
			out[i] += " on " + p.node
		}
	}

	return out
}

// glance is how one member crew stands on one node: its roles up and its open asks; err says why it was not read, and
// the rest is then empty. partial is why its list of asks is not all there, so asks may be short.
type glance struct {
	up      []string
	asks    []todoItem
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
		fmt.Fprintf(a.out, "organization %s · rev %d · home %s\n", name, decl.Rev, decl.Home)
	} else {
		fmt.Fprintf(a.out, "crew %s, in no organization\n", name)
	}

	glances, labels := a.glances(o), o.labels()

	w := tabwriter.NewWriter(a.out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "CREW\tNODE\tUP\tASKS")

	var unread []string

	for i, p := range o.places {
		g, short, label := glances[i], shortOf(name, p.crew), labels[i]

		if g.err != nil {
			fmt.Fprintf(w, "%s\t%s\tnot read\t-\n", short, p.node)
			unread = append(unread, fmt.Sprintf("%s not read: %s", label, clip(printableLine(g.err.Error()), 200)))

			continue
		}

		up := fmt.Sprint(len(g.up))
		if len(g.up) > 0 {
			up += ": " + clip(printableLine(strings.Join(g.up, ", ")), 60)
		}

		asks := fmt.Sprint(len(g.asks))
		if len(g.partial) > 0 {
			asks += "+?"
			unread = append(unread, fmt.Sprintf("%s asks not all read: %s", label,
				clip(printableLine(strings.Join(g.partial, "; ")), 200)))
		}

		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", short, p.node, up, asks)
	}

	if err := w.Flush(); err != nil {
		return err
	}

	for _, u := range unread {
		fmt.Fprintln(a.out, u)
	}

	if o.decl != nil {
		a.printRecentShared(o)
	}

	return nil
}

// glances reads every place, a glance each in the same order: the ones here one after another, the far ones at once, so
// nodes that do not answer cost one wait, not one each.
func (a *app) glances(o orgAt) []glance {
	return atPlaces(o.places, func(p orgPlace) glance {
		switch {
		case p.err != nil:
			return glance{err: p.err}
		case p.file != "":
			return a.glanceHere(p.file)
		}

		return glanceFar(o.me, p)
	})
}

// glanceHere reads the crew of file on this node.
func (a *app) glanceHere(file string) glance {
	sub := *a
	sub.crew, sub.config = file, ""

	var g glance

	g.err = sub.readState(func(s *shift.Shift) error {
		views := s.Views()
		items, problems := todo(s.Crew, s.Now(), views)

		g.up, g.partial = rolesUp(views), problems
		g.asks = openAsks(items)

		return nil
	})

	return g
}

// glanceFar asks p's node for its ls --json and todo ls --json. What that node answers is data, printed and never run.
func glanceFar(me *mesh.Node, p orgPlace) glance {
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
		Items    []todoItem `json:"items"`
		Complete *bool      `json:"complete"`
		Problems []string   `json:"problems"`
	}
	if g.err = ask(&list, "todo", "ls", "--json"); g.err != nil {
		return g
	}

	g.up, g.asks = rolesUp(views), openAsks(list.Items)
	if list.Complete != nil && !*list.Complete {
		g.partial = list.Problems
		if len(g.partial) == 0 {
			g.partial = []string{"its list says it is not complete"}
		}
	}

	return g
}

// farJSON runs the far zmina with words and reads its output as JSON into v; an error is the far side's last word on
// stderr when it said one.
func farJSON(addr mesh.Addr, words []string, v any) error {
	ctx, cancel := context.WithTimeout(context.Background(), remoteLookup)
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

// rolesUp are the roles of views that are up.
func rolesUp(views []shift.View) []string {
	var out []string

	for _, v := range views {
		if v.State == shift.PresenceUp {
			out = append(out, v.Role)
		}
	}

	return out
}

// openAsks are the asks that wait on the owner: decisions and checks, not what a role decided or a task waiting.
func openAsks(items []todoItem) []todoItem {
	var out []todoItem

	for _, it := range items {
		if it.Kind == string(asks.Decision) || it.Kind == string(asks.Check) {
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
		fmt.Fprintf(a.out, "shared files not read: %s\n", clip(printableLine(err.Error()), 300))

		return
	}

	files := liveFiles(revs)
	cards := map[string]int{}

	for p := range files {
		if space.Reserved(p) {
			cards[space.Shelf(p)]++
		}
	}

	w := tabwriter.NewWriter(a.out, 0, 0, 2, ' ', 0)
	seen, exports := map[string]bool{}, map[string]bool{}
	lines := 0

	for i := len(revs) - 1; i >= 0 && len(seen) < recentShared; i-- {
		for _, it := range revs[i].Items {
			name := printableLine(it.Path)

			if shelf := space.Shelf(it.Path); space.Reserved(it.Path) {
				if _, kept := files[it.Path]; !kept || exports[shelf] {
					continue
				}

				exports[shelf] = true
				name = fmt.Sprintf("%s/%s/, %d %s", printableLine(shelf), space.Tasks, cards[shelf],
					plural(cards[shelf], "task card", "task cards"))
			} else {
				if _, kept := files[it.Path]; !kept || seen[it.Path] || len(seen) == recentShared {
					continue
				}

				seen[it.Path] = true
			}

			if lines == 0 {
				fmt.Fprintln(a.out, "shared files, newest first:")
			}

			lines++
			fmt.Fprintf(w, "  %s\t%s\t%s/%s\n", age(time.Since(revs[i].At)), name, printableLine(revs[i].Crew),
				printableLine(revs[i].Role))
		}
	}

	if lines == 0 {
		fmt.Fprintln(a.out, "no shared files yet")
	}

	_ = w.Flush()

	for _, n := range notes {
		fmt.Fprintln(a.out, n)
	}
}
