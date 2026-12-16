package cmd

import (
	"fmt"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/learning"
	"github.com/iamnikolie/zmina/internal/cli/reading"
	"github.com/iamnikolie/zmina/internal/cli/simulate"
)

// areas are the command areas that moved out of cmd into internal/cli/<area> (docs/cli-layers.md): each one's
// commands, added to the root over the same run, and its work for the ticker's beat.
var areas = []*cli.Registry{reading.Area(), simulate.Area(), learning.Area()}

// areaBeats are the areas' work for the ticker's beat, by name (set in init: the beats cmd holds refer back to it).
var areaBeats map[string]func(*cli.App, time.Time)

func init() { areaBeats = beatsByName() }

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

	// Beats cmd still holds, for the areas' integration tests to run as the beat does.
	out["todo"] = func(a *cli.App, now time.Time) { (&app{App: a}).todoBeat(now) }
	out["deliver"] = func(a *cli.App, now time.Time) {
		if err := (&app{App: a}).pluginsDeliver(now, "ticker"); err != nil {
			fmt.Fprintln(a.Err, "zmina: plugins:", err)
		}
	}

	return out
}
