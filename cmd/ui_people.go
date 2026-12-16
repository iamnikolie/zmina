package cmd

import (
	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/usage"
)

// readUIPeople reads this node's crews: a week of replies, priced and given to tasks the way usage does.
func (a *app) readUIPeople() board.People {
	return board.ReadPeople(func() []usage.Crew { return cli.LocalCrews(a.extraCrew()) })
}
