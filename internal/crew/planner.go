package crew

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// The role texts zmina ships: a role with builtin: <name> runs it (zmina skill <name> prints it).
const (
	BuiltinPlanner  = "planner"
	BuiltinDev      = "dev"
	BuiltinReviewer = "reviewer"
)

// Builtins are the role texts zmina ships, the values a role's builtin: may name.
var Builtins = []string{BuiltinPlanner, BuiltinDev, BuiltinReviewer}

// The planner's values when the crew file's planner: block leaves them out.
const (
	DefaultPlannerSlice    = "about an hour of one seat's work, one behaviour, useful merged alone"
	DefaultPlannerSpecs    = "specs"
	DefaultPlannerAnswerBy = "18:00"
)

// Planner is the crew's planner: block, the values the built-in planner works by; each may be left out.
type Planner struct {
	// Slice says, in free text, how big one task may be.
	Slice string `yaml:"slice"`
	// Specs is the directory the planner writes its specs to; a relative one is in the crew file's directory.
	Specs string `yaml:"specs"`
	// AnswerBy is the local time (HH:MM, the crew's clock) by which an owner's question is answered.
	AnswerBy string `yaml:"answer_by"`
}

// PlannerSlice is how big one task of the planner may be.
func (c *Crew) PlannerSlice() string {
	if c.Planner != nil && strings.TrimSpace(c.Planner.Slice) != "" {
		return strings.TrimSpace(c.Planner.Slice)
	}

	return DefaultPlannerSlice
}

// PlannerSpecs is the directory the planner writes its specs to, an absolute path: <crew dir>/specs by default.
func (c *Crew) PlannerSpecs() string {
	dir := DefaultPlannerSpecs
	if c.Planner != nil && strings.TrimSpace(c.Planner.Specs) != "" {
		dir = strings.TrimSpace(c.Planner.Specs)
	}

	return anchor(filepath.Dir(c.Path), ExpandHome(dir))
}

// PlannerAnswerBy is the local time, HH:MM, by which the planner's questions to the owner are answered.
func (c *Crew) PlannerAnswerBy() string {
	if c.Planner != nil && strings.TrimSpace(c.Planner.AnswerBy) != "" {
		return strings.TrimSpace(c.Planner.AnswerBy)
	}

	return DefaultPlannerAnswerBy
}

// builtinBoot is the start line of role r whose own start line is own: with no builtin:, own alone (the role's own
// text); with one, the built-in text's start line, then own when there is one (mixed: the shipped text first, the
// crew's own after it, and the crew's wins where they differ).
func (c *Crew) builtinBoot(r *Role, own string) string {
	var start string

	switch r.Builtin {
	case BuiltinPlanner:
		start = c.plannerBoot()
	case BuiltinDev, BuiltinReviewer:
		start = "run zmina skill " + r.Builtin + " and work by the rules it prints"
	default:
		return own
	}

	if own = strings.TrimSpace(own); own == "" {
		return start
	}

	return start + "; then, this crew's own instructions, which win where they differ: " + own
}

// plannerBoot is the start line of a role with builtin: planner. It runs the shipped text and gives the crew's values
// on the same line: the slice on one line, the specs directory as an absolute path.
func (c *Crew) plannerBoot() string {
	return fmt.Sprintf("run zmina skill planner and work by the text it prints; this crew's values: slice: %s; "+
		"specs: %s; answer_by: %s", strings.Join(strings.Fields(c.PlannerSlice()), " "), c.PlannerSpecs(),
		c.PlannerAnswerBy())
}

// plannerUnused is the warning for a planner: block that no role uses (no role has builtin: planner), so a
// forgotten activation is seen; empty when there is no block or a role uses it.
func (c *Crew) plannerUnused() string {
	if c.Planner == nil {
		return ""
	}

	for _, r := range c.Roles {
		if r != nil && r.Builtin == BuiltinPlanner {
			return ""
		}
	}

	return "planner: is set but no role has builtin: planner, so nothing uses it"
}

// check reports what is wrong with the block.
func (p *Planner) check() error {
	if p == nil {
		return nil
	}

	if at := strings.TrimSpace(p.AnswerBy); at != "" {
		if _, err := time.Parse("15:04", at); err != nil {
			return fmt.Errorf("planner.answer_by %q: a local time HH:MM, such as %s", p.AnswerBy, DefaultPlannerAnswerBy)
		}
	}

	return nil
}

// checkBuiltin reports a role's builtin: that names no text zmina ships.
func checkBuiltin(v string) error {
	if v == "" || slices.Contains(Builtins, v) {
		return nil
	}

	return fmt.Errorf("builtin %q: zmina ships no such role text; known: %s", v, strings.Join(Builtins, ", "))
}
