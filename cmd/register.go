package cmd

import (
	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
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

// underCommands are the commands cmd still builds that hang under an area's top-level command (zmina seat move): by
// the parent's name, written only by registerUnder at init.
var underCommands = map[string][]func(*app) *cobra.Command{}

// registerUnder adds a command cmd builds under the top-level command parent, which an area builds. Call it from an init
// function in the command's own file.
func registerUnder(parent string, build func(*app) *cobra.Command) {
	underCommands[parent] = append(underCommands[parent], build)
}

// addTopCommands builds every registered command over a and adds it to root in its help group. The groups are added too, and a
// command no file registered (an old name, sys) is listed under Setup.
func (a *app) addTopCommands(root *cobra.Command) {
	cli.AddGroups(root)

	for _, t := range topCommands {
		c := t.build(a)
		c.GroupID = t.group
		root.AddCommand(c)
	}

	// The areas that moved out of cmd (docs/cli-layers.md), over the same run.
	for _, r := range areas {
		if err := cli.AddTo(root, a.App, r.Commands()); err != nil {
			panic(err)
		}
	}
}

// addAreaChildren adds the areas' commands that hang under another top-level command (zmina task after-merge, zmina lines
// show) to it, whichever area or cmd builds it: once every top-level command is on root.
func (a *app) addAreaChildren(root *cobra.Command) {
	for _, top := range root.Commands() {
		if top.Name() == "sys" {
			continue // sysCommands hangs them itself: each one is also kept under its old top-level name
		}

		for _, r := range areas {
			if err := cli.AddChildren(top, a.App, r.Commands()); err != nil {
				panic(err)
			}
		}

		for _, build := range underCommands[top.Name()] {
			top.AddCommand(build(a))
		}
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
