package running

import (
	"os"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/codex"
	"github.com/spf13/cobra"
)

func init() { commands.Add(cli.GroupSetup, build((*area).codexCommand)) }

// codexCommand is the console process owned by a Codex role's tmux pane.
func (a *area) codexCommand() *cobra.Command {
	var (
		o         codex.Options
		bootFile  string
		kitConfig string
	)
	c := &cobra.Command{Use: "_codex", Hidden: true, Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			o.Args = args
			// The boot names the start's tag: zmina hands it over in a file, read once and removed here, never in
			// this command line. --boot is what older zminas wrote; a line they started keeps it.
			if bootFile != "" {
				boot, err := codex.TakeBoot(bootFile)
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
			o.Config, err = codex.LoadProfile("", o.Profile)
			if err != nil {
				return err
			}
			// A role with a kit: zmina built its thread config at this start; without it the bridge does not start.
			o.Kit, err = codex.LoadKitConfig(kitConfig)
			if err != nil {
				return err
			}
			o.Env = codex.SeatEnv(os.Getenv)
			return codex.Run(o, os.Stdin, a.Out, a.Err)
		},
	}
	c.Flags().StringVar(&o.Bin, "bin", "codex", "Codex executable")
	c.Flags().StringVar(&o.Name, "session", "", "Role session name")
	c.Flags().StringVar(&o.Registry.Dir, "state-dir", "", "Adapter registry directory")
	c.Flags().StringVar(&o.Resume, "resume", "", "Thread to resume")
	c.Flags().StringVar(&o.Boot, "boot", "", "Boot instruction (as an argument: ps shows it; zmina passes --boot-file)")
	c.Flags().StringVar(&bootFile, "boot-file", "", "File the boot instruction is read from, then removed")
	c.Flags().StringVar(&o.Role, "role", "", "Crew role key")
	c.Flags().StringVar(&o.Transport, "transport", "stdio", "Codex transport: stdio or shared")
	c.Flags().StringVar(&o.Profile, "profile", "", "Codex profile name")
	c.Flags().StringVar(&kitConfig, "kit-config", "", "Thread config built from the role's kit, laid over the profile")
	c.Flags().StringVar(&o.Model, "model", "", "Model")
	c.Flags().StringVar(&o.Effort, "effort", "", "Reasoning effort")
	c.Flags().StringVar(&o.ServiceTier, "service-tier", "", "Codex service tier (default: the profile's, else default)")
	c.Flags().StringVar(&o.Sandbox, "sandbox", "", "Sandbox mode")
	c.Flags().StringVar(&o.Approval, "approval", "", "Approval policy")
	_ = c.MarkFlagRequired("session")
	_ = c.MarkFlagRequired("state-dir")
	return c
}
