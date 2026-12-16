package cmd

import (
	"io"

	"github.com/iamnikolie/zmina/internal/cli/cockpit"
	"github.com/iamnikolie/zmina/internal/cli/crewing"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/mesh"
)

// terminalServices only exposes roles resolved from this node's crew files, including running copies: the cockpit's own
// services, and the mesh's moves, takes and hops of crews, roles and the organization.
func (a *app) terminalServices() *mesh.TerminalServices {
	svc := cockpit.Services(a.App)
	svc.CrewPut, svc.RoleMove, svc.RoleTake, svc.OrgPut = crewing.CrewPut(a.App), a.localRoleMove, a.localRoleTake, a.localOrgPut
	svc.Space, svc.RoleHop, svc.Twin, svc.CallsFor = spaceHome{}, a.localRoleHop, a.localTwin, a.callsFor

	return svc
}

// answerServices are what this node answers on the live calls a peer keeps for it, while it calls in for its sync (mesh.Node.Answer):
// what zmina node serve answers, for a node that no peer can dial (no address).
func (a *app) answerServices() *mesh.TerminalServices {
	return (&app{App: &cli.App{Out: io.Discard, Err: io.Discard}}).terminalServices()
}
