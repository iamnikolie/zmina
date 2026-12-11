package crew

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// Holder is the record of which node holds a roaming role (roam: true): the one node of its place that runs it now. Epoch
// rises by one with each hop, so of two records the higher epoch is the later; Hop is the id of the hop that made it, empty
// before the first. A node keeps it in roam/<role>.json next to the crew file, written under the crew lock and atomically.
type Holder struct {
	Node  string `json:"holder"`
	Epoch int64  `json:"epoch"`
	Hop   string `json:"hop,omitempty"`
}

// hopRe is what a hop id may be: it is told to peers and printed, so a plain word.
var hopRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)

// CheckHolder says what is wrong with a record read from a file or told by a peer: a node name that is no node's name, a
// negative epoch, a hop id that is not a plain word.
func CheckHolder(h Holder) error {
	switch {
	case !nodeNameRe.MatchString(h.Node):
		return fmt.Errorf("holder %q is no node's name", h.Node)
	case h.Epoch < 0:
		return fmt.Errorf("epoch %d is below 0", h.Epoch)
	case h.Hop != "" && !hopRe.MatchString(h.Hop):
		return fmt.Errorf("hop %q is not a plain id", h.Hop)
	}

	return nil
}

// Roam is the holder record of a roaming role.
func (l Layout) Roam(role string) string { return filepath.Join(l.Dir, "roam", role+".json") }

// ReadHolder reads the role's holder record: ok false when there is none. One that does not read, or says what no record
// may, is an error.
func ReadHolder(l Layout, role string) (h Holder, ok bool, err error) {
	raw, err := os.ReadFile(l.Roam(role))
	if errors.Is(err, os.ErrNotExist) {
		return Holder{}, false, nil
	}

	if err != nil {
		return Holder{}, false, err
	}

	if err := json.Unmarshal(raw, &h); err != nil {
		return Holder{}, false, fmt.Errorf("%s: %w", l.Roam(role), err)
	}

	if err := CheckHolder(h); err != nil {
		return Holder{}, false, fmt.Errorf("%s: %w", l.Roam(role), err)
	}

	return h, true, nil
}

// WriteHolder puts the role's holder record in place atomically. The caller holds the crew lock and read the record under
// it (shift's FlipHolder and AdoptHolder): an atomic rename is not a lock.
func WriteHolder(l Layout, role string, h Holder) error {
	if err := CheckHolder(h); err != nil {
		return err
	}

	raw, err := json.Marshal(h)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(l.Roam(role)), 0o700); err != nil {
		return err
	}

	return fsx.WriteFile(l.Roam(role), append(raw, '\n'), 0o600)
}

// Roams reports whether the role is a roaming one here: roam: true, taken by the load (roamRefusal said nothing of it).
func (c *Crew) Roams(r *Role) bool {
	if r == nil {
		return false
	}

	_, ok := c.holders[r.Name]

	return ok
}

// Roaming are the roaming roles, in the crew's order.
func (c *Crew) Roaming() []string {
	var out []string

	for _, name := range c.Names() {
		if c.Roams(c.Roles[name]) {
			out = append(out, name)
		}
	}

	return out
}

// HolderOf is the holder of a roaming role as this node's record says, the first node of its place before any record; a
// zero Holder for a role that does not roam, and one with no node when the record does not read or names a node its place
// does not list (the load warned of it): such a role runs on no node until the record is mended.
func (c *Crew) HolderOf(r *Role) Holder {
	if r == nil {
		return Holder{}
	}

	return c.holders[r.Name]
}

// SetHolder is what this crew, as loaded, takes as the role's holder once a record was written under the lock (shift's
// FlipHolder and AdoptHolder): the rest of the command reads the new one.
func (c *Crew) SetHolder(role string, h Holder) {
	if _, ok := c.holders[role]; ok {
		c.holders[role] = h
	}
}

