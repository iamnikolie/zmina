// Package working is the area of the work itself: zmina work (a bundle of tasks toward one change), the merge loop and
// its gate, what happens after a merge, coordination between seats, the execution record, the plan, acceptance and the
// worktrees' sweep.
package working

import (
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/acceptance"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/shift"
)

// area is the run as this area's commands see it.
type area struct{ *cli.App }

// commands are the area's commands and its work for the beat, each added by its own file.
var commands cli.Registry

// Area is what the area adds to the run, for cmd to compose.
func Area() *cli.Registry { return &commands }

// build is a constructor over the area as one over the run: the same run, wrapped.
func build(f func(*area) *cobra.Command) func(*cli.App) *cobra.Command {
	return func(a *cli.App) *cobra.Command { return f(&area{a}) }
}

// beat is work for the beat over the area as over the run.
func beat(f func(*area, time.Time)) func(*cli.App, time.Time) {
	return func(a *cli.App, now time.Time) { f(&area{a}, now) }
}

func init() {
	commands.AddUnder("task", build((*area).taskAfterMergeCommand))
	commands.AddUnder("task", build((*area).deployedCommand))
	commands.AddBeat("worktrees", beat((*area).worktreeBeat))
	commands.AddBeat("after-merge", beat((*area).afterMergeBeat))
	commands.AddBeat("loop", beat((*area).loopBeat))
	commands.AddBeat("work", beat((*area).workBeat))
}

// Loop is the merge loop of crew c over a run, as the ticker's pass builds it (App.LoopNew, or this machine's git and
// make).
func Loop(run *cli.App, c *crew.Crew) *loop.Loop { return (&area{run}).newLoop(c) }

// LoopWith is the merge loop of crew c over a run with env in place of this machine's git and make: its changes go
// through the crew's state lock as the ticker's do.
func LoopWith(run *cli.App, c *crew.Crew, env loop.Env) *loop.Loop {
	return &loop.Loop{Config: loop.Config{Repo: c.LoopRepo(), Record: c.Layout().Loop(), Same: sameRepo(c)}, Env: env,
		Crew: &loopCrew{a: &area{run}, c: c}}
}

// LoopPass is one pass of the merge loop over a run, as zmina _loop runs it, under the loop's lock.
func LoopPass(run *cli.App) error { return (&area{run}).loopPass() }

// ForceReview keeps an accepted review by `by` on work id's acceptance without the checks a review goes through: the
// record an older zmina may have kept, for the checks that read it on.
func ForceReview(run *cli.App, s *shift.Shift, id, by string) error {
	a := &area{run}

	v, err := a.acceptanceView(s, id)
	if err != nil {
		return err
	}

	v.r.Review = &acceptance.Review{Judgment: acceptance.Judgment{Run: v.r.Run.ID}, By: by, Accepted: true}

	return a.writeAcceptance(s, v, "review")
}
