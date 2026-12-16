package meshing

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
	"github.com/iamnikolie/zmina/internal/space"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/spf13/cobra"
)

// spaceRefreshTimeout bounds one refresh, by hand or on the beat: what it does not finish waits for the next.
const spaceRefreshTimeout = 60 * time.Second

// spaceHome is the home of the shared spaces whose declarations, as this node holds them, name this node their home: what the
// mesh serves under org_space. Each call reads the declaration again, so a caller is checked against the one held now.
type spaceHome struct{}

var _ mesh.SpaceHome = spaceHome{}

func (spaceHome) at(name string) (space.Home, org.Declaration, string, error) {
	me, err := localnode.Open()
	if err != nil {
		return space.Home{}, org.Declaration{}, "", err
	}

	d, err := localnode.OrgStore().Load(name, me.Owner)
	if err != nil {
		return space.Home{}, org.Declaration{}, "", err
	}

	return space.Open(localnode.OrgStore().Dir, name).Home(), d, me.Name, nil
}

func (s spaceHome) Publish(ctx context.Context, name string, c space.Caller, op []byte) (space.Outcome, error) {
	h, d, here, err := s.at(name)
	if err != nil {
		return space.Outcome{}, err
	}

	// Over the mesh content arrives by Stage only.
	return h.Publish(ctx, d, here, c, op, nil)
}

func (s spaceHome) Stage(_ context.Context, name string, c space.Caller, id, sum string, offset int64, data []byte) (int64, bool, error) {
	h, d, here, err := s.at(name)
	if err != nil {
		return 0, false, err
	}

	return h.Stage(d, here, c, id, sum, offset, data)
}

func (s spaceHome) Head(ctx context.Context, name string, c space.Caller, rev string) (space.HeadInfo, error) {
	h, d, here, err := s.at(name)
	if err != nil {
		return space.HeadInfo{}, err
	}

	return h.Head(ctx, d, here, c, rev)
}

func (s spaceHome) Log(ctx context.Context, name string, c space.Caller, since string) ([]space.Revision, bool, error) {
	h, d, here, err := s.at(name)
	if err != nil {
		return nil, false, err
	}

	return h.Log(ctx, d, here, c, since)
}

func (s spaceHome) Read(ctx context.Context, name string, c space.Caller, rev, sum string, offset int64, limit int) ([]byte, int64, error) {
	h, d, here, err := s.at(name)
	if err != nil {
		return nil, 0, err
	}

	return h.Read(ctx, d, here, c, rev, sum, offset, limit)
}

// spaceRemote is the space's home as this node reaches it: here when this node is home, else over a session with the home
// node. done ends the session.
func (a *area) spaceRemote(ctx context.Context, h spaceHere) (r space.Remote, done func(), err error) {
	if h.decl.Home == h.me.Name {
		// The declaration is read again for every call, as spaceHome does for a call over the mesh.
		decl := func() (org.Declaration, error) { return localnode.OrgStore().Load(h.sp.Name, h.me.Owner) }

		return space.Local{Home: h.sp.Home(), Decl: decl, Here: h.me.Name, Crew: h.key}, func() {}, nil
	}

	s, err := h.me.OpenSpace(ctx, a.MeshTransport(), h.decl.Home)
	if err != nil {
		return nil, nil, err
	}

	return mesh.SpaceRemote{S: s, Org: h.sp.Name, Crew: h.key}, func() { _ = s.Close() }, nil
}

// spaceRefresh is one refresh of the crew's space: what waits goes to home, and the copy comes from it. When and what stopped it
// is kept for space status and for the beat; a refresh that found another running keeps nothing.
func (a *area) spaceRefresh(ctx context.Context, h spaceHere) (space.Synced, error) {
	if h.open != nil {
		return space.Synced{}, fmt.Errorf("the crew does not stand in organization %s here: %w", h.sp.Name, h.open)
	}

	ctx, cancel := context.WithTimeout(ctx, spaceRefreshTimeout)
	defer cancel()

	r, done, err := a.spaceRemote(ctx, h)
	if err != nil {
		err = fmt.Errorf("home %s cannot be reached: %w", h.decl.Home, err)
		_ = h.sp.NoteRefresh(time.Now(), err)

		return space.Synced{}, err
	}

	defer done()

	s, err := h.sp.Sync(ctx, r)
	if errors.Is(err, space.ErrBusy) {
		return s, err
	}

	// What lines between crews of this node wait for: the files they name, as they were at the revisions named.
	if err == nil {
		if s.Pinned, err = h.sp.PinWanted(ctx, r, space.Budget(h.decl)); err != nil {
			err = fmt.Errorf("a file a line names, read at its revision: %w", err)
		}
	}

	note := err
	if note == nil {
		note = s.SendErr
	}

	_ = h.sp.NoteRefresh(time.Now(), note)

	// A refresh is counted, never refused, and what lines name is kept by it or at their delivery: the 80% notice goes
	// for those as for a publication.
	if u, uerr := h.sp.Usage(); uerr == nil {
		a.spaceNotice(h, u)
	}

	return s, err
}

