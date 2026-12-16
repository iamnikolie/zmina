package shifting

import (
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/budget"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/host"
	"github.com/iamnikolie/zmina/internal/roleproc"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/spf13/cobra"
)

// The beat itself is the shift area's: the roles under the lock, then the areas' work in the order cmd composes.
func init() { commands.AddUnder("sys", build((*area).tickCommand)) }

// lookTries is how many times a beat takes its look again outside the lock when the one it took went stale while the
// lock was waited for; the next time it takes one under the lock, one list-panes and the screens read side by side.
const lookTries = 3

// errLookStale is a beat that let the lock go again unused: its look was older than shift.LookFresh when it got the lock.
var errLookStale = errors.New("the tmux look went stale while the state lock was waited for")

// lookedLock gives the beat holding the lock its look: the one taken before the lock while it is fresh; errLookStale for
// another to be taken outside the lock, tries times; then one taken now, under the lock, as a last resort that is bounded
// and rare (the lock was waited for past LookFresh each time). What another command changed in between is told by the
// look's marks of the roles' state, whatever its age (shift.BeatLook.Roles).
func lookedLock(s *shift.Shift, lt *roleproc.LazyTmux, look *shift.BeatLook, tries int) error {
	if look != nil && look.Tmux != nil && time.Since(look.Tmux.At) <= shift.LookFresh {
		s.Looked = look

		return nil
	}

	if tries < lookTries {
		return errLookStale
	}

	if fresh, err := s.TakeLook(lt); err == nil {
		s.Looked = fresh
	}

	return nil
}

func (a *area) tickCommand() *cobra.Command {
	var deliver bool

	c := &cobra.Command{
		Use:   "tick",
		Short: "One beat of the ticker (zmina ticker runs it every minute)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			// Cobra normally prints errors itself; the scheduled command folds those lines too, preserving its exit status.
			defer func() {
				if err != nil {
					cmd.SilenceErrors = true
					for _, line := range cli.FoldTickLines(filepath.Dir(a.CrewPath()), []string{"Error: " + err.Error()}) {
						fmt.Fprintln(a.Err, time.Now().Format(time.DateTime), line)
					}
				}
			}()
			if deliver {
				return a.deliverPass()
			}

			// How full the plans are, and whether the host is short of memory, read before the lock is taken: the beat judges
			// the crew's thresholds by the one and starts no role again during the other.
			snap, low, woke := budget.LimitsSnapshot(a.App, time.Now()), host.MemoryLow(), host.Woke()

			// So are the crew's tmux server and the sessions it runs: the beat reads the roles' panes, screens and conversation
			// sizes from this look rather than ask under the lock (lookedLock). The lock taken again for what ran outside the
			// beat asks itself. The crew is kept for the looks taken again: the first shift built uses up a.crewOnce.
			lookCrew := a.CrewOnce
			look, tries := takeLook(lookCrew), 0
			locked := func(fn func(s *shift.Shift) error) error {
				return a.WithState(func(s *shift.Shift) error {
					if snap != nil {
						s.Limits = snap
					}

					if lt, ok := s.Tmux.(*roleproc.LazyTmux); ok && tries >= 0 {
						if err := lookedLock(s, lt, look, tries); err != nil {
							tries++

							return err
						}

						look, tries = nil, -1
					}

					s.MemoryLow, s.Woke = low, woke
					s.Priority = PriorityFor(s.Crew)

					return fn(s)
				})
			}

			// A look that went stale while the lock was waited for is taken again outside it, and the lock taken again.
			lockedLooked := func(fn func(s *shift.Shift) error) error {
				for {
					err := locked(fn)
					if !errors.Is(err, errLookStale) {
						return err
					}

					look = takeLook(lookCrew)
				}
			}

			err = shift.RunTick(lockedLooked, RunWatches, a.rang, a.PrintTick)
			if errors.Is(err, shift.ErrStateFuture) {
				// The state is a newer zmina's: the rest of the beat would run on an empty one.
				return err
			}

			// The areas' work, in the order cmd gives (cli.App.BeatOrder): some of it only on a node that runs the crew, read
			// when the first such step comes, after the steps before it (the crew file's own) ran.
			runs, read := false, false
			for _, step := range a.BeatOrder {
				if step.Crew && !read {
					runs, read = a.crewRuns(), true
				}

				if step.Crew && !runs {
					continue
				}

				a.Beat(step.Name, time.Now())
			}

			return err
		},
	}

	c.Flags().BoolVar(&deliver, "deliver", false, "only the delivery step, for the lines that wait, without waiting for the lock")
	_ = c.Flags().MarkHidden("deliver")

	return c
}

// crewRuns says whether this machine runs the crew the command is for (crew.Runs): always for a crew that declares no nodes, and a
// crew that does not read is not told off here, its beat fails as it did.
func (a *area) crewRuns() bool {
	c, err := crew.Load(a.CrewPath())

	return err != nil || c.Runs()
}

// rang does what one rung alarm left, through the run (cli.App.Rang); a run with no one to do it leaves it.
func (a *area) rang(r shift.Rung) (string, error) {
	if a.Rang == nil {
		return "", nil
	}

	return a.Rang(a.App, r)
}
