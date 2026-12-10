package board

import (
	"sync"
	"time"

	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/usage"
)

// uiCostEvery is how long the page's cost figures are kept before they are read again: reading a week of
// transcripts takes a second or two, the page asks every minute.
const uiCostEvery = 2 * time.Minute

// CostWeek is how far back the page's cost figures go.
const CostWeek = 7 * 24 * time.Hour

// Cost is what the page shows of the cost: API-equivalent dollars today and over the week, for all crews, each
// crew, each role today (crew/role) and each task over the week (crew/T-n).
type Cost struct {
	At     time.Time          `json:"at"`
	Prices string             `json:"prices"`
	Today  float64            `json:"today"`
	Week   float64            `json:"week"`
	Crews  map[string]Spend   `json:"crews"`
	Roles  map[string]float64 `json:"roles"`
	Tasks  map[string]float64 `json:"tasks"`
	// Ready is false until the first read is done.
	Ready bool `json:"ready"`
}

// Spend is a crew's cost today and over the week.
type Spend struct {
	Today float64 `json:"today"`
	Week  float64 `json:"week"`
}

// CostCache reads the cost in the background and hands out the last figures, so a request never waits on the
// transcripts.
type CostCache struct {
	mu      sync.Mutex
	last    Cost
	reading bool
	Read    func() Cost
}

// Get hands out the last figures and starts reading them again in the background once they are old.
func (c *CostCache) Get() Cost {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.reading && time.Since(c.last.At) >= uiCostEvery {
		c.reading = true

		go func() {
			v := c.Read()

			c.mu.Lock()
			c.last, c.reading = v, false
			c.mu.Unlock()
		}()
	}

	return c.last
}

// ReadCost reads every crew's week and sums it the page's way.
func ReadCost(crewsOf func() []usage.Crew) Cost {
	now := time.Now()
	out := Cost{At: now, Ready: true, Crews: map[string]Spend{}, Roles: map[string]float64{},
		Tasks: map[string]float64{}}

	prices, err := cost.Load(crew.ExpandHome("~/.zmina/prices.json"))
	if err != nil {
		return out
	}

	out.Prices = prices.Date

	crews := crewsOf()
	cells, _ := usage.Cells(crews, "", now.Add(-CostWeek), prices)

	// A cell's day is its crew's, so today is too.
	today := map[string]string{}

	for _, uc := range crews {
		if c, err := crew.Load(uc.Path); err == nil {
			today[uc.Key] = now.In(c.Location()).Format(time.DateOnly)
		}
	}

	for _, c := range cells {
		s := out.Crews[c.Crew]
		s.Week += c.Cost
		out.Week += c.Cost

		if c.Day == today[c.Crew] {
			s.Today += c.Cost
			out.Today += c.Cost
			out.Roles[c.Crew+"/"+c.Role] += c.Cost
		}

		out.Crews[c.Crew] = s

		if c.How == cost.ByCwd || c.How == cost.ByWindow {
			out.Tasks[c.Crew+"/"+c.Task] += c.Cost
		}
	}

	return out
}
