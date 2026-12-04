package cmd

import (
	"bytes"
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
		Short: "An organization at a glance, what zmina <org> shows: each crew, its node, its roles up and open asks, " +
			"a crew on another node asked over the mesh; the newest shared files with their age",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error { return a.orgOverview(args[0]) },
	}
}

// glance is how one member crew stands: the node it was read on, its roles up and its open asks; err says why it was
// not read, and the rest is then empty. partial is why its list of asks is not all there, so asks may be short.
type glance struct {
	node    string
	up      []string
	asks    int
	partial []string
	err     error
}

// orgOverview prints the organization name names: a crew in none is an organization of one. A crew that does not
// answer is a row saying why, never the end of the page.
func (a *app) orgOverview(name string) error {
	n := names{}
	paths := n.read()

	members, ok := n.orgs()[name]
	if !ok {
		return fmt.Errorf("no organization or crew %s on this node (zmina org show)", name)
	}

	var decl *org.Declaration
	if i := slices.IndexFunc(n.Orgs, func(d org.Declaration) bool { return d.Name == name }); i >= 0 {
		decl = &n.Orgs[i]
		fmt.Fprintf(a.out, "organization %s · rev %d · home %s\n", name, decl.Rev, decl.Home)
	} else {
		fmt.Fprintf(a.out, "crew %s, in no organization\n", name)
	}

	me, _ := mesh.Open(meshDir())

	w := tabwriter.NewWriter(a.out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "CREW\tNODE\tUP\tASKS")

	var unread []string

	for _, c := range members {
		var nodes []string
		if decl != nil {
			nodes = decl.Crews[c].Nodes
		}

		g := a.glanceAt(c, paths[c], nodes, me)
		if g.err != nil {
			fmt.Fprintf(w, "%s\t%s\tnot read\t-\n", shortOf(name, c), g.node)
			unread = append(unread, fmt.Sprintf("%s not read: %s", shortOf(name, c), clip(printableLine(g.err.Error()), 200)))

			continue
		}

		up := fmt.Sprint(len(g.up))
		if len(g.up) > 0 {
			up += ": " + clip(printableLine(strings.Join(g.up, ", ")), 60)
		}

		asks := fmt.Sprint(g.asks)
		if len(g.partial) > 0 {
			asks += "+?"
			unread = append(unread, fmt.Sprintf("%s asks not all read: %s", shortOf(name, c),
				clip(printableLine(strings.Join(g.partial, "; ")), 200)))
		}

		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", shortOf(name, c), g.node, up, asks)
	}

	if err := w.Flush(); err != nil {
		return err
	}

	for _, u := range unread {
		fmt.Fprintln(a.out, u)
	}

	if decl != nil {
		a.printRecentShared(space.Open(orgStore().Dir, name))
	}

	return nil
}

// glanceAt reads crew c: from its file here when the declaration binds it to this node (or there is none), else from
// the first other node it is bound to, over the owner's command line to that node, the one zmina ls <node>/<crew> takes.
// What that node answers is data, printed and never run.
func (a *app) glanceAt(c string, files, nodes []string, me *mesh.Node) glance {
	here := "here"
	if me != nil {
		here = me.Name
	}

	if len(files) == 1 && (len(nodes) == 0 || slices.Contains(nodes, here)) {
		sub := *a
		sub.crew, sub.config = files[0], ""

		g := glance{node: here}
		g.err = sub.readState(func(s *shift.Shift) error {
			views := s.Views()
			items, problems := todo(s.Crew, s.Now(), views)

			g.up, g.partial = rolesUp(views), problems
			g.asks = openAsks(items)

			return nil
		})

		return g
	}

	i := slices.IndexFunc(nodes, func(n string) bool { return n != here })

	switch {
	case len(files) > 1 && i < 0:
		return glance{node: here, err: fmt.Errorf("two crews are named %s here, %s", c, strings.Join(files, " and "))}
	case i < 0 || me == nil:
		return glance{node: here, err: errors.New("its file is not on this node and no other node is bound to it")}
	}

	g := glance{node: nodes[i]}

	addr, err := peerAddr(me, g.node)
	if err != nil {
		g.err = err

		return g
	}

	sel, err := farCrew(addr, mesh.Address{Node: g.node, Crew: c})
	if err != nil {
		g.err = err

		return g
	}

	var views []shift.View
	if g.err = farJSON(addr, append(slices.Clone(sel), "ls", "--json"), &views); g.err != nil {
		return g
	}

	// Complete is false when the far side did not read every ask; a zmina from before it says nothing of it.
	var list struct {
		Items    []todoItem `json:"items"`
		Complete *bool      `json:"complete"`
		Problems []string   `json:"problems"`
	}
	if g.err = farJSON(addr, append(slices.Clone(sel), "todo", "ls", "--json"), &list); g.err != nil {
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
		if lines := strings.Split(strings.TrimSpace(errb.String()), "\n"); lines[len(lines)-1] != "" {
			return fmt.Errorf("zmina %s: %s", strings.Join(words, " "), lines[len(lines)-1])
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

// openAsks counts the asks that wait on the owner: decisions and checks, not what a role decided or a task waiting.
func openAsks(items []todoItem) int {
	n := 0

	for _, it := range items {
		if it.Kind == string(asks.Decision) || it.Kind == string(asks.Check) {
			n++
		}
	}

	return n
}

// printRecentShared names the newest files of the space's copy on this node, newest first, with how long ago they
// changed and who changed them: from the log of revisions the copy holds, so "recent" is by age, never by what anyone
// saw.
func (a *app) printRecentShared(sp space.Org) {
	files, err := sp.Files()
	if err != nil {
		fmt.Fprintf(a.out, "shared files: %s\n", err)

		return
	}

	revs, err := sp.Log()
	if err != nil {
		fmt.Fprintf(a.out, "shared files: %s\n", err)

		return
	}

	w := tabwriter.NewWriter(a.out, 0, 0, 2, ' ', 0)
	seen := map[string]bool{}

	for i := len(revs) - 1; i >= 0 && len(seen) < recentShared; i-- {
		for _, it := range revs[i].Items {
			if _, kept := files[it.Path]; !kept || seen[it.Path] || len(seen) == recentShared {
				continue
			}

			if len(seen) == 0 {
				fmt.Fprintln(a.out, "shared files, newest first:")
			}

			seen[it.Path] = true
			fmt.Fprintf(w, "  %s\t%s\t%s/%s\n", age(time.Since(revs[i].At)), printableLine(it.Path), revs[i].Crew, revs[i].Role)
		}
	}

	if len(seen) == 0 {
		fmt.Fprintln(a.out, "no shared files yet")
	}

	_ = w.Flush()
}