// syncedLines is what a refresh did, a line each: what home decided of what was handed over, what waits (unless quiet), and
// the copy.
func syncedLines(h spaceHere, s space.Synced, quiet bool) []string {
	var out []string

	for _, o := range s.Landed {
		line := fmt.Sprintf("landed %s at rev %s", shortID(o.OpID), shortID(o.Rev))
		if o.Replayed {
			line += " (home had it already)"
		}

		out = append(out, line)

		for _, c := range o.Conflicts {
			out = append(out, "  "+mesh.Plain(c.Describe()))
		}
	}

	for _, o := range s.Refused {
		out = append(out, fmt.Sprintf("refused %s: %s (moved to pending/rejected; the author's file is untouched)", shortID(o.OpID), mesh.Plain(o.Reason)))
	}

	if s.Waiting > 0 && !quiet {
		out = append(out, fmt.Sprintf("%d still waiting for %s: %s", s.Waiting, h.decl.Home, mesh.Plain(s.SendErr.Error())))
	}

	if s.Pinned > 0 {
		out = append(out, fmt.Sprintf("%d files lines name read from home at their revisions", s.Pinned))
	}

	if s.Rev != s.Was || s.Fetched > 0 || s.Revisions > 0 {
		out = append(out, fmt.Sprintf("copy at rev %s (was %s): %d files read from home, %d new revisions", shortID(s.Rev), txt.OrNone(shortID(s.Was)),
			s.Fetched, s.Revisions))
	}

	return out
}

func (a *area) spaceRefreshCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "refresh",
		Short: "Hand the publications waiting on this node to the space's home and bring the copy up to home's head (the beat does it on its own)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			h, err := a.spaceAt()
			if err != nil {
				return err
			}

			s, err := a.spaceRefresh(cmd.Context(), h)

			for _, line := range syncedLines(h, s, false) {
				fmt.Fprintln(a.Out, line)
			}

			if err != nil {
				if s.Waiting == 0 && s.SendErr == nil {
					if n, _ := h.sp.Journal().List(); len(n) > 0 {
						fmt.Fprintf(a.Out, "%d waiting for %s\n", len(n), h.decl.Home)
					}
				}

				return err
			}

			if s.Rev == s.Was && s.Fetched == 0 && s.Pinned == 0 && len(s.Landed)+len(s.Refused) == 0 && s.Waiting == 0 {
				fmt.Fprintf(a.Out, "copy at rev %s, as home has it\n", txt.OrNone(shortID(s.Rev)))
			}

			return nil
		},
	}
}

func (a *area) spaceLogCommand() *cobra.Command {
	var (
		asJSON bool
		limit  int
	)

	c := &cobra.Command{
		Use:   "log [path] [--limit N] [--json]",
		Short: "The space's history as this node's copy has it, newest first: who published (role@node/crew), when, what changed; a path or folder narrows it",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			h, err := a.spaceAt()
			if err != nil {
				return err
			}

			revs, err := h.sp.Log()
			if err != nil {
				return err
			}

			out := []space.Revision{}

			for i := len(revs) - 1; i >= 0 && (limit <= 0 || len(out) < limit); i-- {
				if len(args) == 0 || revs[i].Touches(args[0]) {
					out = append(out, revs[i])
				}
			}

			if asJSON {
				return a.PrintJSON(out)
			}

			if len(out) == 0 {
				fmt.Fprintln(a.Out, "no revision in this node's copy of the log (zmina org space refresh brings it from home)")

				return nil
			}

			for _, r := range out {
				fmt.Fprintf(a.Out, "%s  %s  %s@%s/%s  %s\n", shortID(r.Rev), r.At.Local().Format("2006-01-02 15:04:05"), mesh.Plain(r.Role),
					mesh.Plain(r.Node), mesh.Plain(r.Crew), mesh.Plain(r.Describe()))
			}

			return nil
		},
	}

	c.Flags().BoolVar(&asJSON, "json", false, "print as JSON")
	c.Flags().IntVarP(&limit, "limit", "n", 20, "show at most N revisions (0: all)")

	return c
}

// spaceTick is the beat's task export of the crew (at most every exportEvery) and refresh of the crew's space: at most once
// every syncEvery for the node's copy, whichever crew's beat gets there first, bounded in time and outside the crew's state
// lock; then the sync of each seat folder of a role placed here (seatFolderBeat). It prints an export it queued, what landed or was refused, a new revision, and a failure when it is new.
func (a *area) spaceTick() {
	h, err := a.spaceAt()
	if err != nil || h.open != nil {
		return
	}

	// The crew's task export first, on its own clock: the refresh below, or the next crew's, hands it to home.
	x := space.Exporter{Crew: h.key, Node: h.me.Name}
	_, wasExport := h.sp.LastExport(x)

	var lines []string

	exported, err := a.spaceExport(h, false)
	for _, line := range exported {
		lines = append(lines, "space "+h.sp.Name+": "+line)
	}

	if err != nil && err.Error() != wasExport {
		lines = append(lines, "space "+h.sp.Name+": "+err.Error())
	}

	// Each seat folder of a role placed here syncs after the refresh (or with the copy as it is, when this beat does none): what
	// it queues goes to home at the next.
	defer func() {
		for _, line := range a.seatFolderBeat(h) {
			lines = append(lines, "space "+h.sp.Name+": "+line)
		}

		a.PrintTick(lines)
	}()

	at, was := h.sp.LastRefresh()
	if !at.IsZero() && time.Since(at) < syncEvery {
		return
	}

	s, err := a.spaceRefresh(context.Background(), h)
	if errors.Is(err, space.ErrBusy) {
		return
	}

	// A wait for the same reason as the last refresh's was said then.
	quiet := s.SendErr != nil && s.SendErr.Error() == was

	for _, line := range syncedLines(h, s, quiet) {
		lines = append(lines, "space "+h.sp.Name+": "+line)
	}

	if err != nil && err.Error() != was {
		lines = append(lines, "space "+h.sp.Name+": "+err.Error())
	}
}
