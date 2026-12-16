package cmd

import (
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/messaging"
	"github.com/iamnikolie/zmina/internal/cli/shifting"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/host"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/spf13/cobra"
)

// lookTries is how many times a beat takes its look again outside the lock when the one it took went stale while the
// lock was waited for; the next time it takes one under the lock, one list-panes and the screens read side by side.
const lookTries = 3

// errLookStale is a beat that let the lock go again unused: its look was older than shift.LookFresh when it got the lock.
var errLookStale = errors.New("the tmux look went stale while the state lock was waited for")

// lookedLock gives the beat holding the lock its look: the one taken before the lock while it is fresh; errLookStale for
// another to be taken outside the lock, tries times; then one taken now, under the lock, as a last resort that is bounded
// and rare (the lock was waited for past LookFresh each time). What another command changed in between is told by the
// look's marks of the roles' state, whatever its age (shift.BeatLook.Roles).
func lookedLock(s *shift.Shift, lt *cli.LazyTmux, look *shift.BeatLook, tries int) error {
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

func (a *app) tickCommand() *cobra.Command {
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
				return a.DeliverPass()
			}

			// How full the plans are, and whether the host is short of memory, read before the lock is taken: the beat judges
			// the crew's thresholds by the one and starts no role again during the other.
			snap, low, woke := a.LimitsSnapshot(time.Now()), host.MemoryLow(), host.Woke()

			// So are the crew's tmux server and the sessions it runs: the beat reads the roles' panes, screens and conversation
			// sizes from this look rather than ask under the lock (lookedLock). The lock taken again for what ran outside the
			// beat asks itself. The crew is kept for the looks taken again: the first shift built uses up a.crewOnce.
			lookCrew := a.CrewOnce
			look, tries := cli.TakeLook(lookCrew), 0
			locked := func(fn func(s *shift.Shift) error) error {
				return a.WithState(func(s *shift.Shift) error {
					if snap != nil {
						s.Limits = snap
					}

					if lt, ok := s.Tmux.(*cli.LazyTmux); ok && tries >= 0 {
						if err := lookedLock(s, lt, look, tries); err != nil {
							tries++

							return err
						}

						look, tries = nil, -1
					}

					s.MemoryLow, s.Woke = low, woke
					s.Priority = cli.PriorityFor(s.Crew)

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

					look = cli.TakeLook(lookCrew)
				}
			}

			err = shift.RunTick(lockedLooked, shifting.RunWatches, messaging.Rang(a.App), a.PrintTick)
			if errors.Is(err, shift.ErrStateFuture) {
				// The state is a newer zmina's: the rest of the beat would run on an empty one.
				return err
			}

			a.Beat("mesh", time.Now())

			// A later holder record of a roaming role a peer told in the sync is taken before the beats that start roles.
			a.Beat("roam", time.Now())

			// The clone the crew file is in is fetched now and then, so that the next beat sees it behind its remote.
			a.Beat("source-fetch", time.Now())

			// The crew file goes on from here by itself: its commits pushed, a peer's other file fetched at once, a start the
			// commits taken ask of this node made.
			a.Beat("source-share", time.Now())

			// The shared space of the crew's organization: what waits goes to home, the copy comes from it.
			a.Beat("space", time.Now())

			runs := a.crewRuns()

			// The tasks roles on other nodes asked of this node's roles are made from their records, and their ids go back.
			if runs {
				a.Beat("task-request", time.Now())
			}

			// A move of a role to another node goes on: on the node the role leaves, and on the owner's node, which drives it.
			if runs {
				a.Beat("move", time.Now())
				// A hop of a roaming role held here begins at its idle moment and goes on to its end.
				a.Beat("hop", time.Now())
				// What waits of a twin's stream goes to its other nodes; one that is away gets it at a later beat.
				a.Beat("twin", time.Now())
			}

			// The crew's own jobs run on a node that runs the crew: a crew over nodes does none on a machine whose node name cannot be
			// read, or that the file does not list. On a listed node each runs on that node's own ledger (Placement).
			if runs {
				a.Beat("budget", time.Now())
				a.Beat("morning", time.Now())
				a.Beat("push", time.Now())
				a.Beat("lessons", time.Now())
				a.Beat("prune", time.Now())
				a.Beat("learn", time.Now())
				a.Beat("memory", time.Now())
				a.Beat("plain", time.Now())
				a.Beat("worktrees", time.Now())
				a.Beat("later-sweep", time.Now())
				a.Beat("after-merge", time.Now())
				a.Beat("far-close", time.Now())
				a.Beat("loop", time.Now())
				a.Beat("pace", time.Now())
				a.Beat("rules", time.Now())
				a.Beat("seat-back", time.Now())
				a.Beat("todo", time.Now())
				a.Beat("review", time.Now())
				a.Beat("work", time.Now())
				a.Beat("login", time.Now())
				a.Beat("dispatch", time.Now())
			}

			a.Beat("retention", time.Now())
			a.Beat("versions", time.Now())
			a.Beat("disk", time.Now())
			a.Beat("gocache", time.Now())

			if runs {
				a.Beat("plugins", time.Now())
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
func (a *app) crewRuns() bool {
	c, err := crew.Load(a.CrewPath())

	return err != nil || c.Runs()
}
