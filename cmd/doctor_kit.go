package cmd

import (
	"os"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/kit"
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

// checkKitProbe is doctor's kit probe line for a crew whose Claude roles here have a kit: that --setting-sources keeps
// the namespace's own set out is Claude Code's behaviour, not its interface, so a release no probe passed on fails, as
// does one a role's probe failed on (zmina kit probe). There is no fallback: the roles start on their kit all the same.
// release is the installed Claude Code, empty when doctor could not read it. Silent for a crew with no Claude kit role.
func checkKitProbe(c *crew.Crew, release string, add func(name, level, format string, args ...any)) {
	var roles []string

	for _, n := range c.Names() {
		if r := c.Roles[n]; c.KitHere(r) && !r.IsCodex() {
			roles = append(roles, n)
		}
	}

	if len(roles) == 0 {
		return
	}

	if release == "" {
		add("kit", "warn", "could not read the Claude Code release, so whether a kit probe passed on it is not known "+
			"(see claude above)")

		return
	}

	path := c.Layout().KitProbe("claude", release)

	rec, err := kit.ReadRecord(path)
	if err != nil {
		add("kit", "fail", "Claude Code %s: the kit probe record does not read (%v): zmina kit probe", release, err)

		return
	}

	if rec == nil || len(rec.Roles) == 0 {
		add("kit", "fail", "Claude Code %s: no kit probe on this release, so a kit role is not shown to see only its kit "+
			"(zmina kit probe)", release)

		return
	}

	var passed, unprobed []string

	for _, n := range roles {
		p, ok := rec.Roles[n]

		switch {
		case !ok:
			unprobed = append(unprobed, n)
		case !p.OK:
			first := "it found what it must not"
			if len(p.Problems) > 0 {
				first = p.Problems[0]
			}

			add("kit", "fail", "Claude Code %s: the kit probe of role %s failed %s: %s (zmina kit probe %s)", release, n,
				p.At.Local().Format("2006-01-02 15:04"), first, n)
		default:
			passed = append(passed, n)
		}
	}

	others := false

	for n, p := range rec.Roles {
		if p.OK && !slices.Contains(roles, n) {
			others = true
		}
	}

	switch {
	case len(passed) == 0 && len(unprobed) == len(roles) && others:
		add("kit", "ok", "Claude Code %s: a kit probe passed on this release (none of this crew's kit roles probed yet: "+
			"zmina kit probe)", release)
	case len(passed) == 0 && len(unprobed) == len(roles):
		add("kit", "fail", "Claude Code %s: no kit probe passed on this release (zmina kit probe)", release)
	case len(passed) > 0 && len(unprobed) > 0:
		add("kit", "ok", "Claude Code %s: the kit probe passed for %s (%s not probed: zmina kit probe)", release,
			strings.Join(passed, ", "), strings.Join(unprobed, ", "))
	case len(passed) > 0:
		add("kit", "ok", "Claude Code %s: the kit probe passed for %s", release, strings.Join(passed, ", "))
	}
}
