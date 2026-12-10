package cmd

import (
	"fmt"

	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/spf13/cobra"
)

func (a *app) taskAcceptCommand() *cobra.Command {
	var handoff, role string
	c := &cobra.Command{Use: "accept <id> --handoff <revision>", Short: "Accept the exact handed task in its assigned live role session", Args: cobra.ExactArgs(1), Example: `  zmina task accept T-1 --handoff <revision>   # the revision on the handoff line you were handed
  # refused as changed or not confirmed: zmina task handoff T-1 --queue, then accept the new line`, RunE: func(cmd *cobra.Command, args []string) error {
		return a.withState(func(s *shift.Shift) error {
			if role != "" {
				// A tool that is no seat's (a child thread, a seat whose record lags) claims the seat it names: the live session binding is the
				// check, and codex-thread is who such a tool is in a crew with shared seats (shift.ActorCodexThread).
				if s.By != "hand" && s.By != shift.ActorCodexThread && s.By != role {
					return fmt.Errorf("caller role %s cannot claim %s", s.By, role)
				}
				s.By = role
			}
			if err := s.AcceptTask(args[0], handoff); err != nil {
				return err
			}
			fmt.Fprintf(a.out, "%s accepted\n", args[0])
			return nil
		})
	}}
	c.Flags().StringVar(&handoff, "handoff", "", "revision from the handoff locator line")
	c.Flags().StringVar(&role, "role", "", "explicit assigned role for shared runtime tools without ZMINA_ROLE; live delivery/session binding still applies")
	return c
}
