package shifting

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli/ops/roleops"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// stopShift stops the shift (zmina down --shift): the ticker starts nothing, then every role goes down, the dispatcher too.
func (a *area) stopShift(clear bool) error {
	if err := a.WithState(func(s *shift.Shift) error { s.Stop(); return nil }); err != nil {
		return err
	}

	fmt.Fprintln(a.Out, "shift stopped: the ticker starts nothing until 'zmina up --shift'")

	return a.downEveryRole(clear)
}

// downEveryRole puts every role that is up or dead down, the dispatcher too.
func (a *area) downEveryRole(clear bool) error {
	return roleops.DownRoles(a.App, func(s *shift.Shift) ([]string, error) {
		var names []string

		for _, v := range s.Views() {
			if v.State == shift.PresenceUp || v.State == shift.PresenceDead {
				names = append(names, v.Role)
			}
		}

		return names, nil
	}, shift.DownOptions{Force: true, Clear: clear}, true, false)
}

// startShift lifts a stop and starts the dispatcher (zmina up --shift).
func (a *area) startShift() error {
	return a.WithState(func(s *shift.Shift) error {
		if err := s.Start(); err != nil {
			return err
		}

		fmt.Fprintln(a.Out, "shift started:", s.Crew.Roles[s.Crew.Dispatcher].Session, "is up")

		return nil
	})
}

// onlyWith refuses what cmd was given beside its flag that takes the whole run (--shift, --until): a role when roles is false,
// and every flag of cmd's own but flag and those in keep. The refusal names line, the command to type.
func onlyWith(cmd *cobra.Command, args []string, roles bool, flag, line string, keep ...string) error {
	var extra []string

	if !roles && len(args) > 0 {
		extra = append(extra, "role")
	}

	cmd.LocalNonPersistentFlags().VisitAll(func(f *pflag.Flag) {
		if f.Changed && f.Name != flag && !slices.Contains(keep, f.Name) {
			extra = append(extra, "--"+f.Name)
		}
	})

	if len(extra) == 0 {
		return nil
	}

	return fmt.Errorf("--%s takes no %s: %s", flag, strings.Join(extra, ", "), line)
}

func (a *area) stateCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "state",
		Short: "zmina's own state file (state.json)",
	}

	recover := &cobra.Command{
		Use:   "recover",
		Short: "Move an unreadable state.json aside (state.json.broken-<time>) so zmina starts fresh",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.LoadCrew()
			if err != nil {
				return err
			}

			aside, err := shift.Recover(c.StateDir(), time.Now())
			if err != nil {
				return err
			}

			fmt.Fprintf(a.Out, "moved to %s; zmina starts from an empty state — holds, queues and resume ids in it "+
				"are not applied (read them there)\n", aside)

			return nil
		},
	}

	show := &cobra.Command{
		Use:   "show",
		Short: "Print the state as zmina reads it (JSON)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.LoadCrew()
			if err != nil {
				return err
			}

			st, err := shift.Read(c.StateDir())
			if err != nil {
				return err
			}

			return a.PrintJSON(st)
		},
	}

	c.AddCommand(recover, show)

	return c
}
