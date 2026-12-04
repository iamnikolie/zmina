package crew

import (
	"fmt"
	"strconv"
	"strings"
)

// checkWas checks every role's old names (was:) and keeps them, old name to role: an old name is written as a role name
// is, is no role of the crew and no other role's old name, and is not the role's own. A crew without was: keeps none.
func (c *Crew) checkWas() error {
	c.was = nil

	for _, name := range c.Names() {
		for _, old := range c.Roles[name].Was {
			switch prev, taken := c.was[old]; {
			case !roleRe.MatchString(old):
				return fmt.Errorf("role %s: was %q: an old name is written as a role name, a lowercase word joined by dashes", name, old)
			case old == name:
				return fmt.Errorf("role %s: was %q: a role is not its own old name", name, old)
			case c.Roles[old] != nil:
				return fmt.Errorf("role %s: was %q: %s is a role of this crew; an old name belongs to no role", name, old, old)
			case taken && prev == name:
				return fmt.Errorf("role %s: was %q is listed twice", name, old)
			case taken:
				return fmt.Errorf("role %s: was %q is already role %s's old name", name, old, prev)
			}

			if c.was == nil {
				c.was = map[string]string{}
			}

			c.was[old] = name
		}
	}

	return nil
}

// Was is every role's old names, old name to role: a copy, nil when no role has one.
func (c *Crew) Was() map[string]string {
	if len(c.was) == 0 {
		return nil
	}

	out := make(map[string]string, len(c.was))
	for old, name := range c.was {
		out[old] = name
	}

	return out
}

// Canonical is the name a role's old name stands for now: an old name (or an instance of one, old#2) is the role's name
// (role#2); any other name is itself.
func (c *Crew) Canonical(name string) string { return Rename(c.was, name) }

// Rename is name under was (old name to role): an old name is its role's name, an instance of one (old#2) the role's
// instance (role#2), any other name itself. It is Canonical for a store that keeps the map and not the crew.
func Rename(was map[string]string, name string) string {
	if len(was) == 0 || name == "" {
		return name
	}

	if to, ok := was[name]; ok {
		return to
	}

	base, n, ok := strings.Cut(name, "#")
	if !ok {
		return name
	}

	if _, err := strconv.Atoi(n); err != nil {
		return name
	}

	if to, ok := was[base]; ok {
		return to + "#" + n
	}

	return name
}
