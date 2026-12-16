package cli

import (
	"errors"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/rulework"
)

// PriorityMode is the mode the priority rule acts in: the crew file's, with on read as readRule reads it (on only when the owner's
// hand set it, and only for a kind this build acts on: priority is not one of them yet, so on reads as shadow and nothing is held back
// by the rule).
func PriorityMode(c *crew.Crew) crew.RuleMode {
	return rulework.ReadRule(c, rule.KindPriority).Mode
}

var ErrBranchForm = errors.New("--branch is the batch form of --rule accept: zmina todo decided --rule accept --branch <branch>")
