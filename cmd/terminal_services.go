package cmd

import (
	"github.com/iamnikolie/zmina/internal/cli/cockpit"
	"github.com/iamnikolie/zmina/internal/cli/crewing"
	"github.com/iamnikolie/zmina/internal/cli/meshing"

	"github.com/iamnikolie/zmina/internal/mesh"
)

// terminalServices only exposes roles resolved from this node's crew files, including running copies: the cockpit's own
// services, and the mesh's moves, takes and hops of crews, roles and the organization.
func (a *app) terminalServices() *mesh.TerminalServices {
	svc := cockpit.Services(a.App)
	svc.CrewPut = crewing.CrewPut(a.App)
	meshing.AddServices(a.App, svc)

	return svc
}
