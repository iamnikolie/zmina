package tasking

import (
	"fmt"
	"os"
	"time"

	"github.com/iamnikolie/zmina/internal/turn"
)

// checkTurnWords is what task show says of a check of task id in the crew at crewPath that waits for the machine's turn
// or holds it; empty when it does neither.
func checkTurnWords(crewPath, id string) string {
	m, err := turn.FromEnv(os.Getenv)
	if err != nil {
		return ""
	}

	st := m.Look()

	for _, h := range st.Held {
		if h.Who != nil && h.Who.Crew == crewPath && h.Who.Task == id {
			return fmt.Sprintf("check: running since %s, in the machine's test turn (slot %d)",
				h.Who.Since.Local().Format(time.TimeOnly), h.Slot)
		}
	}

	for i, w := range st.Waiting {
		if w.Crew == crewPath && w.Task == id {
			return fmt.Sprintf("check: waiting for the machine's test turn since %s, %d ahead: %s",
				w.Since.Local().Format(time.TimeOnly), len(st.Held)+i, st)
		}
	}

	return ""
}
