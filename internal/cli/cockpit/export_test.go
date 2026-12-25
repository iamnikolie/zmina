package cockpit

import (
	"context"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cli"
)

// What the integration tests (package cockpit_test) reach of the area's internals.

// Cockpit is the area over a run.
type Cockpit = area

// Over is the area over run.
func Over(run *cli.App) *Cockpit { return &area{App: run} }

// The seams the tests set: the seats the talker and the plain texts run on, the commands the talker runs, where the
// page's settings and the plain texts' spend are kept.
var (
	TalkSeat       = &talkSeat
	TalkRun        = &talkRun
	PlainSeat      = &plainSeat
	UISettingsPath = &cli.UISettingsPath
	PlainLedger    = &plainLedger
)

// The bounds of a talk: the lines of history it keeps, and the longest line.
const (
	TalkHistory = talkHistory
	TalkLine    = talkLine
)

// UISettings are the page's settings.
type UISettings = uiSettings

// The plain texts' store, the page's settings written, and the fixtures of plain_test.go.
var (
	PlainStore      = plainStore
	WriteUISettings = writeUISettings
	PlainCrew       = plainCrew
	FakePlainSeat   = fakePlainSeat
)

// Talk is the talker's answer to the owner's words over a snapshot of the board.
func (a *area) Talk(ctx context.Context, in board.TalkIn, s board.Snapshot, lang string) (board.TalkOut, error) {
	return a.talk(ctx, in, s, lang)
}
