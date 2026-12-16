package cli

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/shift"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/tmux"
)

// RuleEnv is git and make as the rules run them: the merge loop's (nil RuleEnvFor: this machine's), git on the objects alone. The
// gate's done_check is told so too (GIT_NO_REPLACE_OBJECTS=1): a git it runs reads the objects as the rule's own git does.
func (a *App) RuleEnv(c *crew.Crew) loop.Env {
	var env loop.Env = NewLoopEnv(c, append(tmux.CleanEnv(os.Environ(), c.DropEnv), "GIT_NO_REPLACE_OBJECTS=1"))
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

// PriorityFor is the priority rule as this crew's beat runs it; nil when the crew file sets the kind off (the default).
func PriorityFor(c *crew.Crew) *shift.Priority {
	mode := PriorityMode(c)
	if mode == crew.RuleOff {
		return nil
	}

	return &shift.Priority{Mode: mode, Crew: CrewKeyAt(c.Path), Others: func(now time.Time) ([]rule.PriorityCrew, []string) {
		return PriorityOthers(c.Path, now)
	}}
}

// PriorityOthers is every other crew of this machine that holds a seat start now (shift.State.HoldsStart), with its rank and oldest
// waiting task, and the crews whose state could not be read. A crew file that does not load runs no beat, so it holds no start and is
// left out; so is a retired crew.
func PriorityOthers(self string, now time.Time) (held []rule.PriorityCrew, unread []string) {
	for _, uc := range LocalCrews("") {
		if SamePath(uc.Path, self) {
			continue
		}

		c, err := crew.Load(uc.Path)
		if err != nil || c.IsRetired() {
			continue
		}

		st, err := shift.Read(c.StateDir())
		if err != nil {
			unread = append(unread, fmt.Sprintf("%s: %v", uc.Key, err))

			continue
		}

		if !st.HoldsStart(now) {
			continue
		}

		id, since := shift.WaitingTask(TaskStore(c).Active(), st)
		held = append(held, rule.PriorityCrew{Crew: uc.Key, Rank: int(c.Rank), Task: id, Since: since})
	}

	return held, unread
}

var ErrBranchForm = errors.New("--branch is the batch form of --rule accept: zmina todo decided --rule accept --branch <branch>")
