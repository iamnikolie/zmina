package learning

import (
	"context"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/learn"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/retro"
)

// What the integration tests (package learning_test) reach of the area's internals.

// Learning is the area over a run.
type Learning = area

// Over is the area over run.
func Over(run *cli.App) *Learning { return &area{run} }

// The seams the tests set: the seats a pass, a triage and a memory pass run on, and the pass's clock.
var (
	LearnSeat  = &learnSeat
	LessonSeat = &lessonSeat
	MemorySeat = &memorySeat
	LearnNow   = &learnNow
	// LessonFinished asks the remote whether a lesson's open MR is merged or gone.
	LessonFinished = &lessonFinished
)

type MemoryState = memoryState

var (
	MemoryDue       = memoryDue
	LoadMemoryState = loadMemoryState
	LogCrewErr      = logCrewErr
	MemoryRuns      = memoryRuns
)

func (a *area) LearnPass(ctx context.Context, dry, scheduled bool) error {
	return a.learnPass(ctx, dry, scheduled)
}
func (a *area) LearnFollow(c *crew.Crew, st *learn.State, now time.Time) { a.learnFollow(c, st, now) }
func (a *area) LearnAnswered(c *crew.Crew, st *learn.State, now time.Time) {
	a.learnAnswered(c, st, now)
}
func (a *area) LearnCount(c *crew.Crew, last string, now time.Time) (int, error) {
	return a.learnCount(c, last, now)
}
func (a *area) LearnBeat(now time.Time)   { a.learnBeat(now) }
func (a *area) LessonsBeat(now time.Time) { a.lessonsBeat(now) }
func (a *area) PruneBeat(now time.Time)   { a.pruneBeat(now) }
func (a *area) LessonsFollow(c *crew.Crew, st lesson.RunState, waiting int, now time.Time) {
	a.lessonsFollow(c, st, waiting, now)
}
func (a *area) RetroReport(ctx context.Context, org string, w retro.Window, now time.Time, peers bool) (retro.Report, error) {
	return a.retroReport(ctx, org, w, now, peers)
}