// FirstHolder is who holds a roaming role before any record: the first node of its place the file lists.
func (c *Crew) FirstHolder(r *Role) string {
	for _, n := range c.PlacesOf(r) {
		if c.HasNode(n) {
			return n
		}
	}

	return ""
}

// MayHold reports whether node is one a roaming role may run on: a node of the file its place lists. The place is the
// owner's consent to a hop.
func (c *Crew) MayHold(r *Role, node string) bool {
	return c.Roams(r) && c.HasNode(node) && slices.Contains(c.PlacesOf(r), node)
}

// roamRefusal says why a role's roam: true is not taken, "" when it is. Taken, the role runs on one node of its place at a
// time; refused, the key is ignored and the place means what it always did (a copy on each node it lists).
func (c *Crew) roamRefusal(r *Role) string {
	var distinct []string

	for _, n := range c.PlacesOf(r) {
		if c.HasNode(n) && !slices.Contains(distinct, n) {
			distinct = append(distinct, n)
		}
	}

	switch {
	case !c.Spread():
		return "roam: has no meaning without nodes:"
	case r.Name == c.Dispatcher:
		return "the dispatcher runs on home and on every node that holds a role; it does not roam"
	case r.Temp():
		return "a temporary role is this node's alone; it does not roam"
	case r.Instances > 1:
		return fmt.Sprintf("a pool (instances: %d) splits its work over copies; only a role of one conversation roams", r.Instances)
	case r.Runtime != "claude":
		return fmt.Sprintf("runtime %s: only a claude role roams for now (its conversation is what a hop carries)", r.Runtime)
	case len(distinct) < 2:
		return "its place lists fewer than two nodes of the file, so there is nowhere to roam to"
	}

	return ""
}

// roam takes the roam: true of each role that may roam and reads its holder record, and says, as warnings, what it refused
// and why: a key it cannot honour is never silently taken. A crew with no role that says roam: true reads nothing.
func (c *Crew) roam() []string {
	var warnings []string

	for _, name := range c.roleNames() {
		r := c.Roles[name]
		if r == nil || !r.Roam {
			continue
		}

		if why := c.roamRefusal(r); why != "" {
			warnings = append(warnings, fmt.Sprintf("role %s: roam: true is ignored: %s", name, why))

			continue
		}

		if c.holders == nil {
			c.holders = map[string]Holder{}
		}

		h, ok, err := ReadHolder(c.Layout(), name)

		switch {
		case err != nil:
			// Fail closed: which node holds it is not known, and guessing could start it on two.
			warnings = append(warnings, fmt.Sprintf("role %s roams, but its holder record does not read (%v): it runs on no node "+
				"here until the record is mended or removed", name, err))

			h = Holder{}
		case !ok:
			h = Holder{Node: c.FirstHolder(r)}
		case !slices.Contains(c.PlacesOf(r), h.Node) || !c.HasNode(h.Node):
			warnings = append(warnings, fmt.Sprintf("role %s roams, but its holder record names %s, which its place (%s) does not "+
				"list: it runs on no node here until a hop or the place settles it", name, h.Node, strings.Join(c.PlacesOf(r), ", ")))

			h = Holder{Epoch: h.Epoch, Hop: h.Hop}
		}

		c.holders[name] = h
	}

	return warnings
}

// HasOf is what node has, as the crew file says under nodes.<node>.has: this node's own as it loaded, another node's read
// from its entry. "" when the file says nothing of it.
func (c *Crew) HasOf(node string) string {
	if node == c.Here {
		return strings.TrimSpace(c.Has)
	}

	n, ok := c.Nodes[node]
	if !ok || n.Kind != yaml.MappingNode {
		return ""
	}

	for i := 0; i+1 < len(n.Content); i += 2 {
		if k, v := n.Content[i], n.Content[i+1]; k.Value == "has" && v.Kind == yaml.ScalarNode {
			return strings.TrimSpace(v.Value)
		}
	}

	return ""
}
