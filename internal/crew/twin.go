package crew

import (
	"fmt"
	"path/filepath"
	"slices"
)

// A twin role (twin: true) runs a copy on each node of its place, as any role placed on a list does, and its copies behave as one
// agent: each turn a copy ends becomes an entry of the role's stream, kept on its node and carried to the other nodes of the place,
// and each copy is told, in its hooks, what the others did since it last looked. Nothing of the stream ever starts a turn.

// Twins reports whether the role is a twin here: twin: true, taken by the load (twinRefusal said nothing of it).
func (c *Crew) Twins(r *Role) bool {
	return r != nil && c.twins[r.Name]
}

// Twinned are the twin roles, in the crew's order.
func (c *Crew) Twinned() []string {
	var out []string

	for _, name := range c.Names() {
		if c.Twins(c.Roles[name]) {
			out = append(out, name)
		}
	}

	return out
}

// TwinPeers are the other nodes of a twin role's place, the ones its stream goes to from this node, in the file's order: none for
// a role that is no twin, or that this node runs no copy of.
func (c *Crew) TwinPeers(r *Role) []string {
	if !c.Twins(r) || !slices.Contains(c.PlacesOf(r), c.Here) {
		return nil
	}

	var out []string

	for _, n := range c.distinctPlaces(r) {
		if n != c.Here {
			out = append(out, n)
		}
	}

	return out
}

// distinctPlaces are the nodes of the role's place the file lists, each once, in the file's order.
func (c *Crew) distinctPlaces(r *Role) []string {
	var out []string

	for _, n := range c.PlacesOf(r) {
		if c.HasNode(n) && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}

	return out
}

// twinRefusal says why a role's twin: true is not taken, "" when it is. Taken, its copies share a stream of their turns; refused,
// the key is ignored and the place means what it always did (a copy on each node it lists, each on its own).
func (c *Crew) twinRefusal(r *Role) string {
	switch {
	case !c.Spread():
		return "twin: has no meaning without nodes:"
	case r.Name == c.Dispatcher:
		return "the dispatcher runs on home and on every node that holds a role, each for its own node; it has no twin"
	case r.Temp():
		return "a temporary role is this node's alone; it has no twin"
	case r.Instances > 1:
		return fmt.Sprintf("a pool (instances: %d) splits its work over copies; only a role of one conversation a node has a twin", r.Instances)
	case r.Runtime != "claude":
		return fmt.Sprintf("runtime %s: only a claude role has a twin for now (its hooks carry the stream)", r.Runtime)
	case r.Roam:
		return "roam: true runs one copy at a time, and a twin is a copy on each node: the two exclude each other"
	case len(c.distinctPlaces(r)) < 2:
		return "its place lists fewer than two nodes of the file, so there is no other copy to be a twin of"
	case c.DeliveryFor(r) != DeliveryNative:
		return "its lines are typed (delivery: tmux, or args with their own --settings): a twin's stream is read and told by the " +
			"hooks zmina gives only a role on its own channel"
	}

	return ""
}

// twin takes the twin: true of each role that may have one, and says, as warnings, what it refused and why: a key it cannot honour
// is never silently taken. It reads and writes nothing.
func (c *Crew) twin() []string {
	var warnings []string

	for _, name := range c.roleNames() {
		r := c.Roles[name]
		if r == nil || !r.Twin {
			continue
		}

		if why := c.twinRefusal(r); why != "" {
			warnings = append(warnings, fmt.Sprintf("role %s: twin: true is ignored: %s", name, why))

			continue
		}

		if c.twins == nil {
			c.twins = map[string]bool{}
		}

		c.twins[name] = true
	}

	return warnings
}

// Twin is where a node keeps the streams of its twin roles: next to the crew file.
func (l Layout) Twin() string { return filepath.Join(l.Dir, "twin") }

// TwinLog is the role's own stream on this node: an entry a line, append only, the turns its copy here ended.
func (l Layout) TwinLog(role string) string { return filepath.Join(l.Twin(), role+".jsonl") }

// TwinFrom is the stream the role's copy on node sent this node, deduped by entry id.
func (l Layout) TwinFrom(role, node string) string {
	return filepath.Join(l.Twin(), role+".from-"+node+".jsonl")
}

// TwinSent is, for each other node of the role's place, the last entry of the role's stream it took.
func (l Layout) TwinSent(role string) string { return filepath.Join(l.Twin(), role+".sent.json") }

// TwinSeen is, for each conversation of the role's copy here, the last entry of each twin's stream it was told.
func (l Layout) TwinSeen(role string) string { return filepath.Join(l.Twin(), role+".seen.json") }

// TwinLock is the lock every read-modify-write of the role's stream files takes.
func (l Layout) TwinLock(role string) string { return filepath.Join(l.Twin(), role+".lock") }

// TwinMemory is the role's auto memory folder on this node (autoMemoryDirectory), shared with its twins file by file.
func (l Layout) TwinMemory(role string) string { return filepath.Join(l.Twin(), role+".memory") }

// TwinMemorySums is, for each file of the role's memory folder, the sum of the version its twins and it last agreed on.
func (l Layout) TwinMemorySums(role string) string {
	return filepath.Join(l.Twin(), role+".memory.json")
}

// TwinSpool holds the role's own entries a hook could not append while another step held the lock: a file each, taken into the
// stream by the next step that holds it.
func (l Layout) TwinSpool(role string) string { return filepath.Join(l.Twin(), role+".spool") }
