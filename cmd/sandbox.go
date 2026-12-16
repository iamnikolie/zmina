package cmd

import (
	"github.com/iamnikolie/zmina/internal/cli/cockpit"
	"github.com/iamnikolie/zmina/internal/cli/working"
)

// Sandbox keeps the whole tree off this machine in a test binary that runs it (cmd's tests and the areas' integration
// tests): the daily worktree sweep's pass runs in the beat that claims it, since a spawn would start the test binary
// again, and claude is not asked whether its login holds.
func Sandbox() {
	working.SweepInBeat()
	cockpit.LoginUnread()
}
