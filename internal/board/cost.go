package board

import (
	"sync"
	"time"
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
