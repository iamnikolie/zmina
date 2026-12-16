package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/iamnikolie/zmina/internal/shift"
)

// PluginVoice is the plugin an answer is given through (--by): empty when none is named. The name must be a plugin of the
// crew file and ZMINA_PLUGIN must say it too, which the plugin's own run does: so an answer is never taken for a plugin's by
// a mistake. ZMINA_PLUGIN is no proof of who is speaking: any process can set it. So the run must also be one ownerHand
// passes: no role, and no Codex session a crew of the node could own (a seat's tool that sets ZMINA_PLUGIN itself is refused,
// over whichever crew it works); a plugin's own run, from the ticker or a plain terminal, carries neither. A plugin is trusted
// with the owner's voice and must itself check who is talking to it.
func (a *App) PluginVoice(s *shift.Shift, by string) (string, error) {
	by = strings.TrimSpace(by)
	if by == "" {
		return "", nil
	}

	if _, ok := s.Crew.PluginNamed(by); !ok {
		return "", fmt.Errorf("--by %s: the crew file has no plugin of that name", by)
	}

	if os.Getenv("ZMINA_PLUGIN") != by {
		return "", fmt.Errorf("--by %s: only a plugin's own run answers in its voice; ZMINA_PLUGIN=%s is not set", by, by)
	}

	// A role is never a plugin: whatever a role's environment says, it does not speak with the owner's voice.
	if role := os.Getenv("ZMINA_ROLE"); role != "" {
		return "", fmt.Errorf("--by %s: a role (%s) does not answer in a plugin's voice", by, role)
	}

	if err := a.OwnerHandIn(s, "an answer in plugin "+by+"'s voice"); err != nil {
		return "", fmt.Errorf("--by %s: %w", by, err)
	}

	return by, nil
}
