package meshing

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/seatfolder"
	"github.com/iamnikolie/zmina/internal/space"
	"github.com/iamnikolie/zmina/internal/txt"
)

// It hangs under zmina seat, which the crew area builds.
func init() { commands.AddUnder("seat", build((*area).seatFolderCommand)) }

// A seat folder (folder: on a role placed on two or more nodes) is one folder over the role's nodes, carried through the
// organization's shared space on the crew's shelf <crew>/seats/<role>/ (internal/seatfolder). Each node syncs its own folder on
// its beat, after the space's refresh.

// seatFolderWaitWarn is how long a file of a seat folder may wait to be published before doctor warns of it: the beat hands it to
// home within a minute while home answers.
const seatFolderWaitWarn = 10 * time.Minute

func (a *area) seatFolderCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "folder",
		Short: "A role's seat folder, one folder over the nodes of its place through the shared space: how it stands (status), publish it whole now (seed)",
	}

	c.AddCommand(a.seatFolderStatusCommand(), a.seatFolderSeedCommand())

	return c
}

// seatFolderConfig is the sync of role's folder on this node.
func seatFolderConfig(h spaceHere, name string) (seatfolder.Config, error) {
	c := h.crew

	r, ok := c.Roles[name]
	if !ok {
		return seatfolder.Config{}, fmt.Errorf("no role %s in crew %s", name, h.key)
	}

	f, ok := c.Folder(r)
	if !ok {
		why := "its entry has no folder:"
		if strings.TrimSpace(r.Folder) != "" {
			why = "its folder: is ignored (zmina doctor says why)"
		}

		return seatfolder.Config{}, fmt.Errorf("role %s has no seat folder: %s", name, why)
	}

	if !slices.Contains(c.PlacesOf(r), h.me.Name) {
		return seatfolder.Config{}, fmt.Errorf("role %s is placed on %s, not on this node (%s): its folder is synced there", name,
			strings.Join(c.PlacesOf(r), ", "), h.me.Name)
	}

	if err := r.DirErr(); err != nil {
		return seatfolder.Config{}, fmt.Errorf("role %s: its dir cannot be used, so neither can its folder: %w", name, err)
	}

	budget := h.budget()
	l := c.Layout()

	return seatfolder.Config{Space: h.sp, Author: space.Author{Crew: h.key, Node: h.me.Name, Role: name}, Folder: c.FolderPath(r),
		State: l.SeatFolderState(name), Lock: l.SeatFolderLock(name), Budget: budget, Max: min(f.Max, budget), Skip: f.Skip,
		Limit: seatfolder.Beat, Now: time.Now}, nil
}

// seatFolderBeat syncs the seat folder of each role placed on this node that has one, after the space's refresh, and says what it
// did: what it queued, wrote, removed, kept as a conflict copy, a file newly held and why, a failure when it is new.
func (a *area) seatFolderBeat(h spaceHere) []string {
	var lines []string

	queued := false

	for _, name := range h.crew.Foldered() {
		cfg, err := seatFolderConfig(h, name)
		if err != nil {
			continue
		}

		// A folder this node never seeded waits for its seed, run by hand: status and doctor say so, the beat leaves it.
		rep, err := seatfolder.Sync(cfg)
		if errors.Is(err, seatfolder.ErrBusy) || errors.Is(err, seatfolder.ErrSeedFirst) {
			continue
		}

		prefix := "seat folder " + name + ": "

		if err != nil {
			if err.Error() != rep.PrevErr {
				lines = append(lines, prefix+err.Error())
			}

			continue
		}

		for _, line := range seatFolderLines(rep, false) {
			lines = append(lines, prefix+line)
		}

		if rep.Err != "" && rep.Err != rep.PrevErr {
			lines = append(lines, prefix+"waits: "+rep.Err)
		}

		queued = queued || len(rep.Queued) > 0
	}

	// A publication may take the space past its notice: the dispatcher is told, as for any publication.
	if queued {
		if u, err := h.sp.Usage(); err == nil {
			a.spaceNotice(h, u)
		}
	}

	return lines
}

