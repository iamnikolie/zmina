package crew

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// The defaults and limits of a plugin's source: block.
const (
	DefaultSourceEvery = time.Minute
	MinSourceEvery     = time.Minute
)

// sourceEvents are the events a source may be told of about its own tasks (source.on): a reminder is about no task.
var sourceEvents = []string{PluginAsk, PluginBlocking, PluginDialog, PluginAnswered}

// PluginSource is a plugin's source: block: the plugin brings work in from a tracker and is told what became of it. An item
// says itself how it runs; whether it starts at once or waits for the owner's yes is the crew's bypass (Crew.Trusts).
type PluginSource struct {
	// Every is how often it is asked for work (default 1m, which is the least: the beat).
	Every string `yaml:"every"`
	// MaxOpen is how many tasks of this source may be active at once ; no limit when it is left out.
	MaxOpen *int `yaml:"max_open"`
	// Place is the one node that asks it, in a crew over nodes (default: home).
	Place string `yaml:"place"`
	// On are the events it is told of about its own tasks only (ask, blocking, dialog, answered); none unless named. The
	// plugin's own on: is about the whole crew.
	On []string `yaml:"on"`

	every time.Duration
}

// EveryD is how often the source is asked for work.
func (s *PluginSource) EveryD() time.Duration { return s.every }

// TakesOwn reports whether the plugin is told of an event of a task its own source brought: one it takes of the whole crew, or
// one its source.on names.
func (p Plugin) TakesOwn(event string) bool {
	return p.Takes(event) || p.Source != nil && slices.ContainsFunc(p.Source.On, func(w string) bool { return strings.TrimSpace(w) == event })
}

// SourcePlace is the node that asks a source for work: its place, else the crew's home. Empty for a crew that is not spread.
func (c *Crew) SourcePlace(s *PluginSource) string {
	if !c.Spread() || s == nil {
		return ""
	}

	return or(s.Place, c.Home)
}

// check validates a source: block and fills its defaults.
func (s *PluginSource) check(c *Crew) error {
	var err error

	if s.every, err = span("every", s.Every, DefaultSourceEvery); err != nil {
		return err
	}

	if s.every < MinSourceEvery {
		return fmt.Errorf("every: at least %s (the ticker beats every minute)", MinSourceEvery)
	}

	if s.MaxOpen != nil && *s.MaxOpen < 1 {
		return fmt.Errorf("max_open: 1 or more, not %d; leave it out for no limit", *s.MaxOpen)
	}

	s.Place = strings.TrimSpace(s.Place)

	switch {
	case s.Place != "" && !c.Spread():
		return errors.New("place has no meaning in a crew with no nodes")
	case s.Place != "" && !c.HasNode(s.Place):
		return fmt.Errorf("place %q is not one of nodes: (%s)", s.Place, strings.Join(c.NodeNames(), ", "))
	}

	for _, e := range s.On {
		if !slices.Contains(sourceEvents, strings.TrimSpace(e)) {
			return fmt.Errorf("on %q: one of %s", e, strings.Join(sourceEvents, ", "))
		}
	}

	return nil
}
