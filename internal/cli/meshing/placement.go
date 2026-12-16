package meshing

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/move"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/twin"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/usage"
)

// placementNote is one thing placement has to say of a crew whose file declares nodes: for doctor (with its level) and
// zmina node ls (the text). Header notes say how the crew is spread; the rest are what to look at.
type placementNote struct {
	Level  string
	Text   string
	Header bool
}

// placementNotes says how a crew whose file declares nodes: stands: how it is spread, whether this node's file is the one
// its peers hold, which roles no node holds, and which roles are up on two nodes. local is how this node tells the crew
// (its sum and the roles it has up); peers are the nodes met, each with what it last told. up are the roles of the crew
// up on this node by its own state, which says more than the hello when it is not yet told; nil when not known. A crew
// that is not spread has nothing to say.
func placementNotes(c *crew.Crew, local mesh.CrewHealth, peers []mesh.Peer, up []string) []placementNote {
	if !c.Spread() {
		return nil
	}

	var out []placementNote

	add := func(level, format string, args ...any) {
		out = append(out, placementNote{Level: level, Text: fmt.Sprintf(format, args...)})
	}

	out = append(out, placementNote{Level: "ok", Header: true, Text: spreadLine(c)})

	switch {
	case c.Here == "":
		add("fail", "this machine's node name cannot be read (~/.zmina/mesh/node.json: zmina node init), so it runs nothing of this crew: "+
			"not a role, the dispatcher or a job of the crew")
	case !c.HasNode(c.Here):
		add("warn", "this node (%s) is not one of nodes: (%s), and a node's name is matched exactly: it runs nothing of this crew, "+
			"not a role, the dispatcher or a job of the crew", c.Here, strings.Join(c.NodeNames(), ", "))
	}

	for _, name := range c.Unplaced() {
		add("warn", "%s is held by no node: its place (%s) names none of nodes: (%s)", name, c.WhereIs(c.Roles[name]),
			strings.Join(c.NodeNames(), ", "))
	}

	out = append(out, roamNotes(c, local.Crew, peers)...)
	out = append(out, twinNotes(c, peers, time.Now())...)
	out = append(out, seatFolderNotes(c, time.Now())...)

	for _, name := range up {
		if r, ok := c.Roles[name]; ok && !c.PlacedHere(r) {
			add("warn", "%s is up on this node, but the crew file places it on %s: zmina down %s here, or fix its place in the "+
				"file on every node", name, c.WhereIs(r), name)
		}
	}

	var same, differs, silent []string

	held := local.Held
	if up != nil {
		held = up
	}

	heard := map[string]bool{}
	met := map[string]bool{}

	for _, p := range peers {
		// Only the nodes the file lists are this crew's: another peer's crew of the same name (two default crews) is another crew.
		if !c.HasNode(p.Name) || p.Name == c.Here {
			continue
		}

		met[p.Name] = p.Cert != nil

		for _, h := range p.Crews {
			if h.Crew != local.Crew {
				continue
			}

			heard[p.Name] = true

			switch h.Sum {
			case "":
				silent = append(silent, p.Name)
			case local.Sum:
				same = append(same, p.Name)
			default:
				differs = append(differs, p.Name)
			}

			for _, role := range h.Held {
				// A role placed on both nodes runs a copy on each: that is no double run.
				if r := c.Roles[role]; r != nil && c.PlacedHere(r) && c.PlacedOn(r, p.Name) {
					continue
				}

				if role != c.Dispatcher && slices.Contains(held, role) {
					add("warn", "%s is up on this node and on %s: one role on two nodes; zmina down it on the one the file "+
						"does not place it on", role, p.Name)
				}
			}
		}
	}

	if len(same) > 0 {
		add("ok", "in sync with %s", strings.Join(same, ", "))
	}

	if len(differs) > 0 {
		add("warn", "differs from %s: the file is not the same on every node; zmina crew pull <node> says which roles and keys "+
			"differ, then take one file to every node (crew pull --write here, crew push there)", strings.Join(differs, ", "))
	}

	if len(silent) > 0 {
		add("warn", "%s tells no sum for this crew: an older zmina that reads no nodes:, or a file that declares none; "+
			"it may run every role", strings.Join(silent, ", "))
	}

	// A node the file lists and that has said nothing of this crew: never met, or met and not running a crew of this name.
	for _, n := range c.NodeNames() {
		switch {
		case n == c.Here || heard[n]:
		case met[n]:
			add("warn", "no word from %s about this crew: it runs no crew of this name yet (zmina crew push %s --create), or tells "+
				"nothing of its crews", n, n)
		default:
			add("warn", "no word from %s: this node has not met it (zmina node ls; zmina node peer add or enroll)", n)
		}
	}

	return out
}

