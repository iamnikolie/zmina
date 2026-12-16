package cmd

import "github.com/spf13/cobra"

// sysCommand holds the plumbing. addCommands keeps a top-level alias for
// each child so ticker units can run zmina tick across versions.
func sysCommand() *cobra.Command {
	return &cobra.Command{
		Use:    "sys",
		Short:  "Plumbing: the ticker's beat, the state file and its lock, retention, the simulator, recovery packets, rotations",
		Hidden: true,
	}
}
