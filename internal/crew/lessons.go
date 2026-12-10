package crew

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// The defaults of a lessons block: the strongest model, one run a day at six, eight dollars a run and fifty a week
// at most (the owner's figure: lessons are worth it).
const (
	DefaultLessonsModel      = "opus"
	DefaultLessonsAt         = "06:00"
	DefaultLessonsBudget     = 8.0
	DefaultLessonsWeekBudget = 50.0
)

// Lessons is the crew's lessons triage. Off unless the crew file turns it on: `lessons: on`, or a block (a block
// is on unless it says enabled: false). The repository is the crew's own agentic-os, found from its agents dir;
// Repo and Branch only override that. zmina is public: nothing here spends money or pushes unless asked for.
type Lessons struct {
	On bool `yaml:"-"`
	// Repo is the instruction repository (default: the git toplevel of the crew's agents dir), Branch the branch
	// a lessons MR targets (default: its origin's default branch).
	Repo   string `yaml:"repo"`
	Branch string `yaml:"branch"`
	// At is when the daily run may start (HH:MM, the crew's clock); Model the sorting seat's model; Budget the
	// most one run may cost, in API-equivalent dollars.
	At     string  `yaml:"at"`
	Model  string  `yaml:"model"`
	Budget float64 `yaml:"budget"`
	// WeekBudget is the most the crew's runs may cost in a week (from Monday, the crew's clock).
	WeekBudget float64 `yaml:"week_budget"`
	// Deny is a file of the crew's own words (client names) no lesson may carry, one a line.
	Deny string `yaml:"deny"`
	// Enabled false turns a block off without removing it.
	Enabled *bool `yaml:"enabled"`
	// Targets name, for a role with no AGENT.md in the agents dir, the instruction file its lessons go to: a path in
	// the repository (default: the repository's AGENTS.md, else its CLAUDE.md, under a heading for the role).
	Targets map[string]string `yaml:"targets"`
	// Merge is how a lesson lands: mr (the default, empty) — one draft MR the owner merges; auto — zmina pushes the
	// lessons that passed both passes with no question and widen nothing straight onto Branch, the rest go to the MR.
	Merge string `yaml:"merge"`
	// Probation is how long a lesson zmina merged itself stays on trial (a span: 14d, 72h; default 14d): the same
	// mistake filed again meanwhile means the rule did not hold, and it goes to the owner.
	Probation string `yaml:"probation"`
	// Prune is the weekly pass that offers to take rules out of the instruction files (stale, merged with another,
	// against a newer one); off unless the block turns it on.
	Prune Prune `yaml:"prune,omitempty"`
}

// The defaults of a prune block: Monday (the week's budget is fresh), eight dollars a run, sixty rules a pass.
const (
	DefaultPruneDay    = time.Monday
	DefaultPruneBudget = 8.0
	DefaultPruneMax    = 60
)

// Prune is the weekly pruning pass of the lessons block: for each rule a lesson added (and, with Hand, each rule
// written by hand) a verdict, and the removals and merges as one draft MR the owner merges or not. `prune: on`, or a
// block (on unless enabled: false). It runs only when the lessons block itself is on.
type Prune struct {
	On bool `yaml:"-"`
	// Day is the weekday the pass may start (mon..sun, default mon), at the lessons block's at.
	Day string `yaml:"day,omitempty"`
	// Budget is the most one pass may cost; it counts against the lessons week_budget with the daily runs.
	Budget float64 `yaml:"budget,omitempty"`
	// Hand also asks about the rules nobody filed as a lesson: the hand-written ones.
	Hand bool `yaml:"hand,omitempty"`
	// Max is the most rules a pass reads, those looked at longest ago first.
	Max int `yaml:"max,omitempty"`
	// Enabled false turns a block off without removing it.
	Enabled *bool `yaml:"enabled,omitempty"`
}

// UnmarshalYAML reads on/off or a block.
func (p *Prune) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		switch strings.ToLower(strings.TrimSpace(n.Value)) {
		case "on", "true", "yes":
			*p = Prune{On: true}
		case "off", "false", "no", "":
			*p = Prune{}
		default:
			return fmt.Errorf("lessons.prune: %q: want on, off or a block", n.Value)
		}

		return nil
	case yaml.MappingNode:
		type plain Prune

		var v plain
		if err := n.Decode(&v); err != nil {
			return fmt.Errorf("lessons.prune: %w", err)
		}

		*p = Prune(v)
		p.On = p.Enabled == nil || *p.Enabled

		return nil
	}

	return fmt.Errorf("lessons.prune: want on, off or a block")
}

