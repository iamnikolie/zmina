package checkup

import (
	"errors"
	"time"

	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/peercli"
)

// checkNode is doctor's look at this machine's node: where its certificate stands (a warning from 30 days before it
// runs out, a failure after, a warning while it has no expiry), whether its key was revoked, the revocation list it
// holds and, on the owner's node, the peers' certificates that need renewing. A machine that is not a node says
// nothing.
func (a *area) checkNode(add func(name, level, format string, args ...any)) {
	me, err := localnode.Open()

	switch {
	case errors.Is(err, mesh.ErrNoNode):
		return
	case err != nil:
		add("node", "warn", "%v", err)

		return
	}

	now := time.Now()

	level, text := peercli.CertLine(me.Cert, now)
	add("node", level, "%s: certificate %s", me.Name, text)

	list, err := me.Revocations()
	if err != nil {
		add("node", "warn", "the revocation list does not read: %v", err)

		return
	}

	if list.Version > 0 {
		add("node", "ok", "revocation list version %d: %d keys revoked", list.Version, len(list.Revoked))
	}

	if list.Has(me.Cert.Key) {
		add("node", "fail", "this node's key was revoked by its owner: it opens no session")
	}

	peers, _ := me.Peers()

	// A crew of another node whose ticker has gone silent: nothing there tells anyone, and its seats may be dead since.
	for _, p := range peers {
		for _, h := range p.Crews {
			if d := h.Silent(p.CrewsAt, now); d > 0 {
				add("node", "warn", "%s/%s: %s%s (a ticker that died, or a node out of reach; zmina node ls)", p.Name, h.Crew,
					mesh.SilentWords(d), localnode.SeenAgo(p.CrewsAt, now))
			}
		}
	}

	// Lines that wait to leave and will not by themselves: for a node that is not in the book, or one long out of reach.
	if out, err := me.Outbox(); err == nil {
		stuck := map[string]int{}

		var order []string

		for _, e := range out {
			if why := mesh.Stuck(e, me.Name, peers, now); why != "" {
				if stuck[why] == 0 {
					order = append(order, why)
				}

				stuck[why]++
			}
		}

		for _, why := range order {
			add("node", "warn", "%d line(s) wait in the outbox and will not leave: %s (zmina node ls shows them; zmina node drop --to <node> drops them)",
				stuck[why], why)
		}
	}

	if !me.IsOwner() {
		return
	}

	for _, p := range peers {
		if p.Cert == nil {
			continue
		}

		if state, _ := p.Cert.State(now); state == mesh.CertExpiring || state == mesh.CertExpired {
			level, text := peercli.CertLine(*p.Cert, now)
			add("node", level, "%s: certificate %s", p.Name, text)
		}
	}
}
