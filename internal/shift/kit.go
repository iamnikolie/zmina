package shift

import (
	"fmt"
	"maps"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/kit"
)

// buildKit builds the kit of a Claude role that has one in its dir under the crew's kits/, afresh at each start, for
// the flags its command carries (commandIn). A kit with a name no folder holds, or one naming what a start does not
// apply yet (hooks, MCP servers, settings), refuses the start: a role never starts on part of its kit, nor falls back
// to the namespace's set.
func (s *Shift) buildKit(r *crew.Role) error {
	if r.IsCodex() || !s.Crew.KitHere(r) {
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

	if err := kit.Build(s.Crew.Layout().Kit(r.Name), k); err != nil {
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
