package ruling

import (
	"github.com/iamnikolie/zmina/internal/host"
	"github.com/iamnikolie/zmina/internal/rulework"
)

// The seat rule's facts (one more instance of a role with instances:), gathered by zmina: the role and its instances: from the
// crew file, rules.seat.max, the tasks queued at its busy instances from the ledger, the host's memory (Linux: MemAvailable, full
// pressure and the resident memory of every live seat; macOS: the pressure level and the starts the start guard held), and the
// role's plan against its pace line and checkpoint share. Nothing is started: the rule only judges.

// hostForRules is the host the rules read (a.RuleHost, nil: this machine).
func (a *area) hostForRules() rulework.RuleHost {
	if a.RuleHost != nil {
		return *a.RuleHost
	}

	return rulework.RuleHost{Figures: host.Figures, RSS: host.RSS}
}
