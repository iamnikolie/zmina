package doctor

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/antigravity"
	"github.com/iamnikolie/zmina/internal/codex"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/kit"
	"github.com/iamnikolie/zmina/internal/peer"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// CheckKits is doctor's kit line: a name no folder of kit_from holds fails, naming the role, the kind and the name, as
// does a hooks, MCP server, settings or Codex agent file that is not well formed; a name more than one folder holds, a folder that
// is not there, a settings key two of a kit's settings set and one zmina sets itself (zmina's wins) are warnings; the
// keys of the namespace's user settings a Claude kit role no longer gets are listed. Silent for a crew with no kit.
func CheckKits(c *crew.Crew, add func(name, level, format string, args ...any)) {
	if len(c.KitFrom) == 0 && c.KitBase == nil {
		return
	}

	for _, r := range c.KitRoots() {
		if st, err := os.Stat(r.Dir); err != nil || !st.IsDir() {
			add("kit", "warn", "kit_from %s: %s is not a directory", r.As, r.Dir)
		}
	}

	roles, failed := 0, false
	dropped := map[string][]string{}  // the user settings keys a kit role no longer gets, joined: the roles
	replaced := map[string][]string{} // the user settings keys a kit role gets with another value, joined: the roles

	s := &shift.Shift{Crew: c, Peer: peer.Inbox{}, CodexInbox: codex.Inbox{}, AntigravityInbox: antigravity.Inbox{}, Self: self(), State: shift.NewState()}
	codexDirs := map[string][]string{} // a dir Codex or Antigravity kit roles start in: the roles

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

			add("kit", "fail", "role %s: kit names %s, which this zmina does not apply to %s role yet: its start is "+
				"refused", n, strings.Join(kinds, ", "), crew.RuntimeArticle(crew.RoleRuntime(r)))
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

		if r.IsBridge() {
			if !bridgeKitDir(c, n, r, k, codexDirs, add) {
				failed = true
			}

			// What the kit switches off is read at each start: a Codex home whose hooks.json or config.toml does not
			// read would leave hooks running that the kit cannot switch off, so the start is refused.
			if r.IsCodex() {
				if _, err := s.CodexKitHome(r); err != nil {
					failed = true

					add("kit", "fail", "role %s: %v: its start is refused", n, err)
				}
			}

			continue
		}

		if _, _, overlaps, err := k.Settings(); err == nil {
			for _, o := range overlaps {
				add("kit", "warn", "role %s: kit settings %s all set %s; %s gives it (the last in the kit)", n,
					strings.Join(o.By, ", "), o.Key, o.By[len(o.By)-1])
			}
		}

		for _, c := range s.KitSettingsClashes(r) {
			if c.Over != "" {
				add("kit", "warn", "role %s: kit settings %s sets %s, which would go around zmina's %s (output_cap): "+
					"its start leaves it out", n, c.Fragment, c.Key, c.Over)

				continue
			}

			add("kit", "warn", "role %s: kit settings %s sets %s, which zmina sets itself: zmina's is the one it starts with",
				n, c.Fragment, c.Key)
		}

		if gone, other, err := s.KitUserKeys(r); err != nil {
			add("kit", "warn", "role %s: the namespace's user settings could not be read: %v", n, err)
		} else {
			if len(gone) > 0 {
				dropped[strings.Join(gone, ", ")] = append(dropped[strings.Join(gone, ", ")], n)
			}

			if len(other) > 0 {
				replaced[strings.Join(other, ", ")] = append(replaced[strings.Join(other, ", ")], n)
			}
		}
	}

	for _, keys := range slices.Sorted(maps.Keys(dropped)) {
		add("kit", "ok", "role(s) %s no longer get these keys of %s, as they start on their kit: %s (a kit settings "+
			"entry gives one back)", strings.Join(dropped[keys], ", "), filepath.Join(c.Namespace, "settings.json"), keys)
	}

	for _, keys := range slices.Sorted(maps.Keys(replaced)) {
		add("kit", "ok", "role(s) %s get these keys of %s with another value, their kit's or zmina's: %s",
			strings.Join(replaced[keys], ", "), filepath.Join(c.Namespace, "settings.json"), keys)
	}

	for _, dir := range slices.Sorted(maps.Keys(codexDirs)) {
		if who := codexDirs[dir]; len(who) > 1 {
			add("kit", "warn", "roles %s are Codex or Antigravity roles with a kit that start in one dir, %s: each start links its own "+
				"kit skills into %s and takes the other's away", strings.Join(who, ", "), dir, worktree.AgentSkills)
		}
	}

	switch {
	case roles == 0:
		add("kit", "ok", "kit_from set, no role here has a kit")
	case !failed:
		add("kit", "ok", "%d role(s) with a kit, every name found (zmina kit show <role>)", roles)
	}
}

// bridgeKitDir is doctor's look at the dir a Codex or Antigravity kit role starts in (its own, the crew file's dir:): a skill of its kit
// the dir's own .agents/skills holds (a folder, a file, a link zmina did not make) wins over the kit's, a warning; a
// kit with skills and a dir whose .agents or .agents/skills is a link or no folder (worktree.CheckSkillsFolder) fails,
// as its start is refused, and it says false. The dir is counted in dirs, to warn of roles that share one.
func bridgeKitDir(c *crew.Crew, name string, r *crew.Role, k kit.Kit, dirs map[string][]string,
	add func(name, level, format string, args ...any)) bool {
	if r.Dir == "" {
		return true
	}

	key := r.Dir
	if real, err := filepath.EvalSymlinks(r.Dir); err == nil {
		key = real
	}

	dirs[key] = append(dirs[key], name)

	var names []string
	for _, e := range k.Of(kit.Skills) {
		names = append(names, filepath.Base(e.Path))
	}

	if len(names) > 0 {
		if err := worktree.CheckSkillsFolder(r.Dir); err != nil {
			add("kit", "fail", "role %s: %v: its start is refused", name, err)

			return false
		}
	}

	for _, n := range worktree.ForeignSkills(r.Dir, c.Layout().Kits(), names) {
		add("kit", "warn", "role %s: %s is the dir's own, not zmina's link: it wins over the kit's skill %s", name,
			filepath.Join(r.Dir, worktree.AgentSkills, n), n)
	}

	return true
}

// CheckKitProbe is doctor's kit probe line for a crew whose Claude roles here have a kit: that --setting-sources keeps
// the namespace's own set out is Claude Code's behaviour, not its interface, so a release no probe passed on fails, as
// does one a role's probe failed on (zmina kit probe). There is no fallback: the roles start on their kit all the same.
// release is the installed Claude Code, empty when doctor could not read it. Silent for a crew with no Claude kit role.
func CheckKitProbe(c *crew.Crew, release string, add func(name, level, format string, args ...any)) {
	var roles []string

	for _, n := range c.Names() {
		if r := c.Roles[n]; c.KitHere(r) && r.IsClaude() {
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
