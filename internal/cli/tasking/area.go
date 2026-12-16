// Package tasking is the area of the tasks and their reviews: task new, show, set, done and wait, a task's record and
// its claims checked, acceptance, hand-off packets, landing a batch, a task moved to another seat, review rounds with
// their plant, sample and verify, and the autonomy a crew runs at.
package tasking

import (
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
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
	commands.AddBeat("review", beat(func(a *area, _ time.Time) { a.reviewBeat() }))
}

// ReviewStep is one step of the review loop over task id, as the beat takes it: what it said.
func ReviewStep(run *cli.App, s *shift.Shift, id string) ([]string, error) {
	return (&area{run}).reviewStep(s, id)
}

// ReviewRejected is what a rejected review round makes of its root task: another round, or the owner's word after rounds.
func ReviewRejected(run *cli.App, s *shift.Shift, root, rev task.Task, rounds int) ([]string, error) {
	return (&area{run}).reviewRejected(s, root, rev, rounds)
}

// ParkMinors parks the minor findings of a passed review on the parked list: the ids it made.
func ParkMinors(run *cli.App, s *shift.Shift, root, rev task.Task) []string {
	return (&area{run}).parkMinors(s, root, rev)
}