// MarshalYAML writes on for a plain switch, nothing when off and empty, else the block.
func (p Prune) MarshalYAML() (any, error) {
	if p.Day == "" && p.Budget == 0 && !p.Hand && p.Max == 0 && p.Enabled == nil {
		if p.On {
			return "on", nil
		}

		return nil, nil
	}

	type plain Prune

	return plain(p), nil
}

// IsZero lets omitempty leave out a prune that is off and says nothing.
func (p Prune) IsZero() bool {
	return !p.On && p.Day == "" && p.Budget == 0 && !p.Hand && p.Max == 0 && p.Enabled == nil
}

// RunDay is the weekday the pass may start.
func (p Prune) RunDay() time.Weekday {
	if d, ok := weekday(p.Day); ok {
		return d
	}

	return DefaultPruneDay
}

// RunBudget is the most one pass may cost.
func (p Prune) RunBudget() float64 {
	if p.Budget > 0 {
		return p.Budget
	}

	return DefaultPruneBudget
}

// RunMax is the most rules one pass reads.
func (p Prune) RunMax() int {
	if p.Max > 0 {
		return p.Max
	}

	return DefaultPruneMax
}

func weekday(s string) (time.Weekday, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) < 3 {
		return 0, false
	}

	for d := time.Sunday; d <= time.Saturday; d++ {
		if strings.HasPrefix(strings.ToLower(d.String()), s) {
			return d, true
		}
	}

	return 0, false
}

// DefaultLessonsProbation is how long a lesson zmina merged itself is on probation unless the crew says otherwise.
const DefaultLessonsProbation = 14 * 24 * time.Hour

// ProbationD is how long a lesson zmina merged itself stays on probation.
func (l Lessons) ProbationD() time.Duration {
	if d, err := ParseSpan(l.Probation); err == nil && strings.TrimSpace(l.Probation) != "" {
		return d
	}

	return DefaultLessonsProbation
}

// The values of lessons.merge.
const (
	LessonsMergeMR   = "mr"
	LessonsMergeAuto = "auto"
)

// AutoMerge reports whether the crew lets zmina land the lessons that need nothing of the owner.
func (l Lessons) AutoMerge() bool { return strings.TrimSpace(l.Merge) == LessonsMergeAuto }

// UnmarshalYAML reads on/off (true/false) or a block.
func (l *Lessons) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		switch strings.ToLower(strings.TrimSpace(n.Value)) {
		case "on", "true", "yes":
			*l = Lessons{On: true}
		case "off", "false", "no", "":
			*l = Lessons{}
		default:
			return fmt.Errorf("lessons: %q: want on, off or a block", n.Value)
		}

		return nil
	case yaml.MappingNode:
		type plain Lessons

		var p plain
		if err := n.Decode(&p); err != nil {
			return fmt.Errorf("lessons: %w", err)
		}

		*l = Lessons(p)
		l.On = l.Enabled == nil || *l.Enabled

		return nil
	}

	return fmt.Errorf("lessons: want on, off or a block")
}

// MarshalYAML writes on/off for a plain switch, else the block.
func (l Lessons) MarshalYAML() (any, error) {
	if l.Repo == "" && l.Branch == "" && l.At == "" && l.Model == "" && l.Budget == 0 && l.WeekBudget == 0 &&
		l.Deny == "" && l.Enabled == nil && len(l.Targets) == 0 && l.Merge == "" &&
		l.Probation == "" && l.Prune.IsZero() {
		if l.On {
			return "on", nil
		}

		return nil, nil
	}

	type plain Lessons

	return plain(l), nil
}

// RunAt is the time of day the run may start.
func (l Lessons) RunAt() (hour, minute int) {
	t, err := time.Parse("15:04", strings.TrimSpace(or(l.At, DefaultLessonsAt)))
	if err != nil {
		t, _ = time.Parse("15:04", DefaultLessonsAt)
	}

	return t.Hour(), t.Minute()
}

