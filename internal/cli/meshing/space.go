package meshing

import (
	"fmt"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/space"
	"github.com/spf13/cobra"
)

func (a *area) spaceCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "space",
		Short: "The organization's shared space: publish a file to it (put, rm, mv), bring the copy up to home (refresh), see its history (log) and how it stands (status), export the crew's task cards (export)",
	}

	c.AddCommand(a.spacePutCommand(), a.spaceRmCommand(), a.spaceMvCommand(), a.spaceStatusCommand(), a.spaceRefreshCommand(),
		a.spaceLogCommand(), a.spaceExportCommand())

	return c
}

// spaceHere is the shared space this command's crew is in, as this node sees it: the crew, its organization's
// declaration and whether the crew stands in it here (open nil).
type spaceHere struct {
	me   *mesh.Node
	crew *crew.Crew
	key  string
	decl org.Declaration
	sp   space.Org
	open error
}

// budget is the space's budget: the declaration's space_max, else the default.
func (h spaceHere) budget() int64 {
	if h.decl.SpaceMax > 0 {
		return h.decl.SpaceMax
	}

	return space.DefaultBudget
}

// spaceAt reads the crew, the node and the organization the crew's file names; a crew in no organization has no
// space, which is an error. Whether the crew stands in it is open's to say.
func (a *area) spaceAt() (spaceHere, error) {
	cr, err := a.LoadCrew()
	if err != nil {
		return spaceHere{}, err
	}

	h := spaceHere{crew: cr, key: cli.CrewKeyAt(cr.Path)}

	if cr.Org == "" {
		return spaceHere{}, fmt.Errorf("crew %s's file says no org:, so it is in no organization and has no shared space", h.key)
	}

	if h.me, err = localnode.Open(); err != nil {
		return spaceHere{}, err
	}

	h.sp = space.Open(localnode.OrgStore().Dir, cr.Org)
	h.decl, h.open = localnode.OrgStore().Standing(h.me.Owner, h.key, h.me.Name, cr.Org)

	return h, nil
}

// publish journals op for the crew's space, after every check this node can make, and says what waits.
func (a *area) publish(build func(h spaceHere) (space.Operation, map[string][]byte, error)) error {
	h, err := a.spaceAt()
	if err != nil {
		return err
	}

	if h.open != nil {
		return fmt.Errorf("nothing is published: %w", h.open)
	}

	op, blobs, err := build(h)
	if err != nil {
		return err
	}

	op.V, op.OpID, op.Org = space.Version, space.NewOpID(), h.sp.Name

	pub, err := h.sp.Publish(space.Author{Crew: h.key, Node: h.me.Name, Role: cli.By()}, op, blobs, h.budget())
	if err != nil {
		return err
	}

	fmt.Fprintf(a.Out, "queued %s: %s; waits for %s (the beat hands it over within a minute; zmina org space refresh does now)\n",
		pub.Entry.Op.OpID, pub.Entry.Op.Describe(), h.decl.Home)

	a.spaceNotice(h, pub.After)

	return nil
}

// spaceNotice tells the crew's dispatcher, once, that the space passed space.NoticePercent of its budget. A notice that
// did not go leaves no mark, and the next publication tries again.
func (a *area) spaceNotice(h spaceHere, u space.Usage) {
	budget := h.budget()

	pct := u.Percent(budget)
	if pct < space.NoticePercent || h.sp.Noticed() {
		return
	}

	text := fmt.Sprintf("shared space %s is %d%% full (%s of %s usable): at 100%% publication is refused and lines naming a file "+
		"this node does not keep yet wait; history and the files kept for lines are never pruned, so the owner raises space_max "+
		"(zmina org set %s --space-max <size>)", h.sp.Name, pct, space.FormatSize(u.Total()),
		space.FormatSize(space.Usable(budget)), h.sp.Name)

	marked, err := h.sp.Notice(text)
	if err != nil || !marked {
		return
	}

	err = a.WithState(func(s *shift.Shift) error {
		if _, err := s.Note("space", text, false); err != nil {
			return err
		}

		s.Deliver()

		return nil
	})
	if err != nil {
		_ = h.sp.Unnotice()

		fmt.Fprintf(a.Err, "zmina: warning: the dispatcher was not told the space is %d%% full: %v\n", pct, err)

		return
	}

	fmt.Fprintf(a.Out, "the space is %d%% full: the dispatcher is told\n", pct)
}

func (a *area) spacePutCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "put <file> <shelf-path>",
		Short: "Publish a file to the shared space at <crew>/... or common/... (a regular file, 20 MiB at most, no archive, no secret)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.publish(func(h spaceHere) (space.Operation, map[string][]byte, error) {
				dst := args[1]
				if err := space.CheckPath(dst); err != nil {
					return space.Operation{}, nil, err
				}

				if err := space.CheckWrite(h.key, dst); err != nil {
					return space.Operation{}, nil, err
				}

				if err := notSeat(dst); err != nil {
					return space.Operation{}, nil, err
				}

				data, err := space.ReadSource(crew.ExpandHome(args[0]))
				if err != nil {
					return space.Operation{}, nil, err
				}

				sum := space.Sum(data)

				return space.Operation{Items: []space.Item{{Action: space.ActionPut, Path: dst, SHA256: sum, Size: int64(len(data))}}},
					map[string][]byte{sum: data}, nil
			})
		},
	}
}