// seatFolderLines say what a sync did, or, dry, would do.
func seatFolderLines(rep seatfolder.Report, dry bool) []string {
	var out []string

	verb := func(done, would string) string {
		if dry {
			return would
		}

		return done
	}

	if n := len(rep.Queued); n > 0 {
		var size int64

		names := make([]string, 0, n)

		for _, c := range rep.Queued {
			size += c.Size

			if c.Action == space.ActionRm {
				names = append(names, "rm "+c.Path)
			} else {
				names = append(names, c.Path)
			}
		}

		out = append(out, fmt.Sprintf("%s %s (%s): %s", verb("queued for the space", "would publish"), txt.Plural(n, "1 file", fmt.Sprintf("%d files", n)),
			space.FormatSize(size), clipList(names)))
	}

	if n := len(rep.Wrote); n > 0 {
		out = append(out, fmt.Sprintf("%s %s from the space: %s", verb("wrote", "would write"), txt.Plural(n, "1 file", fmt.Sprintf("%d files", n)),
			clipList(rep.Wrote)))
	}

	if n := len(rep.Deleted); n > 0 {
		out = append(out, fmt.Sprintf("%s %s the space removed: %s", verb("removed", "would remove"), txt.Plural(n, "1 file", fmt.Sprintf("%d files", n)),
			clipList(rep.Deleted)))
	}

	for _, c := range rep.Conflicts {
		out = append(out, conflictLine(c, verb("is", "would be")))
	}

	if rep.Guard != "" && rep.Guard != rep.PrevGuard {
		out = append(out, "held: "+rep.Guard)
	}

	for _, hf := range rep.Held {
		out = append(out, fmt.Sprintf("%s: %s: %s", heldLabel(hf.Kind), hf.Path, hf.Why))
	}

	if rep.Deferred > 0 {
		out = append(out, fmt.Sprintf("%d more wait for the next beat (one does at most %d files and %s)", rep.Deferred, seatfolder.Beat.Files,
			space.FormatSize(seatfolder.Beat.Bytes)))
	}

	return out
}

// conflictLine says a conflict copy: whose version it holds, and whose took the path.
func conflictLine(c seatfolder.ConflictCopy, is string) string {
	if c.Over != "" {
		return fmt.Sprintf("conflict: %s changed here and on %s at once: %s's landed first and %s the path, this node's %s kept beside it as %s",
			c.Path, c.Over, c.Over, map[string]string{"is": "takes", "would be": "would take"}[is], is, c.Copy)
	}

	return fmt.Sprintf("conflict: %s is held here, and %s changed it: %s's version %s beside it as %s", c.Path, c.From, c.From, is, c.Copy)
}

// heldLabel is how a held file is named: refused (the space's rules), not carried (by design), shelf full.
func heldLabel(kind string) string {
	switch kind {
	case seatfolder.KindRefused:
		return "refused, kept here"
	case seatfolder.KindFull:
		return "shelf full, kept here"
	case seatfolder.KindUnwritable:
		return "cannot write here"
	}

	return "not carried, kept here"
}

// clipList is names joined, the first ten and how many more.
func clipList(names []string) string {
	if len(names) <= 10 {
		return strings.Join(names, ", ")
	}

	return strings.Join(names[:10], ", ") + fmt.Sprintf(" and %d more", len(names)-10)
}

// seatFolderStatus is a role's seat folder on this node, as status --json gives it.
type seatFolderStatus struct {
	Role   string `json:"role"`
	Folder string `json:"folder,omitempty"`
	Shelf  string `json:"shelf,omitempty"`
	// Why is why the folder is not synced on this node: not placed here, its dir gone.
	Why string `json:"why,omitempty"`
	// SeedFirst is a folder this node never seeded: nothing of it syncs here until zmina seat folder seed is run.
	SeedFirst bool                      `json:"seed_first,omitempty"`
	Rev       string                    `json:"rev,omitempty"`
	Synced    time.Time                 `json:"synced,omitzero"`
	Agreed    int                       `json:"agreed"`
	Waiting   []seatfolder.WaitingFile  `json:"waiting"`
	Held      []seatfolder.HeldFile     `json:"held"`
	Conflicts []seatfolder.ConflictCopy `json:"conflicts"`
	Deferred  int                       `json:"deferred,omitempty"`
	Err       string                    `json:"err,omitempty"`
	Max       int64                     `json:"max,omitempty"`
	Problem   string                    `json:"problem,omitempty"`
	// Guard says the removals the last sync held back, too many at once.
	Guard string `json:"guard,omitempty"`
}

