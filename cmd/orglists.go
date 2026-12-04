package cmd

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/space"
	"github.com/iamnikolie/zmina/internal/task"
)

// The organization's lists, what zmina <org> tasks|asks|files prints: one table of the rows of every member crew, its
// short first, each crew read where the overview reads it. A crew not read is a line under the table, never its end.

func (a *app) orgListCommands() []*cobra.Command {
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

func (a *app) orgTasks(name string) error {
	o, err := openOrg(name)
	if err != nil {
		return err
	}

	got := atPlaces(o.places, func(p orgPlace) (g placeRows) {
		var tasks []task.Task

		switch {
		case p.err != nil:
			g.err = p.err
		case p.file != "":
			sub := *a
			sub.crew, sub.config = p.file, ""
			g.err = sub.readState(func(s *shift.Shift) error {
				all, problems, err := taskStore(s.Crew).Scan()
				tasks, g.partial = all, problems

				return err
			})
		default:
			var ask func(any, ...string) error
			if ask, g.err = farAsk(o.me, p); g.err == nil {
				g.err = ask(&tasks, "task", "ls", "--json")
			}
		}

		for _, t := range tasks {
			if t.State.Active() {
				g.rows = append(g.rows, []string{t.ID, dash(t.Role), t.Status(), age(time.Since(t.Created)), clip(t.Headline(), 70)})
			}
		}

		return g
	})

	return a.orgRows(o, "ID\tROLE\tSTATE\tAGE\tWORK", "no active tasks", got)
}

// orgAsks lists the asks the overview counts.
func (a *app) orgAsks(name string) error {
	o, err := openOrg(name)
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

			got[i].rows = append(got[i].rows, []string{it.ID, kind, age(time.Since(it.Created)), dash(it.Role), clip(cmp.Or(it.Title, it.Text), 100)})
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
func (a *app) orgRows(o orgAt, head, none string, got []placeRows) error {
	var rows [][]string

	var notes []string

	for i, label := range o.labels() {
		p, g := o.places[i], got[i]

		switch {
		case g.err != nil:
			notes = append(notes, label+" not read: "+clip(printableLine(g.err.Error()), 200))
		case len(g.partial) > 0:
			notes = append(notes, label+" not all read: "+clip(printableLine(strings.Join(g.partial, "; ")), 200))
		}

		for _, r := range g.rows {
			rows = append(rows, append([]string{shortOf(o.name, p.crew), p.node}, r...))
		}
	}

	return a.printOrgRows("CREW\tNODE\t"+head, none, rows, notes)
}

// printOrgRows prints rows under head, or none when there is none, each cell one printable line (a far crew's text is
// data, never let reach the terminal); then the notes.
func (a *app) printOrgRows(head, none string, rows [][]string, notes []string) error {
	if len(rows) == 0 {
		notes = append([]string{none}, notes...)
	}

	w := tabwriter.NewWriter(a.out, 0, 0, 2, ' ', 0)
	for i, r := range rows {
		if i == 0 {
			fmt.Fprintln(w, head)
		}

		for j := range r {
			r[j] = printableLine(r[j])
		}

		fmt.Fprintln(w, strings.Join(r, "\t"))
	}

	if err := w.Flush(); err != nil {
		return err
	}

	for _, n := range notes {
		fmt.Fprintln(a.out, n)
	}

	return nil
}

// orgFiles lists the shared space's files as its log has them, newest first, with the crew and role that changed each
// last. Every node of a member crew keeps a full copy and reads its own; a node with none asks the first member crew on
// another node that answers for the log there.
func (a *app) orgFiles(name string) error {
	o, err := openOrg(name)
	if err != nil {
		return err
	} else if o.decl == nil {
		return fmt.Errorf("crew %s is in no organization: it has no shared space", name)
	}

	revs, notes, err := o.spaceLog()
	if err != nil {
		return a.printOrgRows("", "shared files not read: "+clip(printableLine(err.Error()), 300), nil, nil)
	}

	live := liveFiles(revs)

	var rows [][]string

	for _, p := range slices.SortedFunc(maps.Keys(live), func(x, y string) int {
		return cmp.Or(live[y].At.Compare(live[x].At), strings.Compare(x, y))
	}) {
		rows = append(rows, []string{shortOf(name, live[p].Crew), age(time.Since(live[p].At)), dash(live[p].Role), p})
	}

	return a.printOrgRows("CREW\tAGE\tROLE\tFILE", "no shared files yet", rows, notes)
}

// liveFiles replays revs, oldest first, to the files the space holds after them, each with the revision that changed it
// last.
func liveFiles(revs []space.Revision) map[string]space.Revision {
	live := map[string]space.Revision{}

	for _, r := range revs {
		for _, it := range r.Items {
			switch it.Action {
			case "mv":
				delete(live, it.From)
				live[it.Path] = r
			case "put":
				live[it.Path] = r
			case "rm":
				delete(live, it.Path)
			}
		}
	}

	return live
}

// spaceLog is the space's log, oldest first, this node's copy's when a member crew is read here, else the first far
// place's that answers; notes name the places asked that did not.
func (o orgAt) spaceLog() ([]space.Revision, []string, error) {
	if slices.ContainsFunc(o.places, func(p orgPlace) bool { return p.file != "" }) {
		revs, err := space.Open(orgStore().Dir, o.name).Log()

		return revs, nil, err
	}

	var notes []string

	for i, label := range o.labels() {
		var revs []space.Revision

		err := o.places[i].err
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

		notes = append(notes, label+" not read: "+clip(printableLine(err.Error()), 200))
	}

	return nil, nil, errors.New(cmp.Or(strings.Join(notes, "; "), "no member crew to read it from"))
}