// roamNotes say, for each roaming role, which node holds it as this node's record says, and what the crew's other nodes told
// of it that differs: a later record (taken at the next beat) or another holder at the same epoch.
func roamNotes(c *crew.Crew, key string, peers []mesh.Peer) []placementNote {
	var out []placementNote

	for _, name := range c.Roaming() {
		r := c.Roles[name]
		h := c.HolderOf(r)

		if h.Node == "" {
			out = append(out, placementNote{Level: "warn", Text: fmt.Sprintf("%s roams over %s, and no node holds it: its holder "+
				"record does not read, or names a node its place does not list (zmina doctor's load warnings say which)", name,
				strings.Join(c.PlacesOf(r), ", "))})

			continue
		}

		line := fmt.Sprintf("%s roams over %s: held by %s (epoch %d", name, strings.Join(c.PlacesOf(r), ", "), h.Node, h.Epoch)
		if h.Hop != "" {
			line += ", hop " + h.Hop
		}

		out = append(out, placementNote{Level: "ok", Text: line + ")"})

		for _, p := range peers {
			if !c.HasNode(p.Name) || p.Name == c.Here {
				continue
			}

			for _, ch := range p.Crews {
				if ch.Crew != key {
					continue
				}

				for _, t := range ch.Roam {
					switch {
					case t.Role != name:
					case t.Epoch > h.Epoch:
						out = append(out, placementNote{Level: "warn", Text: fmt.Sprintf("%s tells %s is held by %s at epoch %d, "+
							"later than this node's: the ticker takes it at its next beat", p.Name, name, t.Holder, t.Epoch)})
					case t.Epoch == h.Epoch && t.Holder != h.Node:
						out = append(out, placementNote{Level: "warn", Text: fmt.Sprintf("%s tells %s is held by %s at epoch %d, "+
							"this node says %s: the next hop settles it", p.Name, name, t.Holder, t.Epoch, h.Node)})
					}
				}
			}
		}
	}

	return out
}

// twinWaitWarn is how long an entry of a twin's stream may wait for a node before doctor warns of it: a node that answers takes
// it at once, or at the next beat.
const twinWaitWarn = 10 * time.Minute

// twinNotes say, for each twin role, the nodes its copies run on, and for each other node of its place what of this node's stream
// waits for it past twinWaitWarn: a node that is away, or whose zmina takes no twin's stream, or one with no address (in peers, the
// address book) that has not called in.
func twinNotes(c *crew.Crew, peers []mesh.Peer, now time.Time) []placementNote {
	var out []placementNote

	for _, name := range c.Twinned() {
		r := c.Roles[name]
		line := fmt.Sprintf("%s is a twin: a copy on each of %s, sharing their turns", name, strings.Join(c.PlacesOf(r), ", "))

		if len(c.TwinPeers(r)) == 0 {
			line += " (none on this node)"
		}

		out = append(out, placementNote{Level: "ok", Text: line})

		if len(c.TwinPeers(r)) > 0 {
			out = append(out, twinSeedNote(c, r))
		}

		for _, node := range c.TwinPeers(r) {
			n, oldest, err := twin.Waiting(c.Layout(), name, node)

			switch {
			case err != nil:
				out = append(out, placementNote{Level: "warn", Text: fmt.Sprintf("%s's stream for %s does not read: %v", name, node, err)})
			case n > 0 && now.Sub(oldest) > twinWaitWarn && mesh.CallsIn(peers, node):
				out = append(out, placementNote{Level: "warn", Text: fmt.Sprintf("%s of %s's stream wait for %s to call in since %s: it has "+
					"no address, and takes them at its next sync with this node (it is off or asleep)",
					txt.Plural(n, "1 entry", fmt.Sprintf("%d entries", n)), name, node, oldest.In(c.Location()).Format("Jan 2 15:04"))})
			case n > 0 && now.Sub(oldest) > twinWaitWarn:
				out = append(out, placementNote{Level: "warn", Text: fmt.Sprintf("%s of %s's stream wait for %s since %s: it is away, "+
					"or its zmina takes no twin's stream (update it); the ticker sends them when it answers",
					txt.Plural(n, "1 entry", fmt.Sprintf("%d entries", n)), name, node, oldest.In(c.Location()).Format("Jan 2 15:04"))})
			}
		}
	}

	return out
}

