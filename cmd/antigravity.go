package cmd

import (
	"os"

	"github.com/iamnikolie/zmina/internal/antigravity"
	"github.com/spf13/cobra"
)

// antigravityCommand is the console process owned by an Antigravity role's tmux pane: zmina's bridge over agy acp.
func (a *app) antigravityCommand() *cobra.Command {
	var (
		o         antigravity.Options
		bootFile  string
		kitConfig string
	)

	c := &cobra.Command{Use: "_agy", Hidden: true, Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			o.Args = args
			// The boot names the start's tag: zmina hands it over in a file, read once and removed here, never in
			// this command line.
			if bootFile != "" {
				boot, err := antigravity.TakeBoot(bootFile)
				if err != nil {
					return err
				}

				o.Boot = boot
			}

			dir, err := os.Getwd()
			if err != nil {
				return err
			}

			o.Dir = dir
			// A role with a kit: zmina built its config at this start; without it the bridge does not start.
			if o.Kit, err = antigravity.LoadKitConfig(kitConfig); err != nil {
				return err
			}

			return antigravity.Run(o, os.Stdin, a.out, a.err)
		},
	}
	f := c.Flags()
	f.StringVar(&o.Bin, "bin", "agy", "agy executable")
	f.StringVar(&o.Name, "session", "", "Role session name")
	f.StringVar(&o.Role, "role", "", "Crew role key")
	f.StringVar(&o.Registry.Dir, "state-dir", "", "Bridge registry directory")
	f.StringVar(&o.Resume, "resume", "", "agy session to resume")
	f.StringVar(&bootFile, "boot-file", "", "File the boot is read from, then removed")
	f.StringVar(&kitConfig, "kit-config", "", "The role's kit config (antigravity-config.json)")
	f.StringVar(&o.Model, "model", "", "Model id, as agy models names it")
	f.StringVar(&o.Mode, "mode", "", "Agent mode: accept-edits, auto or plan")
	f.StringVar(&o.Sandbox, "sandbox", "", "workspace-write (agy --sandbox) or danger-full-access")
	f.StringVar(&o.Approval, "approval", "", "on-request (asked here: y, n or cancel) or never (agy --dangerously-skip-permissions)")
	_ = c.MarkFlagRequired("session")
	_ = c.MarkFlagRequired("state-dir")

	return c
}
