package checkup

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cleanup"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
)

// The cleanup's commands are the crew's own (a prune, a stand's removal) and may each take minutes, so the beat never
// runs them: once a day it starts `zmina sys cleanup --beat` in a process of its own and does not wait for it (as the
// plugins' delivery is started). That process holds the pass's own lock and no state lock.

// cleanupBeat starts the daily pass when it is due. A crew without cleanup starts nothing. A block the ticker has
// not seen yet (just written, or changed since the last pass) is only noted: its first pass comes a day later, so
// there is a day to try it with --dry-run before anything is removed.
func (a *area) cleanupBeat(now time.Time) {
	c, err := crew.Load(a.CrewPath())
	if err != nil {
		return
	}

	dir := c.StateDir()

	if !c.Cleanup.On() {
		// Off: a block put back later, the same one too, is seen as new and waits its day.
		cleanup.Forget(dir)

		return
	}

	block := cleanup.BlockOf(c.Cleanup)

	st := cleanup.ReadStamp(dir)
	if st.Stale(block, now) {
		if err := cleanup.Seen(dir, block, now); err != nil {
			a.PrintTick([]string{"cleanup: the block cannot be noted, so no pass will start: " + err.Error()})
		}

		return
	}

	if !st.Due(block, now) || cleanup.BeganLately(dir, now) {
		return
	}

	spawn := a.Spawn
	if spawn == nil {
		spawn = cli.SpawnDetached
	}

	_ = spawn([]string{"--crew", c.Path, "sys", "cleanup", "--beat"})
}

func (a *area) cleanupCommand() *cobra.Command {
	var dry, beat bool

	c := &cobra.Command{
		Use: "cleanup",
		Short: "Clear what closed tasks left on this machine and run the crew's daily commands, as the ticker does once " +
			"a day (--dry-run says what would go and what stays, and why)",
		Args: cobra.NoArgs,
		// Born under sys: there is no top-level zmina cleanup to keep.
		Annotations: map[string]string{cli.NoOldName: "true"},
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.LoadCrew()
			if err != nil {
				return err
			}

			if !c.Cleanup.On() {
				if beat {
					return nil
				}

				return errors.New("the crew file has no cleanup: (a block with leftovers or daily commands): nothing to do")
			}

			by := a.Actor()
			if beat {
				by = "ticker"
			}

			// A signal ends the pass in good order: the command it is in is killed with its group, the stamp and the
			// log are written, the lock is given back, and then the process ends by the signal.
			ctx, stop := cli.SignalContext(cli.CheckSignals...)

			lines, err := cleanup.Run(ctx, c, time.Now(), by, !beat, dry)

			sig := stop()

			for _, l := range lines {
				fmt.Fprintln(a.Out, l)
			}

			if sig != nil {
				cli.Raise(sig)
			}

			if beat && errors.Is(err, cleanup.ErrBusy) {
				return nil
			}

			return err
		},
	}

	c.Flags().BoolVar(&dry, "dry-run", false, "run only the lists: say what would go and what stays, remove and run nothing")
	c.Flags().BoolVar(&beat, "beat", false, "started by the ticker's beat (the log names the ticker; a pass not yet due does nothing)")

	return c
}

// checkCleanup is the daily cleanup as doctor sees it: when the last pass ran, what it did, and what it could not do.
func checkCleanup(c *crew.Crew, add func(name, level, format string, args ...any)) {
	if !c.Cleanup.On() {
		return
	}

	const try = "zmina sys cleanup --dry-run says what a pass would do"

	now := time.Now()
	st := cleanup.ReadStamp(c.StateDir())
	at := st.At.In(c.Location()).Format("2006-01-02 15:04")
	idle := now.Sub(st.At)

	switch {
	case st.Stale(cleanup.BlockOf(c.Cleanup), now) && fileAge(c.Path, now) > time.Hour:
		add("cleanup", "warn", "on · the ticker has not noted this block, written %dh ago: is it running (zmina ticker "+
			"status), and can it write %s?", int(fileAge(c.Path, now)/time.Hour), cleanup.StampPath(c.StateDir()))
	case st.Stale(cleanup.BlockOf(c.Cleanup), now):
		add("cleanup", "ok", "on · the ticker has not seen this block yet: its first pass comes a day after it does (%s)", try)
	case st.Waiting && idle <= 3*cleanup.Every:
		add("cleanup", "ok", "on · seen %s, the first pass comes a day after (%s; zmina sys cleanup runs one now)", at, try)
	case idle > 3*cleanup.Every:
		add("cleanup", "warn", "nothing since %s · no pass for %dd: is the ticker running? (zmina ticker status)", at,
			int(idle/(24*time.Hour)))
	case st.Ended.IsZero() && idle <= cleanup.Timeout+time.Minute:
		add("cleanup", "ok", "a pass began %s and is running", at)
	case st.Ended.IsZero():
		add("cleanup", "warn", "the pass of %s began and did not finish (killed, or the machine went down): the next one "+
			"comes a day after it began", at)
	case len(st.Problems) > 0:
		n := len(st.Problems)
		add("cleanup", "warn", "last pass %s · %s · %d problem%s, the first: %s", at, cleanup.SummaryOf(st), n,
			map[bool]string{true: "", false: "s"}[n == 1], st.Problems[0])
	default:
		add("cleanup", "ok", "last pass %s · %s", at, cleanup.SummaryOf(st))
	}
}

// fileAge is how long ago the file at path was last written; 0 when that cannot be told.
func fileAge(path string, now time.Time) time.Duration {
	fi, err := os.Stat(path)
	if err != nil {
		return 0
	}

	return now.Sub(fi.ModTime())
}
