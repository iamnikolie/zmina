package cmd

import (
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/asking"
	"github.com/iamnikolie/zmina/internal/cli/checkup"
	"github.com/iamnikolie/zmina/internal/cli/cockpit"
	"github.com/iamnikolie/zmina/internal/cli/crewing"
	"github.com/iamnikolie/zmina/internal/cli/learning"
	"github.com/iamnikolie/zmina/internal/cli/meshing"
	"github.com/iamnikolie/zmina/internal/cli/messaging"
	"github.com/iamnikolie/zmina/internal/cli/reading"
	"github.com/iamnikolie/zmina/internal/cli/ruling"
	"github.com/iamnikolie/zmina/internal/cli/running"
	"github.com/iamnikolie/zmina/internal/cli/shifting"
	"github.com/iamnikolie/zmina/internal/cli/showing"
	"github.com/iamnikolie/zmina/internal/cli/simulate"
	"github.com/iamnikolie/zmina/internal/cli/spending"
	"github.com/iamnikolie/zmina/internal/cli/tasking"
	"github.com/iamnikolie/zmina/internal/cli/working"
)

// areas are the command areas that moved out of cmd into internal/cli/<area> (docs/cli-layers.md): each one's
// commands, added to the root over the same run, and its work for the ticker's beat.
var areas = []*cli.Registry{reading.Area(), simulate.Area(), learning.Area(), checkup.Area(), spending.Area(), ruling.Area(), working.Area(), running.Area(), asking.Area(), tasking.Area(), showing.Area(), cockpit.Area(), shifting.Area(), crewing.Area(), messaging.Area(), meshing.Area()}

// composition is what cmd gathers from the areas besides their commands: their beats and doctor checks by name, their
// parts of the services this node answers and of each new shift.
var composition = cli.Gather(areas...)
