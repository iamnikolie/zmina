package cmd

import (
	"github.com/iamnikolie/zmina/internal/board"
)

// readUICost reads every crew's week and sums it the page's way.
func (a *app) readUICost() board.Cost { return board.ReadCost(uiCrews(a.extraCrew())) }
