package cmd

import (
	"time"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/usage"
)

// readUICost reads every crew's week and sums it the page's way.
func (a *app) readUICost() board.Cost {
	now := time.Now()
	out := board.Cost{At: now, Ready: true, Crews: map[string]board.Spend{}, Roles: map[string]float64{},
		Tasks: map[string]float64{}}

	prices, err := cost.Load(pricesPath())
	if err != nil {
		return out
	}

	out.Prices = prices.Date

	crews := uiCrews(a.extraCrew())
	cells, _ := usage.Cells(crews, "", now.Add(-board.CostWeek), prices)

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
