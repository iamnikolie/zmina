package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/shift"
)

// sourceFetchEvery is how often the ticker fetches the clone the crew file is in, so that a clone behind its remote is seen;
// sourceFetchTimeout bounds one fetch.
const (
	sourceFetchEvery   = 15 * time.Minute
	sourceFetchTimeout = 30 * time.Second
)

func (a *app) crewSourceCommand() *cobra.Command {
	var (
		asJSON   bool
		fetch    bool
		useClone bool
	)

	c := &cobra.Command{
		Use:   "source [<path in a git clone>]",
		Short: "How the crew file stands in git (a crew starts only from a committed file); with a path, move the crew file there and link it (owner's hand)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				if err := a.OwnerHand("zmina crew source <path>"); err != nil {
					return err
				}

				return a.adoptSource(args[0], useClone)
			}

			if useClone {
				return errors.New("--use-clone goes with a path: zmina crew source <path in a clone> --use-clone")
			}

			c, err := a.LoadCrew()
			if err != nil {
				return err
			}

			src := crew.ReadCrewSource(c)
			if fetch {
				if err := crew.FetchSource(src, sourceFetchTimeout); err != nil {
					fmt.Fprintln(a.Err, "zmina: warning: fetch:", err)
				} else {
					src = crew.ReadCrewSource(c)
				}
			}

			return a.printSource(src, asJSON)
		},
	}

	c.Flags().BoolVar(&asJSON, "json", false, "as JSON")
	c.Flags().BoolVar(&fetch, "fetch", false, "fetch the clone's remote first, to count the commits it is behind")
	c.Flags().BoolVar(&useClone, "use-clone", false, "with a path: the clone holds another crew file, and the crew takes that one (it must be committed and load; this crew's file stays in its history)")

	return c
}

func (a *app) printSource(src crew.Source, asJSON bool) error {
	if asJSON {
		type folder struct {
			What    string   `json:"what"`
			Dir     string   `json:"dir"`
			Repo    string   `json:"repo,omitempty"`
			Changed []string `json:"changed,omitempty"`
			Error   string   `json:"error,omitempty"`
		}

		out := struct {
			File     string   `json:"file"`
			Repo     string   `json:"repo,omitempty"`
			Rel      string   `json:"rel,omitempty"`
			State    string   `json:"state"`
			Branch   string   `json:"branch,omitempty"`
			Upstream string   `json:"upstream,omitempty"`
			Head     string   `json:"head,omitempty"`
			Ahead    int      `json:"ahead"`
			Behind   int      `json:"behind"`
			Starts   bool     `json:"starts"`
			Why      string   `json:"why,omitempty"`
			Drift    []string `json:"drift,omitempty"`
			Folders  []folder `json:"folders,omitempty"`
		}{File: src.File, Repo: src.Repo, Rel: src.Rel, State: src.State, Branch: src.Branch, Upstream: src.Upstream,
			Head: src.Head, Ahead: src.Ahead, Behind: src.Behind, Drift: src.Drift()}

		if err := src.StartErr(); err != nil {
			out.Why = err.Error()
		} else {
			out.Starts = true
		}

		for _, f := range src.Folders {
			ff := folder{What: f.What, Dir: f.Dir, Repo: f.Repo, Changed: f.Changed}
			if f.Err != nil {
				ff.Error = f.Err.Error()
			}

			out.Folders = append(out.Folders, ff)
		}

		enc := json.NewEncoder(a.Out)
		enc.SetIndent("", "  ")

		return enc.Encode(out)
	}

	fmt.Fprintln(a.Out, "crew file:", src.Line())

	if err := src.StartErr(); err != nil {
		fmt.Fprintln(a.Out, "starts: no:", err)
	} else {
		fmt.Fprintln(a.Out, "starts: yes")
	}

	for _, l := range src.Drift() {
		fmt.Fprintln(a.Out, "drift:", l)
	}

	return nil
}

