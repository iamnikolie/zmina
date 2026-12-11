package todoanswer

import (
	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
)

func askStore(c *crew.Crew) *asks.Store {
	return &asks.Store{Dir: c.Layout().Asks(), Rename: c.Canonical}
}

func taskStore(c *crew.Crew) *task.Store {
	return &task.Store{Dir: c.Layout().Tasks(), Rename: c.Canonical}
}

func laterStore(c *crew.Crew) *later.Store {
	return &later.Store{Dir: c.Layout().Later()}
}

func workStore(c *crew.Crew) *work.Store {
	return &work.Store{Dir: c.Layout().Works()}
}
