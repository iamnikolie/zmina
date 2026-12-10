package cmd

import (
	"sort"
	"time"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/usage"
)

// readUIPeople reads this node's crews: a week of replies, priced and given to tasks the way usage does.
func (a *app) readUIPeople() board.People {
	now := time.Now()
	out := board.People{At: now, Ready: true, Seats: map[string]*board.Person{}, Done: []board.Finished{}}

	prices, err := cost.Load(pricesPath())
	if err != nil {
		return out
	}

	crews := uiCrews(a.extraCrew())
	since := board.StartOfDay(now).AddDate(0, 0, -(board.PeopleDays - 1)).Add(-24 * time.Hour)
	sessions, ledgers, _, _, _ := usage.Sessions(crews, "", since, nil, nil, false)

	clocks := map[string]*time.Location{}
	for _, uc := range crews {
		if c, err := crew.Load(uc.Path); err == nil {
			clocks[uc.Key] = c.Location()
		}
	}

	out.Seats = board.PeopleOf(sessions, ledgers, prices, clocks, now)

	for _, uc := range crews {
		c, err := crew.Load(uc.Path)
		if err != nil {
			continue
		}

		tasks, err := taskStore(c).All()
		if err != nil {
			continue
		}

		out.Done = append(out.Done, board.DoneOf(uc.Key, tasks, now.Add(-board.PeopleDays*24*time.Hour))...)
	}

	board.PriceDone(out.Done, out.Seats)
	sort.SliceStable(out.Done, func(i, j int) bool { return out.Done[i].Closed.After(out.Done[j].Closed) })

	return out
}