// adoptSource moves this crew's file into a git clone at target and puts a link to it in its place, so that the file the crew
// loads is the clone's: the file goes there when nothing is, and is committed; a file there already must be the same bytes (two
// files that differ are made one by the owner first, never by zmina, unless he says the clone's is the one: useClone). The link is checked by loading the crew through it; a crew
// that would not load gets its file back.
func (a *app) adoptSource(target string, useClone bool) error {
	path := a.CrewPath()

	abs, err := filepath.Abs(crew.ExpandHome(target))
	if err != nil {
		return err
	}

	if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		if dest, err := filepath.EvalSymlinks(path); err == nil {
			if real, err := filepath.EvalSymlinks(abs); err == nil && real == dest {
				fmt.Fprintf(a.Out, "%s already is a link to %s\n", path, crew.Tilde(abs))

				return a.commitAdopted(abs)
			}
		}

		return fmt.Errorf("%s is a link already (to %s): remove it by hand if the crew's file should come from elsewhere",
			path, mustReadlink(path))
	}

	// Under the crew's lock from the read on: a seat edit made meanwhile would be lost to the link.
	l, err := shift.Lock(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer l.Release()

	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("crew file: %w", err)
	}

	if _, err := crew.LoadFile(path); err != nil {
		return fmt.Errorf("the crew file does not load as it is, so it is not moved: %w", err)
	}

	// The file as it is now is a version of the history before anything changes: a restore brings it back.
	if r, err := crew.HistoryOf(path).Notice(raw); err == nil {
		crew.LogVersions(&events.Log{Path: crew.Layout{Dir: filepath.Dir(path)}.Events()}, []crew.Recorded{r})
	}

	dir := filepath.Dir(abs)
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return fmt.Errorf("%s: no such folder", dir)
	}

	if repo := crew.ReadFolder("", dir); repo.Repo == "" {
		if repo.Err != nil {
			return repo.Err
		}

		return fmt.Errorf("%s is in no git repository: the crew file goes into a clone", dir)
	}

	switch have, err := os.ReadFile(abs); {
	case errors.Is(err, os.ErrNotExist):
		if err := fsx.WriteFile(abs, raw, 0o644); err != nil {
			return err
		}

		fmt.Fprintf(a.Out, "wrote %s\n", crew.Tilde(abs))
	case err != nil:
		return err
	case !bytes.Equal(have, raw) && !useClone:
		fmt.Fprint(a.Out, crew.UnifiedDiff(have, raw, crew.Tilde(abs), path))

		return fmt.Errorf("%s holds another crew file (above, - there, + here): make the two one file first, then run this again; "+
			"or --use-clone, and the crew takes that one", crew.Tilde(abs))
	case !bytes.Equal(have, raw):
		// The clone's file is the crew's from now on: it must be committed there as it is, since nothing would start from it otherwise.
		if src := crew.ReadSource(abs); !src.Committed() {
			return fmt.Errorf("--use-clone: %w", src.StartErr())
		}

		fmt.Fprint(a.Out, crew.UnifiedDiff(raw, have, path, crew.Tilde(abs)))
		fmt.Fprintf(a.Out, "the crew takes %s (above, - its file, + the clone's); its file is kept in zmina crew history\n", crew.Tilde(abs))
	}

	if err := a.commitAdopted(abs); err != nil {
		return err
	}

	// A seat edit takes the history's lock, not this one: one that landed since the read is not overwritten by the link.
	if now, err := os.ReadFile(path); err != nil || !bytes.Equal(now, raw) {
		return errors.New("the crew file changed meanwhile, run it again")
	}

	// The link replaces the file in one rename: there is no moment with no crew file.
	tmp := path + ".link-" + fmt.Sprint(os.Getpid())
	_ = os.Remove(tmp)

	if err := os.Symlink(abs, tmp); err != nil {
		return err
	}

	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)

		return err
	}

	if _, err := crew.LoadFile(path); err != nil {
		// Back to the file it was: the crew must load the next beat. The file goes beside the link, then over it in one rename.
		back := path + ".back"
		if werr := fsx.WriteFile(back, raw, 0o600); werr != nil {
			return fmt.Errorf("the crew does not load through the link (%w), and its file could not be put back (%v): "+
				"rm %s, then zmina crew history --restore 1", err, werr, path)
		}

		if rerr := os.Rename(back, path); rerr != nil {
			return fmt.Errorf("the crew does not load through the link (%w), and its file could not be put back (%v): it is at %s",
				err, rerr, back)
		}

		return fmt.Errorf("the crew does not load through the link, so its file is back in place: %w", err)
	}

	// The file the crew now reads is kept as a version, by this command, so the history says how it came.
	if now, err := os.ReadFile(path); err == nil {
		how := "zmina crew source"
		if useClone {
			how += " --use-clone"
		}

		if r, err := crew.HistoryOf(path).Record(now, cli.By(), how); err == nil {
			crew.LogVersions(&events.Log{Path: crew.Layout{Dir: filepath.Dir(path)}.Events()}, []crew.Recorded{r})
		}
	}

	fmt.Fprintf(a.Out, "%s is now a link to %s: what that clone holds is what the crew runs; "+
		"commit a change there (zmina seat commits its own), and git pull there applies one from elsewhere\n", path, crew.Tilde(abs))

	return nil
}

