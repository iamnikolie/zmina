package crew

import (
	"fmt"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/iamnikolie/zmina/internal/org"
)

// The defaults of a learn block: the weekly pass on Mondays at seven, on the strongest model, four dollars a week
// at most.
const (
	DefaultLearnModel      = "opus"
	DefaultLearnAt         = "07:00"
	DefaultLearnWeekBudget = 4.0
)

// Learn is zmina's count of its own shifts. Off unless the crew file turns it on: `learn: on` counts every crew of
// this user on this node once a day, with no model; a block may add the weekly pass (weekly: on), one model run
// over what rose. A block is on unless it says enabled: false. One crew of a node is enough to carry it.
type Learn struct {
	On bool `yaml:"-"`
	// Weekly runs the weekly pass from this crew: on Mondays at At (HH:MM, the crew's clock), on Model, under
	// WeekBudget API-equivalent dollars a week.
	Weekly     OnOff   `yaml:"weekly,omitempty"`
	At         string  `yaml:"at,omitempty"`
	Model      string  `yaml:"model,omitempty"`
	WeekBudget float64 `yaml:"week_budget,omitempty"`
	// Peers asks the mesh's nodes for their counts in the weekly pass.
	Peers OnOff `yaml:"peers,omitempty"`
	// Repo is a checkout of zmina's source the weekly pass may read (default: the project zmina's repo).
	Repo string `yaml:"repo,omitempty"`
	// Retro is the organization whose local weekly retrospective the carrier archives.
	Retro string `yaml:"retro,omitempty"`
	// Enabled false turns a block off without removing it.
	Enabled *bool `yaml:"enabled,omitempty"`
}

// UnmarshalYAML reads on/off (true/false) or a block.
func (l *Learn) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		switch strings.ToLower(strings.TrimSpace(n.Value)) {
		case "on", "true", "yes":
			*l = Learn{On: true}
		case "off", "false", "no", "":
			*l = Learn{}
		default:
			return fmt.Errorf("learn: %q: want on, off or a block", n.Value)
		}

		return nil
	case yaml.MappingNode:
		type plain Learn

		var p plain
		if err := n.Decode(&p); err != nil {
			return fmt.Errorf("learn: %w", err)
		}

		*l = Learn(p)
		l.On = l.Enabled == nil || *l.Enabled

		return nil
	}

	return fmt.Errorf("learn: want on, off or a block")
}

// MarshalYAML writes on/off for a plain switch, else the block.
func (l Learn) MarshalYAML() (any, error) {
	if !bool(l.Weekly) && l.At == "" && l.Model == "" && l.WeekBudget == 0 && !bool(l.Peers) && l.Repo == "" &&
		l.Enabled == nil && l.Retro == "" {
		if l.On {
			return "on", nil
		}

		return nil, nil
	}

	type plain Learn

	return plain(l), nil
}

// WeeklyOn is the weekly pass turned on from this crew.
func (l Learn) WeeklyOn() bool { return l.On && bool(l.Weekly) }

// RunAt is the time of Monday the weekly pass may start.
func (l Learn) RunAt() (hour, minute int) {
	t, err := time.Parse("15:04", strings.TrimSpace(or(l.At, DefaultLearnAt)))
	if err != nil {
		t, _ = time.Parse("15:04", DefaultLearnAt)
	}

	return t.Hour(), t.Minute()
}

// RunModel is the weekly pass's model.
func (l Learn) RunModel() string { return or(strings.TrimSpace(l.Model), DefaultLearnModel) }

// RunWeekBudget is the most a week's pass may cost.
func (l Learn) RunWeekBudget() float64 {
	if l.WeekBudget > 0 {
		return l.WeekBudget
	}

	return DefaultLearnWeekBudget
}

// check reports what is wrong with the block.
func (l Learn) check() error {
	if l.Retro != "" && !org.ValidName(l.Retro) {
		return fmt.Errorf("learn.retro %q: want an organization or crew name", l.Retro)
	}
	if l.At != "" {
		if _, err := time.Parse("15:04", strings.TrimSpace(l.At)); err != nil {
			return fmt.Errorf("learn.at %q: want HH:MM", l.At)
		}
	}

	if l.WeekBudget < 0 {
		return fmt.Errorf("learn.week_budget %v: dollars above 0", l.WeekBudget)
	}

	return nil
}