func (a *area) spaceRmCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "rm <shelf-path>",
		Short: "Take a file out of the shared space (its history stays)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.publish(func(h spaceHere) (space.Operation, map[string][]byte, error) {
				if err := notSeat(args[0]); err != nil {
					return space.Operation{}, nil, err
				}

				return space.Operation{Items: []space.Item{{Action: space.ActionRm, Path: args[0]}}}, nil, nil
			})
		},
	}
}

func (a *area) spaceMvCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "mv <from> <to>",
		Short: "Move a file of the shared space to another path the crew may write",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.publish(func(h spaceHere) (space.Operation, map[string][]byte, error) {
				for _, p := range args {
					if err := notSeat(p); err != nil {
						return space.Operation{}, nil, err
					}
				}

				return space.Operation{Items: []space.Item{{Action: space.ActionMv, From: args[0], Path: args[1]}}}, nil, nil
			})
		},
	}
}

// notSeat refuses a role's own publication under a crew's seats/: each role's seat folder there is written by its sync alone,
// which reads what landed by what it published; a hand's put, rm or mv there would be taken for the other node's change. Home
// cannot tell the two apart (both are the crew's), so this is the client's guard against a slip, not a right.
func notSeat(p string) error {
	if !space.SeatPath(p) {
		return nil
	}

	return &space.PathError{Path: p, Why: fmt.Sprintf("%s/%s/ holds the crew's seat folders, each published by its role's folder sync "+
		"(zmina seat folder status), never by hand: write the file in the role's folder", space.Shelf(p), space.Seats)}
}

// spaceStatus is the shared space as zmina space status --json gives it.
type spaceStatus struct {
	Org  string `json:"org"`
	Home string `json:"home,omitempty"`
	Node string `json:"node"`
	Crew string `json:"crew"`
	Open bool   `json:"open"`
	// Why is why the crew does not stand in the organization here: nothing is published until it does.
	Why string `json:"why,omitempty"`
	// Rev is what the copy was last refreshed to, empty for a copy never refreshed; Refreshed is when.
	Rev       string    `json:"rev,omitempty"`
	Refreshed time.Time `json:"refreshed,omitzero"`
	// Tried is when this node last tried a refresh, TryErr what stopped it (none when it went through).
	Tried  time.Time `json:"tried,omitzero"`
	TryErr string    `json:"try_err,omitempty"`
	// Waiting says what the publications that wait are waiting for: "waiting for <home>".
	Waiting  string       `json:"waiting,omitempty"`
	Pending  []spaceEntry `json:"pending"`
	Rejected []spaceEntry `json:"rejected"`
	Usage    space.Usage  `json:"usage"`
	Budget   int64        `json:"budget"`
	Usable   int64        `json:"usable"`
	Percent  int          `json:"percent"`
	Noticed  bool         `json:"noticed,omitempty"`
	// Over says what a space past its usable part on this node does, when it is.
	Over string `json:"over,omitempty"`
	// Wanted are the files lines name that this node does not keep yet, and why each still waits.
	Wanted   []space.Wanted `json:"wanted,omitempty"`
	Problems []string       `json:"problems,omitempty"`
}

type spaceEntry struct {
	OpID    string    `json:"op_id"`
	What    string    `json:"what"`
	Crew    string    `json:"crew"`
	Role    string    `json:"role"`
	Created time.Time `json:"created"`
	Size    int64     `json:"size"`
	Reason  string    `json:"reason,omitempty"`
}

func (a *area) spaceStatusCommand() *cobra.Command {
	var asJSON bool

	c := &cobra.Command{
		Use:   "status [--json]",
		Short: "How the crew's shared space stands on this node: open or why not, the copy's revision, publications waiting and refused, the budget",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			h, err := a.spaceAt()
			if err != nil {
				return err
			}

			st := spaceStatusOf(h)

			if asJSON {
				return a.PrintJSON(st)
			}

			a.printSpaceStatus(st)

			return nil
		},
	}

	c.Flags().BoolVar(&asJSON, "json", false, "print as JSON")

	return c
}