// commitAdopted commits the crew file at abs in its clone when it is not committed as it is.
func (a *app) commitAdopted(abs string) error {
	committed, err := crew.CommitSource(abs, "crew: the crew file, from zmina's folder\n\nby zmina crew source")
	if err != nil {
		return fmt.Errorf("not committed: %w", err)
	}

	if committed {
		fmt.Fprintf(a.Out, "committed %s (not pushed)\n", crew.Tilde(abs))
	}

	return nil
}

func mustReadlink(p string) string {
	dest, err := os.Readlink(p)
	if err != nil {
		return "?"
	}

	return dest
}

// sourceFetchBeat fetches, now and then, the remote of the clone the crew file is in, so that the beat after sees a clone behind
// it (sourceBeat moves a clean one level, or tells the owner). The fetch changes no file of the work tree: only sourceBeat's
// fast-forward of a clean clone does, and only a hand in it otherwise.
func (a *app) sourceFetchBeat(now time.Time) {
	if cli.SourceOf == nil {
		return
	}

	path := a.CrewPath()
	mark := crew.Layout{Dir: filepath.Dir(path)}.SourceFetch()

	if fi, err := os.Stat(mark); err == nil && now.Sub(fi.ModTime()) < sourceFetchEvery {
		return
	}

	src := crew.ReadSource(path)
	if src.Upstream == "" {
		return
	}

	// Marked first: a fetch that fails or hangs is tried again a while later, not every beat.
	_ = fsx.WriteFile(mark, []byte(now.UTC().Format(time.RFC3339)+"\n"), 0o600)

	if err := crew.FetchSource(src, sourceFetchTimeout); err != nil {
		for _, line := range cli.FoldTickLines(filepath.Dir(path), []string{"source fetch: " + err.Error()}) {
			fmt.Fprintln(a.Err, now.Format(time.DateTime), line)
		}
	}
}

// checkSource is doctor's line for the crew file against git: a fail when the crew would start nothing, a warning for a clone
// behind or ahead of its remote and for folders of settings not committed.
func checkSource(c *crew.Crew, add func(name, level, format string, args ...any)) {
	if cli.SourceOf == nil {
		return
	}

	src := cli.SourceOf(c)
	if err := src.StartErr(); err != nil {
		add("source", "fail", "%s", err)
	} else {
		add("source", "ok", "%s", src.Line())
	}

	for _, l := range src.Drift() {
		add("source", "warn", "%s", l)
	}
}

// sourceFooter is what zmina ls says of the crew file against git: nothing while it is committed and level with its remote, else
// why no role starts and each drift, a line each.
func sourceFooter(s *shift.Shift) []string {
	startErr, drift := s.SourceTrouble()

	var out []string
	if startErr != "" {
		out = append(out, "source: no role starts: "+startErr)
	}

	for _, l := range drift {
		out = append(out, "source: "+l)
	}

	return out
}
