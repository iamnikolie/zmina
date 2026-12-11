// Package running is the area of the runtimes the roles run in: Claude Code's hooks (turn end, permission requests,
// stop failures), Codex and Antigravity, plugins and their answers, a role's keys, its context, the log and a line's
// show.
package running

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/plugin"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/todolist"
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
	commands.AddUnder("sys", build((*area).contextCommand))
	commands.AddUnder("lines", build((*area).linesShowCommand))
	commands.AddBeat("plugins", beat((*area).pluginsBeat))
	commands.AddBeat("deliver", beat(func(a *area, now time.Time) {
		if err := a.pluginsDeliver(now, "ticker"); err != nil {
			fmt.Fprintln(a.Err, "zmina: plugins:", err)
		}
	}))
}

// AnswerTurn answers the question on a role's screen in text, as zmina send does when the role waits on one (via: a
// plugin in the owner's voice, "": the owner).
func AnswerTurn(run *cli.App, s *shift.Shift, via, dialog, role, text string) error {
	return (&area{run}).answerTurn(s, via, dialog, role, text)
}

// Deliver runs the plugins' delivery once, as the beat's detached run does, at a moment.
func Deliver(run *cli.App, now time.Time) error { return (&area{run}).pluginsDeliver(now, "ticker") }

// World is what the plugins' look sees of the crew at a moment: what they may be told of, what it could not read, the to-do
// items and the questions on the roles' screens by id, and the reading again of a screen a question is on.
type World struct {
	Things      []plugin.Thing
	Gaps        plugin.Gaps
	Items       map[string]todolist.Item
	Dialogs     map[string]plugin.DialogFacts
	DialogStill func(f plugin.DialogFacts) bool
	// Plain is each ask's text for the owner, by key, where it is made.
	Plain map[string]*plugin.PlainAsk
}

// Look is what the plugins' look sees of the crew now.
func Look(run *cli.App, c *crew.Crew, now time.Time) (*World, error) {
	w, err := (&area{run}).pluginWorld(c, now)
	if err != nil {
		return nil, err
	}

	return &World{Things: w.things, Gaps: w.gaps, Items: w.items, Dialogs: w.dialogs, DialogStill: w.dialogStill, Plain: w.plain}, nil
}

// ItemOpen says whether a to-do item is still open (one it cannot read is: it is not held back).
func ItemOpen(c *crew.Crew, id string) bool { return itemOpen(c, id) }

// TurnAnswerLine is the line a role is given when the owner answered the question its turn ended on through a plugin.
func TurnAnswerLine(via, at, question, words string) string {
	return turnAnswerLine(via, at, question, words)
}

// ItemFacts are the facts a plugin is told of one to-do item.
func ItemFacts(c *crew.Crew, it todolist.Item) plugin.Item {
	return (&pluginWorld{crew: c}).itemFacts(it)
}

// TurnAsked says whether a role's turn ended on a question it asked the owner.
func TurnAsked(c *crew.Crew, role string, rec *shift.TurnRecord) bool { return turnAsked(c, role, rec) }

// ActionFacts are the facts a plugin is told of an action ask: its diff only to a plugin allowed it.
func ActionFacts(f plugin.Item, act asks.Action, pl crew.Plugin) plugin.Item {
	return actionFacts(f, act, pl)
}

// ReadGaps is what the plugins' look could not read of the crew now.
func ReadGaps(c *crew.Crew, now time.Time) plugin.Gaps { return readGaps(c, now) }

// ClosureOf is how an answered event closes: the result once there is one.
func ClosureOf(c *crew.Crew, e plugin.Entry, at time.Time) plugin.Closure { return closureOf(c, e, at) }
