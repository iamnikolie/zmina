package cmd

import "github.com/spf13/cobra"

// The help groups of zmina help all, by who types a command: a top-level command names its own in register.
const (
	groupOwner      = "owner"
	groupDispatcher = "dispatcher"
	groupPlumbing   = "plumbing"
	groupSetup      = "setup"
)

// commandGroups are the help groups in the order zmina help all lists them.
var commandGroups = []struct{ id, title string }{
	{groupOwner, "For the owner: what waits, who works, what it costs:"},
	{groupDispatcher, "For the dispatcher: tasks, seats, lines:"},
	{groupPlumbing, "Plumbing (roles, hooks and the ticker run these):"},
	{groupSetup, "Setup:"},
}

// topCommand is a top-level command a file registered: how to build it over an app, and the help group it is listed in.
type topCommand struct {
	group string
	build func(*app) *cobra.Command
}

// topCommands are the top-level commands, in the order their files' init functions ran; written only by register at init, so
// a new top-level command is its own file's init and no shared list. The order means nothing: cobra lists commands by name.
var topCommands []topCommand

// register adds a top-level command to the tree newRoot builds: build is its constructor (a method expression, such as
// (*app).showCommand), group the help group it is listed in (groupOwner, groupDispatcher, groupPlumbing, groupSetup). Call it
// from an init function in the command's own file.
func register(group string, build func(*app) *cobra.Command) {
	topCommands = append(topCommands, topCommand{group: group, build: build})
}

// addTopCommands builds every registered command over a and adds it to root in its help group. The groups are added too, and a
// command no file registered (an old name, sys) is listed under Setup.
func (a *app) addTopCommands(root *cobra.Command) {
	for _, g := range commandGroups {
		root.AddGroup(&cobra.Group{ID: g.id, Title: g.title})
	}

	for _, t := range topCommands {
		c := t.build(a)
		c.GroupID = t.group
		root.AddCommand(c)
	}
}

// groupRest lists under Setup every top-level command that is in no group.
func groupRest(root *cobra.Command) {
	for _, c := range root.Commands() {
		if c.GroupID == "" {
			c.GroupID = groupSetup
		}
	}

	root.SetHelpCommandGroupID(groupSetup)
	root.SetCompletionCommandGroupID(groupSetup)
}
