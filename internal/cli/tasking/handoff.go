package tasking

import (
	"fmt"

	"github.com/iamnikolie/zmina/internal/handoff"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/spf13/cobra"
)

func (a *area) taskHandoffCommand() *cobra.Command {
	var asJSON, queue bool
	c := &cobra.Command{Use: "handoff <id>", Short: "Render the current task and its role's handoff shape", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		return a.WithState(func(s *shift.Shift) error {
			t, err := s.Tasks.Get(args[0])
			if err != nil {
				return err
			}
			if queue {
				// A dropped task's packet was taken out of the queues: it is handed again only by reopening the task.
				if t.State == task.Dropped {
					return fmt.Errorf("%s is dropped: its packet is not handed out; the owner reopens it first (zmina task set %s open)", t.ID, t.ID)
				}
				path, err := s.HandTask(t.Role, t)
				if err != nil {
					return err
				}

				s.DeliverTo(t.Role)
				fmt.Fprintln(a.Out, path)
				return nil
			}
			p, err := s.TaskPacket(t.Role, t)
			if err != nil {
				return err
			}
			if asJSON {
				return a.PrintJSON(p)
			}
			path, err := handoff.Write(s.Crew.StateDir(), p)
			if err != nil {
				return err
			}
			fmt.Fprintln(a.Out, path)
			return nil
		})
	}}
	c.Flags().BoolVar(&asJSON, "json", false, "render the packet as JSON")
	c.Flags().BoolVar(&queue, "queue", false, "refresh and queue the current packet for its assigned role")
	c.MarkFlagsMutuallyExclusive("queue", "json")
	return c
}
