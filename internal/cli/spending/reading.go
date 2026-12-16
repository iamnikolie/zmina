package spending

import (
	"time"

	"github.com/iamnikolie/zmina/internal/txt"
)

// budgetOver is a crossed budget: its key in the state and the note the dispatcher hears.
type budgetOver struct{ Key, Note string }

// readingSeen is how long ago a reading was taken, with where from when that is worth saying.
func readingSeen(at, now time.Time, from string) string {
	d := now.Sub(at)
	if d < 0 {
		d = 0
	}

	out := "seen just now"
	if d >= time.Minute {
		out = "seen " + txt.Age(d) + " ago"
	}

	if from != "" {
		out += " (" + from + ")"
	}

	return out
}
