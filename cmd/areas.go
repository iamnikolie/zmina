package cmd

import (
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/asking"
	"github.com/iamnikolie/zmina/internal/cli/checkup"
	"github.com/iamnikolie/zmina/internal/cli/cockpit"
	"github.com/iamnikolie/zmina/internal/cli/crewing"
	"github.com/iamnikolie/zmina/internal/cli/learning"
	"github.com/iamnikolie/zmina/internal/cli/messaging"
	"github.com/iamnikolie/zmina/internal/cli/reading"
	"github.com/iamnikolie/zmina/internal/cli/ruling"
	"github.com/iamnikolie/zmina/internal/cli/running"
	"github.com/iamnikolie/zmina/internal/cli/shifting"
	"github.com/iamnikolie/zmina/internal/cli/showing"
	"github.com/iamnikolie/zmina/internal/cli/simulate"
	"github.com/iamnikolie/zmina/internal/cli/spending"
	"github.com/iamnikolie/zmina/internal/cli/tasking"
	"github.com/iamnikolie/zmina/internal/cli/working"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
)

// areas are the command areas that moved out of cmd into internal/cli/<area> (docs/cli-layers.md): each one's
// commands, added to the root over the same run, and its work for the ticker's beat.
var areas = []*cli.Registry{reading.Area(), simulate.Area(), learning.Area(), checkup.Area(), spending.Area(), ruling.Area(), working.Area(), running.Area(), asking.Area(), tasking.Area(), showing.Area(), cockpit.Area(), shifting.Area(), crewing.Area(), messaging.Area()}

// areaBeats are the areas' work for the ticker's beat, by name (set in init: the beats cmd holds refer back to it).
var areaBeats map[string]func(*cli.App, time.Time)

// areaChecks are the areas' doctor checks, by name (set in init, as areaBeats).
var areaChecks map[string]func(*cli.App, *crew.Crew, *shift.State, cli.Add)

func init() { areaBeats, areaChecks = beatsByName(), checksByName() }

// checksByName gathers the areas' doctor checks; a name two areas register panics.
func checksByName() map[string]func(*cli.App, *crew.Crew, *shift.State, cli.Add) {
	out := map[string]func(*cli.App, *crew.Crew, *shift.State, cli.Add){}

	for _, r := range areas {
		for _, c := range r.Checks() {
			if _, dup := out[c.Name]; dup {
				panic("zmina: two doctor checks named " + c.Name)
			}

			out[c.Name] = c.Run
		}
	}

	// Checks cmd still holds, for the areas that run them.
	out["placement"] = func(a *cli.App, c *crew.Crew, st *shift.State, add cli.Add) {
		(&app{App: a}).checkPlacement(c, st, add)
	}

	return out
}

// beatsByName gathers the areas' work for the beat; a name two areas register panics.
func beatsByName() map[string]func(*cli.App, time.Time) {
	out := map[string]func(*cli.App, time.Time){}

	for _, r := range areas {
		for _, b := range r.Beats() {
			if _, dup := out[b.Name]; dup {
				panic("zmina: two beats named " + b.Name)
			}

			out[b.Name] = b.Run
		}
	}

	return out
}
