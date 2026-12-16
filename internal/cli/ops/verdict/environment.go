package verdict

import (
	"os"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/loophost"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/tmux"
)

// RuleEnv is git and make as the rules run them: the merge loop's (nil RuleEnvFor: this machine's), git on the objects alone. The
// gate's done_check is told so too (GIT_NO_REPLACE_OBJECTS=1): a git it runs reads the objects as the rule's own git does.
func RuleEnv(a *cli.App, c *crew.Crew) loop.Env {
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