func (a *area) seatFolderStatusCommand() *cobra.Command {
	var asJSON bool

	c := &cobra.Command{
		Use:   "status [<role>] [--json]",
		Short: "Each seat folder on this node (or the role's): the revision it and the space agreed on, files waiting to publish, files kept here and why, conflict copies written",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			h, err := a.spaceAt()
			if err != nil {
				return err
			}

			names := h.crew.Foldered()
			if len(args) == 1 {
				if _, err := seatFolderConfig(h, args[0]); err != nil && !slices.Contains(names, args[0]) {
					return err
				}

				names = []string{args[0]}
			}

			out := []seatFolderStatus{}
			for _, name := range names {
				out = append(out, seatFolderStatusOf(h, name))
			}

			if asJSON {
				return a.PrintJSON(out)
			}

			if len(out) == 0 {
				fmt.Fprintln(a.Out, "no role of this crew has a seat folder (folder: on a role placed on two or more nodes)")

				return nil
			}

			if h.open != nil {
				fmt.Fprintf(a.Out, "the space is not open here, so no folder is synced: %v\n", h.open)
			}

			for _, st := range out {
				a.printSeatFolderStatus(st)
			}

			return nil
		},
	}

	c.Flags().BoolVar(&asJSON, "json", false, "print as JSON")

	return c
}

func seatFolderStatusOf(h spaceHere, name string) seatFolderStatus {
	st := seatFolderStatus{Role: name, Waiting: []seatfolder.WaitingFile{}, Held: []seatfolder.HeldFile{}, Conflicts: []seatfolder.ConflictCopy{}}

	cfg, err := seatFolderConfig(h, name)
	if err != nil {
		st.Why = err.Error()

		return st
	}

	st.Folder, st.Shelf, st.Max = cfg.Folder, cfg.Shelf()+"/", cfg.Max

	seeded, err := seatfolder.Seeded(cfg.State)
	if err != nil {
		st.Problem = err.Error()

		return st
	}

	if !seeded {
		st.SeedFirst = true

		return st
	}

	s, err := seatfolder.ReadState(cfg.State)
	if err != nil {
		st.Problem = err.Error()

		return st
	}

	st.Rev, st.Synced, st.Agreed, st.Waiting, st.Deferred, st.Err, st.Guard = s.Rev, s.Synced, len(s.Agreed), s.Waiting(), s.Deferred, s.Err,
		s.Guard

	for _, kind := range []string{seatfolder.KindRefused, seatfolder.KindUnwritable, seatfolder.KindFull, seatfolder.KindNotCarried} {
		for _, p := range s.HeldOf(kind) {
			st.Held = append(st.Held, seatfolder.HeldFile{Path: p, Held: s.Held[p]})
		}
	}

	if s.Conflicts != nil {
		st.Conflicts = s.Conflicts
	}

	return st
}

