package cmd

import (
	"os"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
)

// checkKits is doctor's kit line: a name no folder of kit_from holds fails, naming the role, the kind and the name; a
// name more than one folder holds, and a folder that is not there, are warnings. Silent for a crew with no kit.
func checkKits(c *crew.Crew, add func(name, level, format string, args ...any)) {
	if len(c.KitFrom) == 0 && c.KitBase == nil {
		return
	}

	for _, r := range c.KitRoots() {
		if st, err := os.Stat(r.Dir); err != nil || !st.IsDir() {
			add("kit", "warn", "kit_from %s: %s is not a directory", r.As, r.Dir)
		}
	}

	roles, failed := 0, false

	for _, n := range c.Names() {
		r := c.Roles[n]
		if !c.KitHere(r) {
			continue
		}

		roles++

		if err := r.KitErr(); err != nil {
			failed = true

			for _, m := range r.ResolvedKit().Missing {
				add("kit", "fail", "role %s: kit %s %s: in no folder of kit_from", n, m.Kind, m.Name)
			}
		}

		if kinds := r.ResolvedKit().Unbuilt(); !r.IsCodex() && len(kinds) > 0 {
			failed = true

			add("kit", "fail", "role %s: kit names %s, which this zmina does not apply yet: its start is refused", n,
				strings.Join(kinds, ", "))
		}

		for _, e := range r.ResolvedKit().Clashes() {
			add("kit", "warn", "role %s: kit %s %s is in %s and %s; %s gives it (the first in kit_from)", n, e.Kind, e.Name,
				e.From, strings.Join(e.Also, ", "), e.From)
		}
	}

	switch {
	case roles == 0:
		add("kit", "ok", "kit_from set, no role here has a kit")
	case !failed:
		add("kit", "ok", "%d role(s) with a kit, every name found (zmina kit show <role>)", roles)
	}
}