// spreadLine is how the crew file spreads the crew, from this node's side.
func spreadLine(c *crew.Crew) string {
	var parts []string

	for _, n := range c.NodeNames() {
		var roles []string

		for _, name := range c.Names() {
			if name != c.Dispatcher && c.PlacedOn(c.Roles[name], n) {
				roles = append(roles, name)
			}
		}

		word := n
		if n == c.Home {
			word += " (home)"
		}

		if len(roles) > 0 {
			word += ": " + strings.Join(roles, ", ")
		}

		parts = append(parts, word)
	}

	line := "nodes: " + strings.Join(parts, " · ")
	if c.Here != "" {
		line += " · this node: " + c.Here
	}

	return line
}

// checkPlacement is doctor's look at a crew whose file declares nodes:.
func (a *area) checkPlacement(c *crew.Crew, st *shift.State, add func(name, level, format string, args ...any)) {
	if !c.Spread() {
		// A move journal left in a crew that declares no nodes holds its role down, and only --abort ends it.
		for _, name := range c.Names() {
			if j, ok, err := move.Open(c.Layout(), name); err != nil {
				add("placement", "fail", "the move journal of %s does not read, so the role is not started: %v", name, err)
			} else if ok {
				add("placement", "fail", "%s has a move journal (%s to %s) but this crew's file declares no nodes:, so it cannot go on and the role is held down: zmina seat move %s %s --abort %s",
					name, j.ID, j.To, name, j.To, j.ID)
			}
		}

		return
	}

	local, ok := localnode.HealthOf(usage.Crew{Key: a.CrewKey(), Path: c.Path})
	if !ok {
		// A state that does not read keeps no health, not the file's sum.
		local = mesh.CrewHealth{Crew: a.CrewKey(), TickAge: -1, Sum: c.Sum()}
	}

	var peers []mesh.Peer

	if me, err := localnode.Open(); err == nil {
		peers, _ = me.Peers()
	}

	var up []string

	if st != nil {
		up = []string{}

		for _, name := range c.Names() {
			if rs := st.Roles[name]; name != c.Dispatcher && rs != nil && rs.Up {
				up = append(up, name)
			}
		}
	}

	for _, n := range placementNotes(c, local, peers, up) {
		add("placement", n.Level, "%s", n.Text)
	}

	// A move that is open: its role is held down on this node until it ends, so it is said where the owner looks.
	for _, name := range c.Names() {
		if j, ok, err := move.Open(c.Layout(), name); err != nil {
			add("placement", "fail", "the move journal of %s does not read, so the role is not started: %v", name, err)
		} else if ok && j.IsHop() {
			wait := ""
			if w := j.Waiting(time.Now()); w != "" {
				wait = fmt.Sprintf("; it %s: %s has no address, and the hop goes on at its next sync with this node", w, j.To)
			}

			add("placement", "warn", "%s is hopping to %s (%s, %s)%s: zmina seat hop %s %s --resume %s takes it on, --abort %s calls it off",
				name, j.To, j.ID, j.Phase, wait, name, j.To, j.ID, j.ID)
		} else if ok {
			add("placement", "warn", "%s has a move to %s open (%s, %s): zmina seat move %s %s --resume %s finishes it, --abort %s calls it off",
				name, j.To, j.ID, j.Phase, name, j.To, j.ID, j.ID)
		}
	}

	// A take of a move that was cut short on this node: the next take of it, or the abort, takes away what it made.
	for _, name := range c.Names() {
		if m, ok, err := move.OpenTaking(c.Layout(), name); err != nil {
			add("placement", "fail", "the marker of a take of %s does not read: %v", name, err)
		} else if ok {
			add("placement", "warn", "a take of %s from %s (%s) is running or was cut short on this node: zmina seat move %s %s --resume %s takes it again, --abort %s takes away what it made",
				name, m.From, m.ID, name, c.Here, m.ID, m.ID)
		}
	}

	for _, d := range move.Drives(c.Layout()) {
		add("placement", "warn", "this node drives the move %s of %s from %s to %s: its ticker takes it on each beat; zmina seat move %s %s --resume %s",
			d.ID, d.Role, d.From, d.To, d.Role, d.To, d.ID)
	}
}

// nodeLsPlacement are the lines zmina node ls adds for each crew of this node whose file declares nodes:.
func nodeLsPlacement(files map[string]string, health []mesh.CrewHealth, peers []mesh.Peer) []string {
	var out []string

	for _, key := range slices.Sorted(maps.Keys(files)) {
		c, err := crew.Load(files[key])
		if err != nil || !c.Spread() {
			continue
		}

		i := slices.IndexFunc(health, func(h mesh.CrewHealth) bool { return h.Crew == key })
		if i < 0 {
			continue
		}

		for _, n := range placementNotes(c, health[i], peers, health[i].Held) {
			if !n.Header {
				out = append(out, fmt.Sprintf("  %s: %s", key, n.Text))
			}
		}
	}

	return out
}
