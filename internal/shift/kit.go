package shift

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/codex"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/kit"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// buildKit builds the kit of a role that has one in its dir under the crew's kits/, afresh at each start, for the
// flags its command carries (commandIn): a Claude role's plugin dir, a Codex role's thread config and skill links (the
// start links them into its dir: linkKitSkills). A kit with a name no folder holds, a hooks, MCP server or settings
// file that is not well formed, a key the kit rule refuses (kit.Kit.Refused), or a Codex kit naming what its start
// does not apply yet (MCP servers, settings), refuses the start: a role never starts on part of its kit, nor falls
// back to the namespace's set.
func (s *Shift) buildKit(r *crew.Role) error {
	if !s.Crew.KitHere(r) {
		return nil
	}

	if err := r.KitErr(); err != nil {
		return fmt.Errorf("%w (zmina kit show %s)", err, r.Name)
	}

	k := r.ResolvedKit()
	if kinds := k.Unbuilt(); len(kinds) > 0 {
		return fmt.Errorf("its kit names %s, which this zmina does not apply to a Codex role yet; a start without "+
			"them is refused", strings.Join(kinds, ", "))
	}

	dir := s.Crew.Layout().Kit(r.Name)
	if r.IsCodex() {
		return s.buildCodexKit(r, dir, k)
	}

	if err := kit.Build(dir, k); err != nil {
		return fmt.Errorf("its kit could not be built: %w", err)
	}

	return nil
}

// buildCodexKit builds a Codex role's kit into dir: its thread config switches off by name what the role's Codex home
// (the shared daemon's too: the bridge reaches the daemon of its own CODEX_HOME) and the user's ~/.agents/skills
// would give its thread, read afresh at each start.
func (s *Shift) buildCodexKit(r *crew.Role, dir string, k kit.Kit) error {
	h, err := s.CodexKitHome(r)
	if err != nil {
		return fmt.Errorf("its kit could not be built: %w", err)
	}

	if err := kit.BuildCodex(dir, k, h); err != nil {
		return fmt.Errorf("its kit could not be built: %w", err)
	}

	return nil
}

// codexAdminSkills is the admin skills root a Codex role's kit switches off too (kit.CodexAdminSkills); a test points it
// at a fixture.
var codexAdminSkills = kit.CodexAdminSkills

// linkKitSkills links a Codex role's kit skills (built by buildKit) into dir/.agents/skills, the dir its session starts
// in (its own, or a task's worktree), and takes zmina's links of skills its kit no longer names away there; in a git
// checkout their paths go into zmina's block of the repo's info/exclude first. An entry of the dir's own with a kit
// skill's name wins and is logged (kit-skill-kept). A role without a kit here, or a Claude one, writes nothing.
func (s *Shift) linkKitSkills(r *crew.Role, dir string) error {
	if !r.IsCodex() || !s.Crew.KitHere(r) {
		return nil
	}

	skills := map[string]string{}
	for _, e := range r.ResolvedKit().Of(kit.Skills) {
		base := filepath.Base(e.Path)
		skills[base] = filepath.Join(s.Crew.Layout().Kit(r.Name), kit.Skills, base)
	}

	l, err := worktree.LinkSkills(dir, s.Crew.Layout().Kits(), skills)
	if err != nil {
		return fmt.Errorf("its kit skills could not be linked into %s: %w", dir, err)
	}

	for _, n := range l.Kept {
		s.log(r.Name, "kit-skill-kept", "", fmt.Sprintf("%s holds a skill %s of its own: it wins over the kit's",
			filepath.Join(dir, worktree.AgentSkills), n))
	}

	if len(l.Removed) > 0 {
		s.log(r.Name, "kit-skill-unlinked", "", fmt.Sprintf("%s: %s, no longer in its kit",
			filepath.Join(dir, worktree.AgentSkills), strings.Join(l.Removed, ", ")))
	}

	return nil
}

// CodexKitHome is what a Codex role's kit switches off, read now from its Codex home, the user's ~/.agents/skills and
// the admin skills root (kit.ReadCodexHome), with the hook groups its profile gives its thread before the kit's. A Codex home whose
// config.toml or hooks.json cannot be read, or a profile that cannot, is an error: the role does not start with what
// its kit cannot switch off (doctor and kit show say so too).
func (s *Shift) CodexKitHome(r *crew.Role) (kit.CodexHome, error) {
	home := s.Crew.CodexHomeOf(r)

	h, err := kit.ReadCodexHome(home, crew.ExpandHome("~/.agents/skills"), codexAdminSkills)
	if err != nil {
		return kit.CodexHome{}, err
	}

	profile, err := codex.LoadProfile(home, r.Profile)
	if err != nil {
		return kit.CodexHome{}, err
	}

	if hooks, ok := profile["hooks"].(map[string]any); ok {
		for event, groups := range hooks {
			n := 0

			switch list := groups.(type) {
			case []any:
				n = len(list)
			case []map[string]any:
				n = len(list)
			}

			if n > 0 && event != "state" {
				if h.Profile == nil {
					h.Profile = map[string]int{}
				}

				h.Profile[event] = n
			}
		}
	}

	return h, nil
}

