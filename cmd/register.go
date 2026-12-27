package cmd

import (
	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/shifting"
)

// The help groups, as cmd's own files name them (cli.Groups lists them).
const (
	groupOwner      = cli.GroupOwner
	groupDispatcher = cli.GroupDispatcher
	groupPlumbing   = cli.GroupPlumbing
	groupSetup      = cli.GroupSetup
)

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

// addCommands composes the command tree, including aliases made from the
// children of sys. The final check covers names supplied outside the areas too.
func (a *app) addCommands(root *cobra.Command, registries []*cli.Registry) {
	cli.AddGroups(root)
	for _, t := range topCommands {
		c := t.build(a)
		c.GroupID = t.group
		root.AddCommand(c)
	}
	sys := sysCommand()
	root.AddCommand(sys)
	groups := make([][]cli.Command, 0, len(registries))
	for _, r := range registries {
		groups = append(groups, r.Commands())
	}
	if err := cli.AddTo(root, a.App, groups...); err != nil {
		panic(err)
	}
	for _, c := range sys.Commands() {
		if c.Annotations[cli.NoOldName] != "" {
			continue
		}

		root.AddCommand(a.AliasCommand(c.Name(), "sys", c.Name()))
	}
	// The old names kept for commands that moved or were renamed: each runs the new command.
	root.AddCommand(
		a.AliasCommand("note", "send", cli.DispatcherWord, "--when-idle", "--signal"),
		a.AliasCommand("stop", "down", "--shift"),
		a.AliasCommand("start", "up", "--shift"),
		a.terminalAliases(),
		shifting.ExplainAlias(a.App, "explain"),
		shifting.ExplainAlias(a.App, "why"),
	)
	root.AddCommand(movedCommands(a)...)
	if err := cli.CheckNamesOn(root); err != nil {
		panic(err)
	}

	hideSetAside(root)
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
