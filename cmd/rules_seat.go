package cmd

import (
	"github.com/iamnikolie/zmina/internal/host"
	"github.com/iamnikolie/zmina/internal/rulework"
)

// The seat rule's facts (one more instance of a role with instances:), gathered by zmina: the role and its instances: from the
// crew file, rules.seat.max, the tasks queued at its busy instances from the ledger, the host's memory (Linux: MemAvailable, full
// pressure and the resident memory of every live seat; macOS: the pressure level and the starts the start guard held), and the
// role's plan against its pace line and checkpoint share. Nothing is started: the rule only judges.

// hostForRules is the host the rules read (a.ruleHost, nil: this machine).
func (a *app) hostForRules() rulework.RuleHost {
	if a.ruleHost != nil {
		return *a.ruleHost
	}

	return rulework.RuleHost{Figures: host.Figures, RSS: host.RSS}
}
