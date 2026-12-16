package budget

import (
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/iamnikolie/zmina/internal/shift"
)

// ClaudePlanHeld says whether the Claude plan is held for the crew now: no learning or plain pass then.
func ClaudePlanHeld(a *cli.App, now time.Time) bool {
	held := false

	_ = a.ReadState(func(s *shift.Shift) error {
		held = s.PlanHeldFor(limits.PlanClaude, now)

		return nil
	})

	return held
}
