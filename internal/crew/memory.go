package crew

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// The memory pass's defaults: how often it may run on one memory, the index size past which it runs, its model and
// what one run may spend.
const (
	DefaultMemoryEvery  = 7 * 24 * time.Hour
	DefaultMemoryMax    = 3_000
	DefaultMemoryModel  = "opus"
	DefaultMemoryBudget = 8.0
)

// Memory pass modes: how the model gets the memory files.
const (
	MemoryAuto   = "auto"
	MemoryInline = "inline"
	MemoryRead   = "read"
)

// ValidMemoryMode says whether mode is one of the memory pass's modes.
func ValidMemoryMode(mode string) bool {
	return mode == MemoryAuto || mode == MemoryInline || mode == MemoryRead
}

// Memory is zmina's memory pass: a model that tidies the Claude auto memory of the crew's directories (MEMORY.md and
// the memory files it lists) once its index has grown past Max, at most once an Every. On unless the crew file says
// memory: off.
type Memory struct {
	off bool
	// Every is how long a memory waits after a pass before the next (7d, 72h); Max the index size, in tokens, past
	// which it is tidied (3k); Model and Budget the run's model and the API-equivalent dollars one run may spend.
	Every  string  `yaml:"every,omitempty"`
	Max    string  `yaml:"max,omitempty"`
	Model  string  `yaml:"model,omitempty"`
	Budget float64 `yaml:"budget,omitempty"`
	// Mode is how the model gets the memory files: inline (all of them in its first request), read (it reads them one
	// by one with its tools) or auto (inline while they fit, MemoryInlineMax; the default).
	Mode string `yaml:"mode,omitempty"`
	// Enabled false turns a block off without removing it.
	Enabled *bool `yaml:"enabled,omitempty"`
}

// UnmarshalYAML reads on/off (true/false) or a block.
func (m *Memory) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		switch strings.ToLower(strings.TrimSpace(n.Value)) {
		case "on", "true", "yes", "":
			*m = Memory{}
		case "off", "false", "no":
			*m = Memory{off: true}
		default:
			return fmt.Errorf("memory: %q: want on, off or a block", n.Value)
		}

		return nil
	case yaml.MappingNode:
		type plain Memory

		var p plain
		if err := n.Decode(&p); err != nil {
			return fmt.Errorf("memory: %w", err)
		}

		*m = Memory(p)
		m.off = m.Enabled != nil && !*m.Enabled

		return nil
	}

	return fmt.Errorf("memory: want on, off or a block")
}

// MarshalYAML writes off for a pass turned off, nothing for the default, else the block.
func (m Memory) MarshalYAML() (any, error) {
	if m.Every == "" && m.Max == "" && m.Model == "" && m.Budget == 0 && m.Mode == "" && m.Enabled == nil {
		if m.off {
			return "off", nil
		}

		return nil, nil
	}

	type plain Memory

	return plain(m), nil
}

// On says whether the pass runs for this crew.
func (m Memory) On() bool { return !m.off }

// Interval is how long a memory waits after a pass before the next.
func (m Memory) Interval() time.Duration {
	d, err := parseDays(m.Every)
	if err != nil || d == 0 {
		return DefaultMemoryEvery
	}

	return d
}

// MaxTokens is the index size, in tokens, past which a memory is tidied.
func (m Memory) MaxTokens() int {
	n, err := parseMemoryMax(m.Max)
	if err != nil || n == 0 {
		return DefaultMemoryMax
	}

	return n
}

// RunModel is the pass's model.
func (m Memory) RunModel() string { return or(strings.TrimSpace(m.Model), DefaultMemoryModel) }

// RunMode is how the model gets the memory files: MemoryInline, MemoryRead or MemoryAuto.
func (m Memory) RunMode() string { return or(strings.ToLower(strings.TrimSpace(m.Mode)), MemoryAuto) }

// RunBudget is what one run may spend, in API-equivalent dollars.
func (m Memory) RunBudget() float64 {
	if m.Budget > 0 {
		return m.Budget
	}

	return DefaultMemoryBudget
}

func (m Memory) check() error {
	if _, err := parseDays(m.Every); err != nil {
		return fmt.Errorf("memory.every %q: %w", m.Every, err)
	}

	if _, err := parseMemoryMax(m.Max); err != nil {
		return fmt.Errorf("memory.max %q: %w", m.Max, err)
	}

	if !ValidMemoryMode(m.RunMode()) {
		return fmt.Errorf("memory.mode %q: auto, inline or read", m.Mode)
	}

	if m.Budget < 0 || m.Budget > 50 {
		return fmt.Errorf("memory.budget %v: dollars a run, more than 0 and at most 50", m.Budget)
	}

	return nil
}

// parseDays reads a duration that may also be whole days (7d); empty is 0. It is at least a day.
func parseDays(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}

	var d time.Duration

	if n, ok := strings.CutSuffix(s, "d"); ok {
		days, err := strconv.Atoi(n)
		if err != nil {
			return 0, fmt.Errorf("a duration such as 7d or 72h")
		}

		d = time.Duration(days) * 24 * time.Hour
	} else {
		var err error
		if d, err = time.ParseDuration(s); err != nil {
			return 0, fmt.Errorf("a duration such as 7d or 72h")
		}
	}

	if d < 24*time.Hour {
		return 0, fmt.Errorf("a day at least")
	}

	return d, nil
}

// parseMemoryMax reads the index size: a token count from 1k to 50k; empty is 0.
func parseMemoryMax(s string) (int, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return 0, nil
	}

	mult := 1.0
	if n, ok := strings.CutSuffix(s, "k"); ok {
		s, mult = n, 1e3
	}

	f, err := strconv.ParseFloat(s, 64)
	if err != nil || !(f*mult >= 1000 && f*mult <= 50_000) { // NaN fails both
		return 0, fmt.Errorf("a token count from 1k to 50k, such as 3k")
	}

	return int(f * mult), nil
}