func (a *area) printSeatFolderStatus(st seatFolderStatus) {
	if st.Why != "" {
		fmt.Fprintf(a.Out, "%s: %s\n", st.Role, st.Why)

		return
	}

	fmt.Fprintf(a.Out, "%s: folder %s, shelf %s in the space (at most %s)\n", st.Role, st.Folder, st.Shelf, space.FormatSize(st.Max))

	if st.Problem != "" {
		fmt.Fprintf(a.Out, "  problem: %s\n", st.Problem)

		return
	}

	if st.SeedFirst {
		fmt.Fprintf(a.Out, "  waits for its first seed here: %s\n", seedFirstHow(st.Role))

		return
	}

	if st.Synced.IsZero() {
		fmt.Fprintln(a.Out, "  agreed: nothing yet (the beat syncs it after each refresh of the space; zmina seat folder seed publishes it whole now)")
	} else {
		fmt.Fprintf(a.Out, "  agreed: %d files at rev %s, synced %s\n", st.Agreed, txt.OrNone(shortID(st.Rev)), st.Synced.Local().Format("2006-01-02 15:04:05"))
	}

	if len(st.Waiting) == 0 {
		fmt.Fprintln(a.Out, "  waiting to publish: none")
	} else {
		fmt.Fprintf(a.Out, "  waiting to publish: %d, the oldest since %s\n", len(st.Waiting), st.Waiting[0].Since.Local().Format("2006-01-02 15:04"))

		for _, w := range st.Waiting {
			what := w.Path
			if w.Removal {
				what = "rm " + w.Path
			}

			fmt.Fprintf(a.Out, "    %s  (since %s)\n", what, w.Since.Local().Format("15:04"))
		}
	}

	for _, hf := range st.Held {
		fmt.Fprintf(a.Out, "  %s: %s: %s\n", heldLabel(hf.Kind), hf.Path, hf.Why)
	}

	if len(st.Conflicts) > 0 {
		fmt.Fprintf(a.Out, "  conflict copies written here: %d\n", len(st.Conflicts))

		for _, c := range st.Conflicts {
			line := fmt.Sprintf("    %s: %s's version of %s", c.Copy, c.From, c.Path)
			if c.Over != "" {
				line += fmt.Sprintf(" (%s's landed first and took the path)", c.Over)
			}

			fmt.Fprintf(a.Out, "%s, %s\n", line, c.At.Local().Format("2006-01-02 15:04"))
		}
	}

	if st.Deferred > 0 {
		fmt.Fprintf(a.Out, "  %d files wait for the next beat (one beat does at most %d files and %s)\n", st.Deferred, seatfolder.Beat.Files,
			space.FormatSize(seatfolder.Beat.Bytes))
	}

	if st.Guard != "" {
		fmt.Fprintf(a.Out, "  held: %s\n", st.Guard)
	}

	if st.Err != "" {
		fmt.Fprintf(a.Out, "  last sync: %s\n", st.Err)
	}
}

func (a *area) seatFolderSeedCommand() *cobra.Command {
	var dry, removals bool

	c := &cobra.Command{
		Use:   "seed <role> [--dry-run] [--allow-removals]",
		Short: "Sync the role's seat folder on this node now, whole: publish what the space lacks, take what it holds (--dry-run: say what it would publish and what the scan refuses, write nothing)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			h, err := a.spaceAt()
			if err != nil {
				return err
			}

			if h.open != nil && !dry {
				return fmt.Errorf("nothing is published: %w", h.open)
			}

			cfg, err := seatFolderConfig(h, args[0])
			if err != nil {
				return err
			}

			cfg.Limit, cfg.Wait, cfg.Dry, cfg.AllowRemovals, cfg.Seed = seatfolder.Limit{}, time.Minute, dry, removals, true

			seeded, err := seatfolder.Seeded(cfg.State)
			if err != nil {
				return err
			}

			rep, err := seatfolder.Sync(cfg)
			if err != nil {
				return err
			}

			lines := seatFolderLines(rep, dry)
			for _, line := range lines {
				fmt.Fprintln(a.Out, line)
			}

			if rep.Err != "" {
				fmt.Fprintln(a.Out, "waits:", rep.Err)
			}

			switch {
			case dry && len(lines) == 0:
				fmt.Fprintln(a.Out, "nothing to do: the folder and the space agree")
			case dry:
				fmt.Fprintln(a.Out, "dry run: nothing was published or written")
			case len(rep.Queued) > 0:
				fmt.Fprintf(a.Out, "waits for %s (the beat hands it over within a minute; zmina org space refresh does now)\n", h.decl.Home)

				if u, err := h.sp.Usage(); err == nil {
					a.spaceNotice(h, u)
				}
			case len(lines) == 0:
				fmt.Fprintln(a.Out, "nothing to do: the folder and the space agree")
			}

			switch {
			case seeded:
			case dry:
				fmt.Fprintf(a.Out, "the folder waits for its first seed here: nothing of it syncs on this node until zmina seat folder seed %s is run\n",
					args[0])
			default:
				fmt.Fprintln(a.Out, "first seed here: the beat keeps the folder in sync from now on")
			}

			return nil
		},
	}

	c.Flags().BoolVar(&dry, "dry-run", false, "say what would be published and what the scan would refuse; write nothing")
	c.Flags().BoolVar(&removals, "allow-removals", false, "publish the removals the guard holds back (too many files gone at once): they are meant")

	return c
}

