package usage

import (
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
)

// Lesson is one lessons triage run and what it cost, from the crew's event log (lessons-cost).
type Lesson struct {
	Node string    `json:"node,omitempty"`
	Crew string    `json:"crew"`
	At   time.Time `json:"at"`
	Cost float64   `json:"cost"`
	// Kind is learn for a weekly pass of zmina learn (learn-cost), pass for a dispatcher pass run (pass-cost), empty for
	// a lessons triage run.
	Kind string `json:"kind,omitempty"`
}

// Lessons reads the crews' lessons triage runs, zmina learn's passes and the dispatcher's pass runs since a time, from
// their event logs.
func Lessons(crews []Crew, node string, since time.Time) []Lesson {
	var out []Lesson

	for _, uc := range crews {
		c, err := crew.Load(uc.Path)
		if err != nil {
			continue
		}

		evs, _ := (&events.Log{Path: c.Layout().Events()}).Read(events.Filter{Since: since})
		for _, e := range evs {
			kind := ""

			switch e.Event {
			case "lessons-cost":
			case "learn-cost":
				kind = "learn"
			case "pass-cost":
				kind = "pass"
			default:
				continue
			}

			v, err := strconv.ParseFloat(strings.TrimPrefix(strings.Fields(e.Detail + " ")[0], "$"), 64)
			if err != nil {
				continue
			}

			out = append(out, Lesson{Node: node, Crew: uc.Key, At: e.TS, Cost: v, Kind: kind})
		}
	}

	return out
}
