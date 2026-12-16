package cmd

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/review"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/usage"
)

// usagePlants reads the crews' plant records for the plants decided since a time.
func usagePlants(crews []usage.Crew, node string, since time.Time) []usage.Plant {
	var out []usage.Plant

	for _, uc := range crews {
		c, err := crew.Load(uc.Path)
		if err != nil {
			continue
		}

		for _, r := range review.AllPlants(c.Layout().Plants()) {
			if r.Outcome == "" || r.Outcome == review.PlantVoid || r.Decided == nil || r.Decided.Before(since) {
				continue
			}

			out = append(out, usage.Plant{Node: node, Crew: uc.Key, Review: r.Review, Seat: route.Base(r.Seat), Model: r.Model,
				At: *r.Decided, Outcome: r.Outcome})
		}
	}

	return out
}

// plantScore is the plants one seat or model read: caught of caught and missed, and the unread ones apart.
type plantScore struct{ caught, missed, unread int }

func (p *plantScore) add(outcome string) {
	switch outcome {
	case review.PlantCaught:
		p.caught++
	case review.PlantMissed:
		p.missed++
	default:
		p.unread++
	}
}

func (p plantScore) String() string {
	s := fmt.Sprintf("%d/%d", p.caught, p.caught+p.missed)
	if p.unread > 0 {
		s += fmt.Sprintf(" (%d unread)", p.unread)
	}

	return s
}

// printPlants says how many of the planted defects the reviewers caught, in all, by seat and by model.
func printPlants(out io.Writer, plants []usage.Plant, manyCrews bool) {
	if len(plants) == 0 {
		return
	}

	var all plantScore

	bySeat, byModel := map[string]*plantScore{}, map[string]*plantScore{}

	tally := func(m map[string]*plantScore, key, outcome string) {
		if m[key] == nil {
			m[key] = &plantScore{}
		}

		m[key].add(outcome)
	}

	for _, p := range plants {
		seat := p.Seat
		if manyCrews {
			seat = crewLabel(p.Node, p.Crew) + "/" + seat
		}

		all.add(p.Outcome)
		tally(bySeat, seat, p.Outcome)
		tally(byModel, p.Model, p.Outcome)
	}

	scored := all.caught + all.missed

	line := fmt.Sprintf("\nPlanted defects: %d caught of %d (%d%%)", all.caught, scored, all.caught*100/max(scored, 1))
	if all.unread > 0 {
		line += fmt.Sprintf(", %d unread (the findings did not split)", all.unread)
	}

	fmt.Fprintf(out, "%s; by seat: %s; by model: %s.\n", line, plantScores(bySeat), plantScores(byModel))
}

// plantScores is m's keys in order, each with its score.
func plantScores(m map[string]*plantScore) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}

	slices.Sort(keys)

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+" "+m[k].String())
	}

	return strings.Join(parts, ", ")
}