// startSettings is zmina's --settings for a Claude role started in dir, nil when it starts without one: a role whose
// lines go to its own channel gets zmina's hooks and status line tap (inboundSettings); a role with a kit, whose start
// reads no user settings, gets them in any case with the status line tap (the owner's own status line runs on it),
// with its kit's settings under them (withKit); any other role gets the crew file's settings for it, if any.
func (s *Shift) startSettings(r *crew.Role, dir string) map[string]any {
	set := s.zminaSettings(r, dir)
	if set != nil && s.Crew.KitHere(r) {
		set = withKit(r, set)
	}

	return set
}

// zminaSettings is startSettings without the kit's settings: what zmina itself sets.
func (s *Shift) zminaSettings(r *crew.Role, dir string) map[string]any {
	if s.inbound(r) {
		return s.inboundSettings(r.Name, dir)
	}

	set := r.Settings()
	if !s.Crew.KitHere(r) {
		if len(set) == 0 {
			return nil
		}

		return set
	}

	// A role whose lines are typed gets no hooks of zmina's, but without its user settings it would lose the
	// owner's status line: the tap runs it, and records the limits as for every other role.
	if base := s.hookBase(); base != "" {
		set["statusLine"] = s.tapStatusLine(r.Name, base, dir)
	}

	kitOwn(r, set)

	return set
}

// kitOwn sets in zmina's settings what a role with a kit no longer has from the namespace's user settings and zmina
// relies on: a role that bypasses permission prompts starts without the prompt asking it to confirm that.
func kitOwn(r *crew.Role, set map[string]any) {
	if r.Bypasses() {
		set["skipDangerousModePermissionPrompt"] = true
	}
}

// withKit is zmina's settings over the role's kit's: a key both set is zmina's (KitSettingsClashes). A settings
// fragment that is not well formed, or sets a key the kit rule refuses (kit.Kit.Refused), refused the start (buildKit),
// so here it only adds nothing: no refused key ever reaches a start's --settings. The rule is held to the very values
// copied (kit.RefusedSettings of this read), so a fragment changed after an earlier check cannot slip one in.
func withKit(r *crew.Role, own map[string]any) map[string]any {
	out := map[string]any{}

	k := r.ResolvedKit()
	if frag, err := kitSettings(k); err == nil && len(kit.RefusedSettings(frag)) == 0 && k.Refused() == nil {
		maps.Copy(out, frag)
	}

	maps.Copy(out, own)

	return out
}

// kitSettings reads a kit's settings fragments merged, for a start to copy; a test replaces it to give that read other
// contents than the files had at an earlier check.
var kitSettings = func(k kit.Kit) (map[string]any, error) {
	values, _, _, err := k.Settings()

	return values, err
}

// KitClash is a key a role's kit settings set that zmina's own --settings sets to another value: zmina's is the one
// the role starts with.
type KitClash struct {
	Key string
	// Fragment is the kit settings entry that sets it.
	Fragment string
}

// KitSettingsClashes are the keys the role's kit settings set that zmina's own --settings, for a start in the role's
// own dir, sets to another value; in key order. None for a role without a kit here or whose settings do not read.
func (s *Shift) KitSettingsClashes(r *crew.Role) []KitClash {
	if r.IsCodex() || !s.Crew.KitHere(r) {
		return nil
	}

	frag, by, _, err := r.ResolvedKit().Settings()
	if err != nil {
		return nil
	}

	own := s.zminaSettings(r, "")

	var out []KitClash

	for _, key := range slices.Sorted(maps.Keys(frag)) {
		if v, ok := own[key]; ok && !reflect.DeepEqual(v, frag[key]) {
			out = append(out, KitClash{Key: key, Fragment: by[key]})
		}
	}

	return out
}

// KitUserKeys are the keys of the namespace's user settings (settings.json) a Claude role with a kit no longer gets as
// they are there, in order. Dropped: its start reads no user settings, so every key its --settings does not set
// (startSettings) is gone, and hooks always (the namespace's own hook commands never run in it; zmina's and the kit's
// are others). Replaced: a key its --settings sets, from the kit or zmina, to another value. The status line counts as
// kept when zmina's tap runs it, as the tap runs the owner's. None without a kit here, or without a settings.json to read.
func (s *Shift) KitUserKeys(r *crew.Role) (dropped, replaced []string, err error) {
	if r.IsCodex() || !s.Crew.KitHere(r) {
		return nil, nil, nil
	}

	raw, err := os.ReadFile(filepath.Join(s.Crew.Namespace, "settings.json"))
	if os.IsNotExist(err) {
		return nil, nil, nil
	} else if err != nil {
		return nil, nil, err
	}

	var user map[string]any
	if err := json.Unmarshal(raw, &user); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", filepath.Join(s.Crew.Namespace, "settings.json"), err)
	}

	set := s.startSettings(r, "")

	for _, key := range slices.Sorted(maps.Keys(user)) {
		v, kept := set[key]

		switch {
		case !kept || key == "hooks":
			dropped = append(dropped, key)
		case key != "statusLine" && !reflect.DeepEqual(v, user[key]):
			replaced = append(replaced, key)
		}
	}

	return dropped, replaced, nil
}
