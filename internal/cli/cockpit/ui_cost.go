package cockpit

import (
	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/usage"
)

// readUICost reads every crew's week and sums it the page's way.
func (a *area) readUICost() board.Cost {
	return board.ReadCost(func() []usage.Crew { return localnode.LocalCrews(a.ExtraCrew()) })
}
