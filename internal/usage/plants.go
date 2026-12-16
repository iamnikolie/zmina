package usage

import (
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/review"
	"github.com/iamnikolie/zmina/internal/route"
)

// Plant is a planted review (auto_review's plant) decided in the window: the seat that read it, its model, and what became of
// the plant. A void one scores nothing and is left out.
type Plant struct {
	Node    string    `json:"node,omitempty"`
	Crew    string    `json:"crew"`
	Review  string    `json:"review"`
	Seat    string    `json:"seat"`
	Model   string    `json:"model"`
	At      time.Time `json:"at"`
	Outcome string    `json:"outcome"`
}

// Plants reads the crews' plant records for the plants decided since a time.
func Plants(crews []Crew, node string, since time.Time) []Plant {
	var out []Plant

	for _, uc := range crews {
		c, err := crew.Load(uc.Path)
		if err != nil {
			continue
		}

		for _, r := range review.AllPlants(c.Layout().Plants()) {
			if r.Outcome == "" || r.Outcome == review.PlantVoid || r.Decided == nil || r.Decided.Before(since) {
				continue
			}

			out = append(out, Plant{Node: node, Crew: uc.Key, Review: r.Review, Seat: route.Base(r.Seat), Model: r.Model,
				At: *r.Decided, Outcome: r.Outcome})
		}
	}

	return out
}
