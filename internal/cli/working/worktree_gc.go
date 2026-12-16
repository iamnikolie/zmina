package working

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/spf13/cobra"
)

// SweepStart starts the daily sweep's pass for crew c off the beat (spawnWorktreeSweep); the package's tests run
// it in the beat instead, or count it.
var SweepStart = spawnWorktreeSweep

// worktreeBeat is the ticker's daily sweep (worktree_gc: daily). The beat only claims it: in a short locked step it sees
// whether the sweep is due and writes that it began, then starts the pass (zmina _worktree-sweep) in a process of its own
// and goes on. A day is counted from that start, and a beat that overlaps a pass finds it claimed.
func (a *area) worktreeBeat(now time.Time) {
	due := false

	// A crew that does not sweep takes no lock for it; a crew file that does not load sweeps nothing.
	if a.ReadState(func(s *shift.Shift) error {
		due = s.Crew.WorktreeGCOn() && s.State.WorktreeGCDue(now)

		return nil
	}) != nil || !due {
		return
	}

	var c *crew.Crew

	err := a.WithState(func(s *shift.Shift) error {
		if s.Crew.WorktreeGCOn() && s.State.WorktreeGCDue(now) {
			s.State.WorktreeGCAt, c = now, s.Crew
		}

		return nil
	})
	if err != nil || c == nil {
		return
	}

	if err := SweepStart(a.App, c); err != nil {
		a.PrintTick([]string{"worktree sweep: not started: " + err.Error()})
	}
}

// spawnWorktreeSweep starts zmina _worktree-sweep for the crew in a session of its own, its output going to the ticker's log.
func spawnWorktreeSweep(_ *cli.App, c *crew.Crew) error {
	bin := cli.Self()
	if bin == "" {
		return errors.New("this zmina's path is not known")
	}

	logf, err := os.OpenFile(cli.TickLog(c), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}

	defer func() { _ = logf.Close() }()

	cmd := exec.Command(bin, "--crew", c.Path, "_worktree-sweep")
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if err := cmd.Start(); err != nil {
		return err
	}

	return cmd.Process.Release()
}

func init() { commands.Add(cli.GroupSetup, build((*area).worktreeSweepCommand)) }

// worktreeSweepCommand is the daily sweep's pass, as the ticker starts it.
func (a *area) worktreeSweepCommand() *cobra.Command {
	return &cobra.Command{
		Use:    "_worktree-sweep",
		Short:  "The daily worktree sweep's pass (the ticker starts it)",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			ctx, stop := cli.SignalContext(cli.CheckSignals...)
			lines := a.worktreeSweepPass(ctx)
			sig := stop()

			a.PrintTick(lines)

			if sig != nil {
				cli.Raise(sig)
			}

			return nil
		},
	}
}

