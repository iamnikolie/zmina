package asking

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/shift"
)

func (a *area) todoLiftCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "lift <id>",
		Short: "Put a question addressed to you (a worker's, asked of its lead) on the owner's list",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// A worker's question kept on another node is lifted there, to the owner's list of that node (lead_across.go).
			ref, far, err := a.FarID(args[0], "A-")

			switch {
			case err != nil:
				return err
			case far && !ref.Here:
				return a.ReplyAcross(ref, "lift", "")
			case far:
				args[0] = ref.ID
			}

			return a.WithState(func(s *shift.Shift) error {
				out, err := a.LiftAsk(s, args[0])
				if err != nil {
					return err
				}

				fmt.Fprintln(a.Out, out)

				return nil
			})
		},
	}
}
