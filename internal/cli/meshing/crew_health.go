package meshing

import (
	"context"
	"slices"
	"time"

	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/peercli"
)

// freshStanding asks the far node how its crews stand when what this node holds is old (its own ticker keeps it fresh
// otherwise): one session. It reports false when that failed, so the caller does not wait for a dead peer twice.
func (a *area) freshStanding(ctx context.Context, me *mesh.Node, to mesh.Address) bool {
	p := peercli.PeerOf(me, to.Node)
	if to.Node == me.Name || len(p.Addrs) == 0 || time.Since(p.CrewsAt) <= localnode.SeenWithin {
		return true
	}

	me.CrewLines = a.crewLinesFrom()
	me.OrgLines = true
	ss := me.Sync(ctx, mesh.Exec{}, []mesh.Discovery{mesh.Book{Node: me}}, a.deliverFrom(), to.Node, peerTimeout, 0, time.Now)

	return !slices.ContainsFunc(ss, func(s mesh.Session) bool { return s.Err != nil })
}
