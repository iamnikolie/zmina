package cockpit

import (
	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/usage"
)

// readUIPeople reads this node's crews: a week of replies, priced and given to tasks the way usage does.
func (a *area) readUIPeople() board.People {
	return board.ReadPeople(func() []usage.Crew { return localnode.LocalCrews(a.ExtraCrew()) })
}
