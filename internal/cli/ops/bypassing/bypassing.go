// Package bypassing shows and switches a crew's permission mode (bypass) for the command line and the cockpit.
package bypassing

import (
	"cmp"
	"fmt"
	"io"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
)

// View is what holds in a crew on this machine.
type View struct {
	// Machine is the choice made here (on, off, or empty), By and At who made it and when; Crew is the crew file's key.
	Machine string `json:"machine,omitempty"`
	By      string `json:"by,omitempty"`
	At      string `json:"at,omitempty"`
	Crew    string `json:"crew,omitempty"`
	Roles   []Role `json:"roles"`
}

// Role is one role: the mode it starts in and why; for one that is up, the mode it runs in, and Stale when that is one from before
// the switch.
type Role struct {
	Role  string `json:"role"`
	Mode  string `json:"mode"`
	Why   string `json:"why"`
	Up    bool   `json:"up"`
	Runs  string `json:"runs,omitempty"`
	Stale bool   `json:"stale,omitempty"`
}

// Read is what holds now. warn hears of a choice that does not read, which counts as off.
func Read(a *cli.App, warn io.Writer) (View, error) {
	var v View

	err := a.ReadState(func(s *shift.Shift) error {
		ch, err := s.Crew.Layout().ReadBypass()
		if err != nil {
			fmt.Fprintln(warn, "zmina: warning:", err)
		}

		v = View{Machine: ch.Choice, By: ch.By, Crew: s.Crew.BypassKey, Roles: []Role{}}
		if !ch.At.IsZero() {
			v.At = ch.At.In(s.Crew.Location()).Format("Mon 2 Jan 15:04")
		}

		for _, view := range s.Views() {
			r, err := s.Role(view.Role)
			if err != nil || r.IsPass() {
				continue
			}

			row := Role{Role: view.Role, Up: view.State == shift.PresenceUp}
			row.Mode, row.Why = s.Crew.BypassOf(r, ch)

			if row.Up {
				row.Runs, row.Stale = shift.StartedIn(s.State.Role(view.Role)), s.BypassStale(view.Role)
			}

			v.Roles = append(v.Roles, row)
		}

		return nil
	})

	return v, err
}

// Switch keeps this machine's choice (on, off, or "" to go by the crew file) and starts again the roles that can be now; now cuts
// the turns that run. The choice is written first: whatever stops this after that, the beat starts the rest. The caller has checked that
// it is the owner.
func Switch(a *cli.App, want, by string, now bool) error {
	var restarts []shift.Restart

	err := a.WithState(func(s *shift.Shift) error {
		s.By = by

		if err := s.Crew.Layout().WriteBypass(crew.BypassChoice{Choice: want, By: by, At: s.Now()}); err != nil {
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
	if err != nil || len(restarts) == 0 {
		return err
	}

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
		s.By = by

		for _, r := range restarts {
			fmt.Fprintln(a.Out, s.FinishRestart(r))
		}

		return nil
	})
}
