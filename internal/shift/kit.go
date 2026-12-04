package shift

import (
	"fmt"
	"maps"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/kit"
)

// buildKit builds the kit of a role that has one in its dir under the crew's kits/, afresh at each start, for the
// flags its command carries (commandIn): a Claude role's plugin dir, a Codex role's thread config. A kit with a name no
// folder holds, or one naming what a start does not apply yet (Claude: hooks, MCP servers, settings; Codex: skills
// too), refuses the start: a role never starts on part of its kit, nor falls back to the namespace's set.
func (s *Shift) buildKit(r *crew.Role) error {
	if !s.Crew.KitHere(r) {
		return nil
	}

	if err := r.KitErr(); err != nil {
		return fmt.Errorf("%w (zmina kit show %s)", err, r.Name)
	}

	k := r.ResolvedKit()
	if kinds := k.Unbuilt(); len(kinds) > 0 {
		return fmt.Errorf("its kit names %s, which this zmina does not apply yet; a start without them is refused",
			strings.Join(kinds, ", "))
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
	h, err := kit.ReadCodexHome(s.Crew.CodexHomeOf(r), crew.ExpandHome("~/.agents/skills"))
	if err != nil {
		return fmt.Errorf("its kit could not be built: %w", err)
	}

	if err := kit.BuildCodex(dir, k, h); err != nil {
		return fmt.Errorf("its kit could not be built: %w", err)
	}

	return nil
}

// kitSettings is set with what a role with a kit no longer has from the namespace's user settings and zmina relies on:
// a role that bypasses permission prompts starts without the prompt asking it to confirm that.
func kitSettings(r *crew.Role, set map[string]any) map[string]any {
	out := map[string]any{}
	maps.Copy(out, set)

	if r.Bypasses() {
		out["skipDangerousModePermissionPrompt"] = true
	}

	return out
}
