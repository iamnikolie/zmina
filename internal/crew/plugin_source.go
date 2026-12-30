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
	DefaultSourceEvery   = time.Minute
	MinSourceEvery       = time.Minute
	DefaultSourceMaxOpen = 3
	MaxSourceMaxOpen     = 50
)

// sourceEvents are the events a source may be told of about its own tasks (source.on): a reminder is about no task.
var sourceEvents = []string{PluginAsk, PluginBlocking, PluginDialog, PluginAnswered}

// PluginSource is a plugin's source: block: the plugin brings work in from a tracker and is told what became of it. What the
// crew takes, and what may be run for it, is written here and nowhere else: an item never names its role, repo or check.
type PluginSource struct {
	// Every is how often it is asked for work (default 1m, which is the least: the beat).
	Every string `yaml:"every"`
	// MaxOpen is how many tasks of this source may be active at once (default 3).
	MaxOpen *int `yaml:"max_open"`
	// Place is the one node that asks it, in a crew over nodes (default: home).
	Place string `yaml:"place"`
	// On are the events it is told of about its own tasks only (ask, blocking, dialog, answered); none unless named. The
	// plugin's own on: is about the whole crew.
	On []string `yaml:"on"`
	// Accept is what is taken: the first entry an item matches says what is made of it; one that matches none is refused.
	Accept []SourceAccept `yaml:"accept"`

	every time.Duration
}

// SourceAccept is one kind of work a source may bring, and the task that is made of it.
type SourceAccept struct {
	// Kind is the item's kind, Project its project; an entry with no project takes any.
	Kind    string `yaml:"kind"`
	Project string `yaml:"project"`
	// Asked is what the task asks of its seat; the item's own text follows it, quoted.
	Asked string `yaml:"asked"`
	// Role names the seat; empty: the routes pick.
	Role string `yaml:"role"`
	// Repo, Worktree, Class and Criteria are the task's, as task new's flags of those names.
	Repo     string   `yaml:"repo"`
	Worktree bool     `yaml:"worktree"`
	Class    string   `yaml:"class"`
	Criteria []string `yaml:"criteria"`
}

// EveryD is how often the source is asked for work.
func (s *PluginSource) EveryD() time.Duration { return s.every }

// MaxOpenN is how many tasks of the source may be active at once.
func (s *PluginSource) MaxOpenN() int {
	if s.MaxOpen == nil {
		return DefaultSourceMaxOpen
	}

	return *s.MaxOpen
}

// Match is the entry that takes an item of the kind and project: the first that fits. ok is false when none does.
func (s *PluginSource) Match(kind, project string) (a SourceAccept, ok bool) {
	for _, a := range s.Accept {
		if a.Kind == kind && (a.Project == "" || a.Project == project) {
			return a, true
		}
	}

	return SourceAccept{}, false
}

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

	if n := s.MaxOpenN(); n < 1 || n > MaxSourceMaxOpen {
		return fmt.Errorf("max_open: a number from 1 to %d, not %d", MaxSourceMaxOpen, n)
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

	if len(s.Accept) == 0 {
		return errors.New("needs accept: the kinds of work that are taken; nothing is taken that is not listed there")
	}

	for i := range s.Accept {
		if err := s.Accept[i].check(c, c.SourcePlace(s)); err != nil {
			return fmt.Errorf("accept[%d]: %w", i, err)
		}
	}

	return nil
}

// check validates one accept entry; node is the one the source runs on, "" in a crew that is not spread.
func (a *SourceAccept) check(c *Crew, node string) error {
	a.Kind, a.Project, a.Asked, a.Repo = strings.TrimSpace(a.Kind), strings.TrimSpace(a.Project), strings.TrimSpace(a.Asked), ExpandHome(a.Repo)

	switch {
	case a.Kind == "":
		return errors.New("needs kind: the kind of item it takes")
	case a.Asked == "":
		return errors.New("needs asked: what the task asks of its seat")
	case a.Worktree && a.Repo == "":
		return errors.New("worktree: true needs a repo")
	}

	for _, line := range a.Criteria {
		if strings.TrimSpace(line) == "" || strings.ContainsAny(strings.TrimSpace(line), "\r\n") {
			return errors.New("criteria: one line each, and none is empty")
		}
	}

	switch a.Class = strings.TrimSpace(a.Class); a.Class {
	case "", "urgent", "normal", "background":
	default:
		return fmt.Errorf("class: urgent, normal or background, not %q", a.Class)
	}

	if a.Role == "" {
		if len(c.RouteTable().Rules) == 0 {
			return errors.New("needs role:, or routes: in the crew file to pick the seat")
		}

		return nil
	}

	if _, ok := c.Roles[a.Role]; !ok {
		return fmt.Errorf("role %q is no role of the crew file", a.Role)
	}

	if a.Role == c.Dispatcher {
		return errors.New("role: the dispatcher hands work out; name the seat that does it, or leave role out for the routes")
	}

	// A worker takes work through its lead alone, so the task is the lead's: it is the lead that has to be on the node.
	seat := a.Role
	if lead := c.LeadOf(seat); lead != "" {
		seat = lead
	}

	if node != "" && !slices.Contains(c.PlacesOf(c.Roles[seat]), node) {
		return fmt.Errorf("role %s is not placed on %s, the node that asks the source: its task would be another node's", seat, node)
	}

	return nil
}