// worktreeSweepPass is what plain `zmina task gc` does, never --force: only closed tasks whose branch is merged into its
// base and whose worktree is clean lose theirs. It has no deadline of its own and runs to the end of the closed tasks:
// each git call that reads ends after worktree.Timeout (ctx can end, so even one whose pipes a child of git holds), and
// such a task is kept with that error while the pass goes on. It holds the state lock for each removal alone, as task gc
// does, and the sweep's own lock for the whole pass, so two passes never run side by side.
//
// It fails nothing: what it did and what went wrong are its lines, for the ticker's log, and one worktree-sweep event
// counts what it removed and what it kept and why. Each removal is an event too, as `task gc` makes it. It never drops a
// worktree record (task gc --drop-gone is by hand).
func (a *area) worktreeSweepPass(ctx context.Context) []string {
	s, err := a.NewShift()
	if err != nil {
		return []string{"worktree sweep: " + err.Error()}
	}

	unlock, err := cli.TryLockFile(s.Crew.Layout().WorktreeSweepLock())
	if errors.Is(err, cli.ErrBusy) {
		return []string{"worktree sweep: another pass is running, this one does nothing"}
	}

	if err != nil {
		return []string{"worktree sweep: " + err.Error()}
	}

	defer unlock()

	s.By = "ticker"

	// The lock for one removal at a time, as task gc takes it: no task is reopened while its worktree goes.
	l := a.Ledger(s)
	l.Hold = a.HoldState(s)

	got, err := l.GCContext(ctx, false, false)

	rest, missing := ledger.GroupMissing(got)

	var lines []string

	// A repository that moved is one line, not a line for each of its tasks; the same words are the day's one event.
	var gone []string

	for _, m := range missing {
		if !cli.FirstNoiseNotice(s.Crew.StateDir(), "moved-repositories", m.Repo) {
			continue
		}
		lines = append(lines, "worktree sweep: "+m.Line())
		gone = append(gone, m.Line())
	}

	if len(gone) > 0 {
		s.Log("", "worktree-sweep", "", strings.Join(gone, "; ")+" (zmina task relocate)")
	}

	// A branch whose base is gone and that is in no main line needs a hand, and is said once, not each day: it stays as it is until
	// someone judges it, and the count below keeps it in view.
	var needHand []string

	for _, c := range rest {
		if c.Why != ledger.KeptBaseGone || !cli.FirstNoiseNotice(s.Crew.StateDir(), "base-gone", c.ID+" "+c.Kept) {
			continue
		}

		lines = append(lines, fmt.Sprintf("worktree sweep: kept %s: %s; it needs a hand (merge it, or remove it with zmina task gc --force "+
			"once it is dropped), and is not said again", c.ID, c.Kept))
		needHand = append(needHand, c.ID)
	}

	if len(needHand) > 0 {
		s.Log("", "worktree-sweep", "", "base gone, work in no main line, kept for a hand: "+strings.Join(needHand, ", "))
	}

	// A git that failed is a line of its own: the kinds a count goes by say nothing of what it said.
	for _, c := range rest {
		if !c.Removed && c.Why == "" {
			lines = append(lines, fmt.Sprintf("worktree sweep: kept %s: %s", c.ID, c.Kept))
		}
	}

	sum := sweepSummary(rest, missing)

	switch {
	case errors.Is(err, context.Canceled):
		sum += "; stopped by a signal, the rest waits for the next sweep"
	case err != nil:
		lines = append(lines, "worktree sweep: "+err.Error())
	}

	s.Log("", "worktree-sweep", "", sum)
	lines = append(lines, "worktree sweep: "+sum)

	// What no task and no work owns is the dispatcher's to hear of, once; its git reads have their own deadline.
	if ctx.Err() == nil {
		lines = append(lines, a.forgetGone(ctx, s, "")...)
		lines = append(lines, a.ownerlessBeat(ctx, s)...)
	}

	return lines
}

// sweepSummary counts what a pass removed and what it kept, by why: `removed 3, kept 5 (3 not merged, 1 uncommitted
// changes, 1 failed)`. The tasks of a moved repository are kept too.
func sweepSummary(rest []ledger.Collected, missing []ledger.MissingRepo) string {
	removed, kept := 0, 0
	by := map[ledger.KeptWhy]int{}
	failed, repoGone := 0, 0

	for _, c := range rest {
		switch {
		case c.Removed:
			removed++
		case c.Why != "":
			kept++
			by[c.Why]++
		default:
			kept++
			failed++
		}
	}

	for _, m := range missing {
		kept += len(m.Tasks)
		repoGone += len(m.Tasks)
	}

	out := fmt.Sprintf("removed %d, kept %d", removed, kept)
	if kept == 0 {
		return out
	}

	var parts []string

	for _, why := range []ledger.KeptWhy{ledger.KeptUnmerged, ledger.KeptBaseGone, ledger.KeptDirty} {
		if by[why] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", by[why], why))
		}
	}

	if repoGone > 0 {
		parts = append(parts, fmt.Sprintf("%d repository moved or gone", repoGone))
	}

	if failed > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", failed))
	}

	return out + " (" + strings.Join(parts, ", ") + ")"
}

// SweepInBeat makes the daily worktree sweep run inside the beat that claims it, not in a process of its own: a test
// binary that spawned it would start itself.
func SweepInBeat() { SweepStart = sweepInBeat }

// sweepInBeat runs the sweep's pass here and prints what it did, as the spawned pass would.
func sweepInBeat(run *cli.App, _ *crew.Crew) error {
	a := &area{run}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	a.PrintTick(a.worktreeSweepPass(ctx))

	return nil
}