// seatFolderNotes say, for each seat folder of a role placed on this node, how it stands, and warn of files that waited past
// seatFolderWaitWarn to be published, files the space refuses, a shelf full, and a sync that stopped. What the folder does not
// carry by design (folder_skip, a file too big, an archive) is said, never warned of.
func seatFolderNotes(c *crew.Crew, now time.Time) []placementNote {
	var out []placementNote

	shelf := cli.CrewKeyAt(c.Path)

	for _, name := range c.Foldered() {
		r := c.Roles[name]
		f, _ := c.Folder(r)

		if !slices.Contains(c.PlacesOf(r), c.Here) {
			continue
		}

		seeded, err := seatfolder.Seeded(c.Layout().SeatFolderState(name))
		if err == nil && !seeded {
			out = append(out, placementNote{Level: "warn", Text: fmt.Sprintf("%s's folder %s waits for its first seed on this node: %s", name, f.Rel,
				seedFirstHow(name))})

			continue
		}

		st, err := seatfolder.ReadState(c.Layout().SeatFolderState(name))
		if err != nil {
			out = append(out, placementNote{Level: "warn", Text: fmt.Sprintf("%s's seat folder: its sync state does not read: %v", name, err)})

			continue
		}

		out = append(out, placementNote{Level: "ok", Text: fmt.Sprintf("%s's folder %s is one over %s, kept on the shelf %s/ of the space: %d files agreed",
			name, f.Rel, strings.Join(c.PlacesOf(r), ", "), space.SeatShelf(shelf, name), len(st.Agreed))})

		if w := st.Waiting(); len(w) > 0 && now.Sub(w[0].Since) > seatFolderWaitWarn {
			out = append(out, placementNote{Level: "warn", Text: fmt.Sprintf("%s of %s's folder wait to be published since %s: the space's home "+
				"is not reached, or does not take them (zmina org space status; zmina seat folder status %s)",
				txt.Plural(len(w), "1 file", fmt.Sprintf("%d files", len(w))), name, w[0].Since.In(c.Location()).Format("Jan 2 15:04"), name)})
		}

		for _, kind := range []string{seatfolder.KindRefused, seatfolder.KindUnwritable, seatfolder.KindFull} {
			if held := st.HeldOf(kind); len(held) > 0 {
				out = append(out, placementNote{Level: "warn", Text: fmt.Sprintf("%s's folder: %s: %s (%s); they stay on this node, and are tried "+
					"again when they change (zmina seat folder status %s)", name, heldLabel(kind), clipList(held), st.Held[held[0]].Why, name)})
			}
		}

		if n := len(st.HeldOf(seatfolder.KindNotCarried)); n > 0 {
			out = append(out, placementNote{Level: "ok", Text: fmt.Sprintf("%s's folder does not carry %s by design (folder_skip, over the space's "+
				"file limit, archives): zmina seat folder status %s", name, txt.Plural(n, "1 path", fmt.Sprintf("%d paths", n)), name)})
		}

		if st.Guard != "" {
			out = append(out, placementNote{Level: "warn", Text: fmt.Sprintf("%s's folder: %s", name, st.Guard)})
		}

		if st.Err != "" {
			out = append(out, placementNote{Level: "warn", Text: fmt.Sprintf("%s's folder: the last sync: %s", name, st.Err)})
		}
	}

	return out
}

// seedFirstHow says what a folder never seeded on this node waits for, and the commands that release it.
func seedFirstHow(role string) string {
	return fmt.Sprintf("nothing of it syncs on this node until it is seeded: zmina seat folder seed %s --dry-run lists what the first sync "+
		"would publish, write and keep, zmina seat folder seed %s does it", role, role)
}
