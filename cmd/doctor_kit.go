package cmd

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/codex"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/peer"
	"github.com/iamnikolie/zmina/internal/shift"
)

// checkKits is doctor's kit line: a name no folder of kit_from holds fails, naming the role, the kind and the name, as
// does a hooks, MCP server, settings or Codex agent file that is not well formed; a name more than one folder holds, a folder that
// is not there, a settings key two of a kit's settings set and one zmina sets itself (zmina's wins) are warnings; the
// keys of the namespace's user settings a Claude kit role no longer gets are listed. Silent for a crew with no kit.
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
	dropped := map[string][]string{} // the user settings keys a kit role no longer gets, joined: the roles

	s := &shift.Shift{Crew: c, Peer: peer.Inbox{}, CodexInbox: codex.Inbox{}, Self: self(), State: shift.NewState()}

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

		k := r.ResolvedKit()

		if kinds := k.Unbuilt(); len(kinds) > 0 {
			failed = true

			add("kit", "fail", "role %s: kit names %s, which this zmina does not apply to a Codex role yet: its start is "+
				"refused", n, strings.Join(kinds, ", "))
		}

		for _, e := range k.Clashes() {
			add("kit", "warn", "role %s: kit %s %s is in %s and %s; %s gives it (the first in kit_from)", n, e.Kind, e.Name,
				e.From, strings.Join(e.Also, ", "), e.From)
		}

		if err := k.Check(); err != nil {
			failed = true

			for _, line := range strings.Split(err.Error(), "\n") {
				add("kit", "fail", "role %s: %s: its start is refused", n, line)
			}
		}

		if r.IsCodex() {
			continue
		}

		if _, _, overlaps, err := k.Settings(); err == nil {
			for _, o := range overlaps {
				add("kit", "warn", "role %s: kit settings %s all set %s; %s gives it (the last in the kit)", n,
					strings.Join(o.By, ", "), o.Key, o.By[len(o.By)-1])
			}
		}

		for _, c := range s.KitSettingsClashes(r) {
			add("kit", "warn", "role %s: kit settings %s sets %s, which zmina sets itself: zmina's is the one it starts with",
				n, c.Fragment, c.Key)
		}

		if keys, err := s.KitDroppedUserKeys(r); err != nil {
			add("kit", "warn", "role %s: the namespace's user settings could not be read: %v", n, err)
		} else if len(keys) > 0 {
			dropped[strings.Join(keys, ", ")] = append(dropped[strings.Join(keys, ", ")], n)
		}
	}

	for _, keys := range slices.Sorted(maps.Keys(dropped)) {
		add("kit", "ok", "role(s) %s no longer get these keys of %s, as they start on their kit: %s (a kit settings "+
			"entry gives one back)", strings.Join(dropped[keys], ", "), filepath.Join(c.Namespace, "settings.json"), keys)
	}

	switch {
	case roles == 0:
		add("kit", "ok", "kit_from set, no role here has a kit")
	case !failed:
		add("kit", "ok", "%d role(s) with a kit, every name found (zmina kit show <role>)", roles)
	}
}
