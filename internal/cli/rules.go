package cli

import (
	"errors"
	"os"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/loophost"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/tmux"
)

// RuleEnv is git and make as the rules run them: the merge loop's (nil RuleEnvFor: this machine's), git on the objects alone. The
// gate's done_check is told so too (GIT_NO_REPLACE_OBJECTS=1): a git it runs reads the objects as the rule's own git does.
func (a *App) RuleEnv(c *crew.Crew) loop.Env {
	var env loop.Env = loophost.New(c, append(tmux.CleanEnv(os.Environ(), c.DropEnv), "GIT_NO_REPLACE_OBJECTS=1"))
	if a.RuleEnvFor != nil {
		env = a.RuleEnvFor(c)
	}

	if dc, ok := env.(rulework.DoneChecker); ok {
		return struct {
			rulework.NoReplace
			rulework.DoneChecker
		}{rulework.NoReplace{Env: env}, dc}
	}

	return rulework.NoReplace{Env: env}
}

// PriorityMode is the mode the priority rule acts in: the crew file's, with on read as readRule reads it (on only when the owner's
// hand set it, and only for a kind this build acts on: priority is not one of them yet, so on reads as shadow and nothing is held back
// by the rule).
func PriorityMode(c *crew.Crew) crew.RuleMode {
	return rulework.ReadRule(c, rule.KindPriority).Mode
}

var ErrBranchForm = errors.New("--branch is the batch form of --rule accept: zmina todo decided --rule accept --branch <branch>")