func spaceStatusOf(h spaceHere) spaceStatus {
	st := spaceStatus{Org: h.sp.Name, Home: h.decl.Home, Node: h.me.Name, Crew: h.key, Open: h.open == nil, Pending: []spaceEntry{},
		Rejected: []spaceEntry{}, Budget: h.budget(), Usable: space.Usable(h.budget()), Noticed: h.sp.Noticed()}

	if h.open != nil {
		st.Why = h.open.Error()
	}

	problem := func(err error) { st.Problems = append(st.Problems, err.Error()) }

	if head, err := h.sp.Head(); err != nil {
		problem(err)
	} else {
		st.Rev, st.Refreshed = head.Rev, head.At
	}

	st.Tried, st.TryErr = h.sp.LastRefresh()

	j := h.sp.Journal()

	pending, err := j.List()
	if err != nil {
		problem(err)
	}

	rejected, err := j.Rejected()
	if err != nil {
		problem(err)
	}

	for _, e := range pending {
		st.Pending = append(st.Pending, spaceEntryOf(e))
	}

	for _, e := range rejected {
		st.Rejected = append(st.Rejected, spaceEntryOf(e))
	}

	if len(st.Pending) > 0 {
		home := st.Home
		if home == "" {
			home = "a home (this node holds no declaration naming one)"
		}

		st.Waiting = "waiting for " + home
	}

	if u, err := h.sp.Usage(); err != nil {
		problem(err)
	} else {
		st.Usage, st.Percent = u, u.Percent(st.Budget)

		if u.Total() > st.Usable {
			st.Over = spaceOver
		}
	}

	if st.Wanted, err = h.sp.Wanted(); err != nil {
		problem(err)
	}

	return st
}

// spaceOver is what a space past its usable part on this node does.
const spaceOver = "over its usable part here: a refresh still brings the copy to home's head (counted, never refused), and until " +
	"there is room this node publishes nothing and keeps no new file a line names (those lines wait); the files kept " +
	"here and history are never pruned, so the owner raises space_max"

func spaceEntryOf(e space.Entry) spaceEntry {
	return spaceEntry{OpID: e.Op.OpID, What: e.Op.Describe(), Crew: e.Meta.Crew, Role: e.Meta.Role, Created: e.Meta.Created, Size: e.Size,
		Reason: e.Rejected}
}

func (a *area) printSpaceStatus(st spaceStatus) {
	where := "home " + st.Home
	if st.Home == "" {
		where = "no home known"
	}

	open := "open"
	if !st.Open {
		open = "not open: " + st.Why
	}

	fmt.Fprintf(a.Out, "space %s · %s · this node %s · crew %s: %s\n", st.Org, where, st.Node, st.Crew, open)

	if st.Rev == "" {
		fmt.Fprintln(a.Out, "copy: none yet (a refresh from home writes it: zmina org space refresh)")
	} else {
		fmt.Fprintf(a.Out, "copy: rev %s, refreshed %s\n", shortID(st.Rev), st.Refreshed.Local().Format("2006-01-02 15:04"))
	}

	if !st.Tried.IsZero() {
		line := "last refresh: " + st.Tried.Local().Format("2006-01-02 15:04:05")
		if st.TryErr != "" {
			line += ", stopped: " + mesh.Plain(st.TryErr)
		}

		fmt.Fprintln(a.Out, line)
	}

	if len(st.Pending) == 0 {
		fmt.Fprintln(a.Out, "pending: none")
	} else {
		fmt.Fprintf(a.Out, "pending: %d, %s\n", len(st.Pending), st.Waiting)
	}

	for _, e := range st.Pending {
		fmt.Fprintf(a.Out, "  %s  %s · %s of %s · %s\n", shortID(e.OpID), e.What, e.Role, e.Crew, e.Created.Local().Format("2006-01-02 15:04"))
	}

	if len(st.Rejected) > 0 {
		fmt.Fprintf(a.Out, "rejected: %d (the author's own files are untouched)\n", len(st.Rejected))

		for _, e := range st.Rejected {
			fmt.Fprintf(a.Out, "  %s  %s · %s of %s: %s\n", shortID(e.OpID), e.What, e.Role, e.Crew, e.Reason)
		}
	}

	u := st.Usage

	shared := ""
	if u.Shared > 0 {
		shared = fmt.Sprintf(" (%s of it the same files as the copy's, counted in live too)", space.FormatSize(u.Shared))
	}

	fmt.Fprintf(a.Out, "use: %s of %s usable, %d%% (budget %s, %d%% kept for metadata) · live %s, history %s, journal %s, staging %s, pinned %s%s\n",
		space.FormatSize(u.Total()), space.FormatSize(st.Usable), st.Percent, space.FormatSize(st.Budget), space.ReservePercent,
		space.FormatSize(u.Live), space.FormatSize(u.History), space.FormatSize(u.Journal), space.FormatSize(u.Staging), space.FormatSize(u.Pinned),
		shared)

	if st.Over != "" {
		fmt.Fprintln(a.Out, "over:", st.Over)
	}

	if len(st.Wanted) > 0 {
		fmt.Fprintf(a.Out, "files lines name, not kept here yet: %d\n", len(st.Wanted))

		for _, w := range st.Wanted {
			line := "  " + w.Ref
			if w.Why != "" {
				line += ": " + w.Why
			}

			fmt.Fprintln(a.Out, line)
		}
	}

	if st.Noticed {
		fmt.Fprintf(a.Out, "the dispatcher was told the space passed %d%%\n", space.NoticePercent)
	}

	for _, p := range st.Problems {
		fmt.Fprintln(a.Out, "problem:", p)
	}
}

// shortID is the first 12 characters of an id or a revision.
func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}

	return id
}
