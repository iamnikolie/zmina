package cmd

import (
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/reading"
	"github.com/iamnikolie/zmina/internal/cli/simulate"
)

// areas are the command areas that moved out of cmd into internal/cli/<area> (docs/cli-layers.md): each one's
// top-level commands, added to the root over the same run.
var areas = []func() []cli.Command{reading.Commands, simulate.Commands}
