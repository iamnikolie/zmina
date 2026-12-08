package shift

import (
	"encoding/json"
	"strings"
)

// roleSettings is the settings a role starts with in its own dir, as JSON (inboundSettings, with its kit's under them).
func (s *Shift) roleSettings(name string) string { return s.roleSettingsIn(name, "") }

// roleSettingsIn is roleSettings for a session that starts in dir (a task's worktree); empty is the role's own dir.
// A role with a kit has its kit's settings under zmina's own (withKit).
func (s *Shift) roleSettingsIn(name, dir string) string {
	settings := s.inboundSettings(name, dir)

	role, _, _ := strings.Cut(name, "#")
	if r, ok := s.Crew.Roles[role]; ok && !r.IsCodex() && s.Crew.KitHere(r) {
		settings, _ = withKit(r, settings)
	}

	raw, _ := json.Marshal(settings)

	return string(raw)
}
