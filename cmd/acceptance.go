package cmd

import (
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/spf13/cobra"
)

// acceptWait is how long task accept waits for the beat to record that the packet was typed (shift.ErrSubmissionPending): a
// role that reads its packet and accepts at once is early by seconds, not wrong. Each try takes the state lock on its own and lets
// it go before the next, so the beat that records the submission is never kept out.
const (
	acceptWait = 30 * time.Second
	acceptStep = time.Second
)

// pollClock is the time a command that waits tells and spends: the real one when nil, a fake in the tests.
type pollClock struct {
	now   func() time.Time
	sleep func(time.Duration)
}

func (c *pollClock) Now() time.Time {
	if c == nil || c.now == nil {
		return time.Now()
	}

	return c.now()
}

func (c *pollClock) Sleep(d time.Duration) {
	if c == nil || c.sleep == nil {
		time.Sleep(d)

		return
	}

	c.sleep(d)
}

// acceptWaiting runs try (one acceptance, under the state lock it takes itself) and, while its only refusal is that the
// submission is not recorded yet, runs it again every acceptStep for up to acceptWait. The later tries say nothing on the error
// stream that the first did not (crew file warnings), and the last refusal carries how long it waited.
func (a *app) acceptWaiting(try func() error) error {
	start := a.clock.Now()
	quiet := a.err

	defer func() { a.err = quiet }()

	for {
		err := try()
		if !errors.Is(err, shift.ErrSubmissionPending) {
			return err
		}

		waited := a.clock.Now().Sub(start)
		if waited >= acceptWait {
			return fmt.Errorf("%w (waited %s for zmina to record that the packet was typed)", err, waited.Round(time.Second))
		}

		a.clock.Sleep(acceptStep)
		a.err = io.Discard
	}
}

func (a *app) taskAcceptCommand() *cobra.Command {
	var handoff, role string
	c := &cobra.Command{Use: "accept <id> --handoff <revision>", Short: "Accept the exact handed task in its assigned live role session", Args: cobra.ExactArgs(1), Example: `  zmina task accept T-1 --handoff <revision>   # the revision on the handoff line you were handed
  # refused as changed or not confirmed: zmina task handoff T-1 --queue, then accept the new line`, RunE: func(cmd *cobra.Command, args []string) error {
		return a.acceptWaiting(func() error {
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
		})
	}}
	c.Flags().StringVar(&handoff, "handoff", "", "revision from the handoff locator line")
	c.Flags().StringVar(&role, "role", "", "explicit assigned role for shared runtime tools without ZMINA_ROLE; live delivery/session binding still applies")
	return c
}
