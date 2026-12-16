package cli

import (
	"fmt"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/spf13/cobra"
)

// The help groups of zmina help all, by who types a command: a top-level command names its own when it registers.
const (
	GroupOwner      = "owner"
	GroupDispatcher = "dispatcher"
	GroupPlumbing   = "plumbing"
	GroupSetup      = "setup"
)

// Groups are the help groups in the order zmina help all lists them.
var Groups = []struct{ ID, Title string }{
	{GroupOwner, "For the owner: what waits, who works, what it costs:"},
	{GroupDispatcher, "For the dispatcher: tasks, seats, lines:"},
	{GroupPlumbing, "Plumbing (roles, hooks and the ticker run these):"},
	{GroupSetup, "Setup:"},
}

// AddGroups adds the help groups to root, in their order: before any command that names one.
func AddGroups(root *cobra.Command) {
	for _, g := range Groups {
		root.AddGroup(&cobra.Group{ID: g.ID, Title: g.Title})
	}
}

// Command is a command an area registered: how to build it over a run, and the help group it is listed in or the
// command it hangs under. A factory, never a built command: every root is fresh.
type Command struct {
	Group string
	// Parent is the word of the command this one hangs under ("sys"); "" for a top-level command.
	Parent string
	Build  func(*App) *cobra.Command
}

// Registry is an area's commands and its work for the beat, added by each command's own file in its init: no shared
// list to edit. The area exports it (Area) for cmd, which composes the root.
type Registry struct {
	commands []Command
	beats    []Beat
	checks   []Check
	services []func(a *App, svc *mesh.TerminalServices)
	composes []func(a *App, s *shift.Shift)
}

// Add registers a top-level command: build is its constructor over the run, group its help group.
func (r *Registry) Add(group string, build func(*App) *cobra.Command) {
	r.commands = append(r.commands, Command{Group: group, Build: build})
}

// Commands are the commands registered, in the order their files' init functions ran (the order means nothing:
// cobra lists commands by name).
func (r *Registry) Commands() []Command { return r.commands }

// Beat is work an area does on the ticker's beat, by name: the beat calls each one in its own order (App.Beat).
type Beat struct {
	Name string
	Run  func(a *App, now time.Time)
}

// AddBeat registers work for the ticker's beat under name.
func (r *Registry) AddBeat(name string, run func(a *App, now time.Time)) {
	r.beats = append(r.beats, Beat{Name: name, Run: run})
}

// Beats are the area's work for the ticker's beat.
func (r *Registry) Beats() []Beat { return r.beats }

// BeatStep is one step of the beat's order: the work by its name, and whether it runs only on a node that runs the
// crew (crew.Runs).
type BeatStep struct {
	Name string
	Crew bool
}

// Add is how a doctor check adds a line to the report.
type Add func(name, level, format string, args ...any)

// Check is a doctor check an area runs over a crew and its state (nil when it does not read), by name: doctor runs
// each one in its own order (App.Check).
type Check struct {
	Name string
	Run  func(a *App, c *crew.Crew, st *shift.State, add Add)
}

// AddCheck registers a doctor check under name.
func (r *Registry) AddCheck(name string, run func(a *App, c *crew.Crew, st *shift.State, add Add)) {
	r.checks = append(r.checks, Check{Name: name, Run: run})
}

// Checks are the area's doctor checks.
func (r *Registry) Checks() []Check { return r.checks }

// AddServices registers the area's part of what this node answers its terminals and the mesh's peers over a run
// (App.Local): part sets the area's fields of svc.
func (r *Registry) AddServices(part func(a *App, svc *mesh.TerminalServices)) {
	r.services = append(r.services, part)
}

// AddCompose registers what the area gives a shift built over a run (App.Compose): part sets the area's seams of s.
func (r *Registry) AddCompose(part func(a *App, s *shift.Shift)) {
	r.composes = append(r.composes, part)
}

// AddUnder registers a command that hangs under the command parent (zmina sys sim): build is its constructor over
// the run.
func (r *Registry) AddUnder(parent string, build func(*App) *cobra.Command) {
	r.commands = append(r.commands, Command{Parent: parent, Build: build})
}

// AddTo builds all areas over one run. Resolve children only after all top-level
// commands are known, even if a child registered before its parent.
func AddTo(root *cobra.Command, a *App, groups ...[]Command) error {
	var children []Command
	for _, group := range groups {
		for _, c := range group {
			if c.Parent != "" {
				children = append(children, c)
				continue
			}
			cmd := c.Build(a)
			cmd.GroupID = c.Group
			root.AddCommand(cmd)
		}
	}
	top, err := indexCommands(root)
	if err != nil {
		return err
	}
	parents := make(map[string]*cobra.Command)
	for _, child := range children {
		parent := top[child.Parent]
		if parent == nil || parent.Name() != child.Parent {
			return fmt.Errorf("zmina: no parent command named %s", child.Parent)
		}
		parent.AddCommand(child.Build(a))
		parents[child.Parent] = parent
	}
	for _, parent := range parents {
		if _, err := indexCommands(parent); err != nil {
			return err
		}
	}
	return nil
}

// CheckNamesOn verifies the complete sibling list, including any aliases added
// after the areas were composed.
func CheckNamesOn(parent *cobra.Command) error {
	_, err := indexCommands(parent)
	return err
}

// Read Commands once per parent. Cobra sorts it again after every insertion.
func indexCommands(parent *cobra.Command) (map[string]*cobra.Command, error) {
	commands := parent.Commands()
	index := make(map[string]*cobra.Command, len(commands))
	for _, c := range commands {
		name := c.Name()
		if index[name] != nil {
			return nil, fmt.Errorf("zmina: two commands named %s under %s", name, parent.CommandPath())
		}
		index[name] = c
		for _, alias := range c.Aliases {
			if index[alias] != nil {
				return nil, fmt.Errorf("zmina: two commands named %s under %s", alias, parent.CommandPath())
			}
			index[alias] = c
		}
	}
	return index, nil
}

// Bind makes root the run's: its persistent --config and --crew set a's crew file, and before each command a learns
// which one runs (Verb) and whether a hook runs it (Hook). cmd's root and a test's root of one area are bound alike.
func Bind(root *cobra.Command, a *App) {
	root.PersistentPreRun = func(cmd *cobra.Command, args []string) {
		a.Verb = strings.TrimPrefix(cmd.CommandPath(), cmd.Root().Name()+" ")
		a.Hook = IsHookRun(cmd)
	}
	root.PersistentFlags().StringVar(&a.Config, "config", "", "crew config to use (subdirectory of ~/.zmina/)")
	root.PersistentFlags().StringVar(&a.CrewFile, "crew", "", "crew file (default $ZMINA_CREW or ~/.zmina/crew.yaml)")
	root.MarkFlagsMutuallyExclusive("config", "crew")
	// --config still picks a crew; the way in by an organization's or a crew's name takes its place in the help.
	_ = root.PersistentFlags().MarkHidden("config")
}

// IsHookRun reports whether a command is one a role's hooks or its bridge run (the plumbing commands, named with a
// leading underscore, and the SessionStart hook's `pending --brief`, which runs lines unacked --brief): what they print
// on the error stream reaches no one who can act on it, and a hook that wrote there would be read as a failure of the
// hook.
func IsHookRun(c *cobra.Command) bool {
	if strings.HasPrefix(c.Name(), "_") {
		return true
	}

	brief, err := c.Flags().GetBool("brief")

	return c.Name() == "unacked" && err == nil && brief
}
