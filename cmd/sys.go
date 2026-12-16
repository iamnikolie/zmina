package cmd

import (
	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
)

// sysCommands are zmina's plumbing under one hidden word, sys: the ticker's beat and the stores it keeps (tick, state, lock,
// retention, sim, context, rotation), each also kept under its old top-level name as an alias. The ticker's units still run
// `zmina tick`, which a build without sys knows too.
func (a *app) sysCommands() []*cobra.Command {
	sys := &cobra.Command{
		Use:    "sys",
		Short:  "Plumbing: the ticker's beat, the state file and its lock, retention, the simulator, recovery packets, rotations",
		Hidden: true,
	}

	sys.AddCommand(a.tickCommand(), a.stateCommand(), a.lockCommand(), a.retentionCommand(), a.contextCommand(),
		a.rotationCommand())

	// The areas that moved out of cmd hang their plumbing under sys too (zmina sys sim).
	for _, commands := range areas {
		if err := cli.AddChildren(sys, a.App, commands()); err != nil {
			panic(err)
		}
	}

	cmds := []*cobra.Command{sys}
	for _, c := range sys.Commands() {
		cmds = append(cmds, a.aliasCommand(c.Name(), "sys", c.Name()))
	}

	return cmds
}
