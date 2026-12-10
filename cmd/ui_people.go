package cmd

import (
	"github.com/iamnikolie/zmina/internal/board"
)

// readUIPeople reads this node's crews: a week of replies, priced and given to tasks the way usage does.
func (a *app) readUIPeople() board.People { return board.ReadPeople(uiCrews(a.extraCrew())) }
