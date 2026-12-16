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

// Each registry contributes command factories and callbacks to every fresh root.
var areas = []*cli.Registry{
	reading.Area(),
	simulate.Area(),
	learning.Area(),
	checkup.Area(),
	spending.Area(),
	ruling.Area(),
	working.Area(),
	running.Area(),
	asking.Area(),
	tasking.Area(),
	showing.Area(),
	cockpit.Area(),
	shifting.Area(),
	crewing.Area(),
	messaging.Area(),
	meshing.Area(),
}

// composition is what cmd gathers from the areas besides their commands: their beats and doctor checks by name, their
// parts of the services this node answers and of each new shift.
var composition = cli.Gather(areas...)
