package shifting

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
)

func init() { commands.Add(cli.GroupOwner, build((*area).bypassCommand)) }

// bypassView is what zmina bypass says.
type bypassView struct {
	// Machine is the choice made here (on, off, or empty), By and At who made it and when; Crew is the crew file's key.
	Machine string       `json:"machine,omitempty"`
	By      string       `json:"by,omitempty"`
	At      string       `json:"at,omitempty"`
	Crew    string       `json:"crew,omitempty"`
	Roles   []bypassRole `json:"roles"`
}

// bypassRole is one role: the mode it starts in and why; for one that is up, the mode it runs in, and Stale when that is one from before
// the switch.
type bypassRole struct {
	Role  string `json:"role"`
	Mode  string `json:"mode"`
	Why   string `json:"why"`
	Up    bool   `json:"up"`
	Runs  string `json:"runs,omitempty"`
	Stale bool   `json:"stale,omitempty"`
}

func (a *area) bypassCommand() *cobra.Command {
	var now, clearIt, asJSON bool

	c := &cobra.Command{
		Use: "bypass [on|off]",
		Short: "Whether the roles run without permission prompts: no argument shows it; off turns that off for every role on this machine, " +
			"on turns it on (--now: do not wait for turns to end; --clear: go by the crew file again)",
		Args:      cobra.MaximumNArgs(1),
		ValidArgs: []string{crew.BypassOn, crew.BypassOff},
		RunE: func(cmd *cobra.Command, args []string) error {
			want := strings.Join(args, "")

			switch {
			case want != "" && want != crew.BypassOn && want != crew.BypassOff:
				return fmt.Errorf("%q: on or off", want)
			case want != "" && clearIt:
				return errors.New("--clear takes no on or off: it forgets this machine's choice")
			case want == "" && !clearIt:
				if now {
					return errors.New("--now goes with on, off or --clear")
				}

				return a.showBypass(asJSON)
			}

			if err := a.OwnerHand("zmina bypass"); err != nil {
				return err
			}

			return a.switchBypass(want, now)
		},
	}

	c.Flags().BoolVar(&now, "now", false, "cut the turns that run instead of waiting for them to end")
	c.Flags().BoolVar(&clearIt, "clear", false, "forget this machine's choice and go by the crew file")
	c.Flags().BoolVar(&asJSON, "json", false, "print it as JSON")

	return c
}

// switchBypass keeps the choice and starts again the roles that can be now. The choice is written first: whatever stops this command
// after that, the beat starts the rest.
func (a *area) switchBypass(want string, now bool) error {
	var restarts []shift.Restart

	err := a.WithState(func(s *shift.Shift) error {
		if err := s.Crew.Layout().WriteBypass(crew.BypassChoice{Choice: want, By: cli.By(), At: s.Now()}); err != nil {
			return err
		}

		said := cmp.Or(want, "cleared")
		if now {
			said += " --now"
		}

		s.Log("", "bypass", "", said)
		fmt.Fprintf(a.Out, "bypass on this machine: %s\n", said)

		for _, name := range s.Names() {
			if !s.State.Role(name).Up {
				continue
			}

			if line := s.BypassRestart(name, s.Now(), now); line != "" {
				fmt.Fprintln(a.Out, line)
			}
		}

		restarts = s.Restarts

		return nil
	})
	if err != nil {
		return err
	}

	if len(restarts) > 0 {
		if err := a.finishBypass(restarts); err != nil {
			return err
		}
	}

	var waits []string

	err = a.ReadState(func(s *shift.Shift) error {
		for _, name := range s.Names() {
			if s.BypassStale(name) {
				waits = append(waits, name)
			}
		}

		return nil
	})
	if err != nil {
		return err
	}

	if len(waits) > 0 {
		fmt.Fprintf(a.Out, "still in the old mode, started again when their turn ends: %s\n", strings.Join(waits, ", "))
	}

	return nil
}

func (a *area) finishBypass(restarts []shift.Restart) error {
	s, err := a.NewShift()
	if err != nil {
		return err
	}

	names := make([]string, 0, len(restarts))
	for _, r := range restarts {
		names = append(names, r.Name)
	}

	s.WaitGone(names, shift.ExitWait)

	return a.WithState(func(s *shift.Shift) error {
		for _, r := range restarts {
			fmt.Fprintln(a.Out, s.FinishRestart(r))
		}

		return nil
	})
}

func (a *area) showBypass(asJSON bool) error {
	var v bypassView

	err := a.ReadState(func(s *shift.Shift) error {
		ch, err := s.Crew.Layout().ReadBypass()
		if err != nil {
			fmt.Fprintln(a.Err, "zmina: warning:", err)
		}

		v = bypassView{Machine: ch.Choice, By: ch.By, Crew: s.Crew.BypassKey, Roles: []bypassRole{}}
		if !ch.At.IsZero() {
			v.At = ch.At.In(s.Crew.Location()).Format("Mon 2 Jan 15:04")
		}

		for _, view := range s.Views() {
			r, err := s.Role(view.Role)
			if err != nil || r.IsPass() {
				continue
			}

			row := bypassRole{Role: view.Role, Up: view.State == shift.PresenceUp}
			row.Mode, row.Why = s.Crew.BypassOf(r, ch)

			if row.Up {
				row.Runs, row.Stale = shift.StartedIn(s.State.Role(view.Role)), s.BypassStale(view.Role)
			}

			v.Roles = append(v.Roles, row)
		}

		return nil
	})
	if err != nil {
		return err
	}

	if asJSON {
		enc := json.NewEncoder(a.Out)
		enc.SetIndent("", "  ")

		return enc.Encode(v)
	}

	switch {
	case v.Machine != "":
		fmt.Fprintf(a.Out, "this machine: %s (%s, %s)\n", v.Machine, cmp.Or(v.By, "?"), cmp.Or(v.At, "?"))
	default:
		fmt.Fprintln(a.Out, "this machine: no choice made")
	}

	fmt.Fprintf(a.Out, "crew file: %s\n", cmp.Or(v.Crew, "no bypass key"))

	for _, r := range v.Roles {
		line := fmt.Sprintf("%s: %s (%s)", r.Role, bypassWords(r.Mode), r.Why)
		if r.Stale {
			line += "; still runs in the old mode (" + bypassWords(r.Runs) + ") until its turn ends"
		}

		fmt.Fprintln(a.Out, line)
	}

	return nil
}

func bypassWords(mode string) string {
	switch mode {
	case crew.BypassOn:
		return "no permission prompts"
	case crew.BypassOff:
		return "asks for permission"
	}

	return "as the crew file writes it"
}