// RunModel is the sorting seat's model.
func (l Lessons) RunModel() string { return or(strings.TrimSpace(l.Model), DefaultLessonsModel) }

// RunBudget is the most one run may cost.
func (l Lessons) RunBudget() float64 {
	if l.Budget > 0 {
		return l.Budget
	}

	return DefaultLessonsBudget
}

// RunWeekBudget is the most a week of runs may cost.
func (l Lessons) RunWeekBudget() float64 {
	if l.WeekBudget > 0 {
		return l.WeekBudget
	}

	return DefaultLessonsWeekBudget
}

// check reports what is wrong with the block.
func (l Lessons) check() error {
	if l.At != "" {
		if _, err := time.Parse("15:04", strings.TrimSpace(l.At)); err != nil {
			return fmt.Errorf("lessons.at %q: want HH:MM", l.At)
		}
	}

	if l.Budget < 0 || l.WeekBudget < 0 {
		return fmt.Errorf("lessons.budget %v, week_budget %v: dollars above 0", l.Budget, l.WeekBudget)
	}

	if strings.TrimSpace(l.Probation) != "" {
		if _, err := ParseSpan(l.Probation); err != nil {
			return fmt.Errorf("lessons.probation: %w", err)
		}
	}

	switch strings.TrimSpace(l.Merge) {
	case "", LessonsMergeMR, LessonsMergeAuto:
	default:
		return fmt.Errorf("lessons.merge %q: mr or auto", l.Merge)
	}

	if l.Prune.Day != "" {
		if _, ok := weekday(l.Prune.Day); !ok {
			return fmt.Errorf("lessons.prune.day %q: want a weekday (mon..sun)", l.Prune.Day)
		}
	}

	if l.Prune.Budget < 0 || l.Prune.Max < 0 {
		return fmt.Errorf("lessons.prune.budget %v, max %d: above 0", l.Prune.Budget, l.Prune.Max)
	}

	for role, file := range l.Targets {
		if file != path.Clean(file) || path.IsAbs(file) || strings.HasPrefix(file, "..") || strings.ContainsAny(file, "*?[\\") ||
			!strings.HasSuffix(file, ".md") {
			return fmt.Errorf("lessons.targets.%s %q: a markdown file's path inside the repository, no .. and no pattern", role, file)
		}
	}

	return nil
}

// LessonsRepo is the crew's instruction repository as a path, found without git: lessons.repo, else the nearest
// directory at or above the agents dir (symlinks resolved) that holds a .git. Empty when there is none.
func (c *Crew) LessonsRepo() string {
	if c.Lessons.Repo != "" {
		return c.Lessons.Repo
	}

	if c.Agents == "" {
		return ""
	}

	dir := ExpandHome(c.Agents)
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}

	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}

		up := filepath.Dir(dir)
		if up == dir {
			return ""
		}

		dir = up
	}
}

// LessonFile is where the lessons of role land. A role with an AGENT.md (or AGENTS.md) in the agents dir has it: the
// answer is that file's absolute path and own is true. Any other role's file is in repo, the lessons repository: the
// crew file's lessons.targets entry for it, else the repository's AGENTS.md, else its CLAUDE.md; the answer is that
// path relative to repo and own is false.
func (c *Crew) LessonFile(role, repo string) (file string, own bool) {
	base, _, _ := strings.Cut(role, "#")

	if c.Agents != "" {
		dir := filepath.Join(ExpandHome(c.Agents), base)

		for _, name := range []string{"AGENT.md", "AGENTS.md"} {
			if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
				return filepath.Join(dir, name), true
			}
		}
	}

	return or(c.Lessons.Targets[base], SharedLessonFile(repo)), false
}

// SharedLessonFile is the file a lesson for every seat lands in, relative to repo, the lessons repository: its AGENTS.md
// when it has one, else its CLAUDE.md. It is also the file of a role with no AGENT.md and no lessons.targets entry.
func SharedLessonFile(repo string) string {
	if repo != "" {
		if _, err := os.Stat(filepath.Join(repo, "AGENTS.md")); err == nil {
			return "AGENTS.md"
		}
	}

	return "CLAUDE.md"
}
