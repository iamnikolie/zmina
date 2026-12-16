// Package roleops stops, restarts and pauses roles on behalf of the command line and cockpit.
package roleops

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/shift"
)

// RejectedWhy is a refusal's reason without the word refused it starts with.
func RejectedWhy(reason string) string {
	return strings.TrimPrefix(reason, mesh.ErrRefused.Error()+": ")
}

// UpSettle is how long up waits before it says a resumed role is up: long enough for claude to refuse a conversation.
var UpSettle = 1500 * time.Millisecond

// DeadWhy is the last screen line of a role whose process has ended, empty while it runs.
func DeadWhy(s *shift.Shift, name string) string {
	for _, v := range s.Views() {
		if v.Role != name || v.State != shift.PresenceDead {
			continue
		}

		screen, _ := s.Tmux.Capture(name, 20)
		if l := shift.LastLine(screen); l != "" {
			return l
		}

		return "its process exited"
	}

	return ""
}

// DownRoles ends roles in three steps so the wait for /exit happens outside the lock: begin every down under it,
// wait up to ExitWait without it, then finish under it again. quietNotUp skips roles that were not up.
func DownRoles(a *cli.App, names func(s *shift.Shift) ([]string, error), o shift.DownOptions, quietNotUp, routine bool) error {
	var (
		begun, waitFor []string
		errs           []error
	)

	err := a.WithState(func(s *shift.Shift) error {
		list, err := names(s)
		if err != nil {
			return err
		}

		for _, n := range list {
			wait, err := s.BeginDown(n, o)
			if err != nil {
				if !quietNotUp || !errors.Is(err, shift.ErrNotUp) {
					errs = append(errs, err)
				}

				continue
			}

			// A down by a seat of the crew of a seat with no open task is a routine one, not a down on purpose (zmina down only).
			if routine {
				s.ReleaseRoutineDown(n)
			}

			begun = append(begun, n)
			if wait {
				waitFor = append(waitFor, n)
			}
		}

		return nil
	})
	if err != nil {
		return err
	}

	if len(waitFor) > 0 {
		s, err := a.NewShift()
		if err != nil {
			return err
		}

		s.WaitGone(waitFor, shift.ExitWait)
	}

	if len(begun) > 0 {
		err = a.WithState(func(s *shift.Shift) error {
			for _, n := range begun {
				if err := s.FinishDown(n); err != nil {
					errs = append(errs, err)

					continue
				}

				fmt.Fprintln(a.Out, n, "down")
			}

			return nil
		})
	}

	return errors.Join(append(errs, err)...)
}

// Restart ends a role and starts it again with opts, in three steps like downRoles so that the wait for /exit happens
// outside the lock: begin the down (with the record of the rotation it is), wait, then finish it and start the role in one hold
// of the lock. A role that is not up is only started. A fresh start of a role that holds tasks hands them to it.
func Restart(a *cli.App, name string, opts shift.UpOptions, clear bool) error {
	var (
		begun, wait bool
		claim       time.Time
	)

	err := a.WithState(func(s *shift.Shift) error {
		if _, err := s.Role(name); err != nil {
			return err
		}

		var err error

		wait, claim, err = s.BeginRotationDown(name, shift.KindManual, shift.DownOptions{Force: true, Clear: clear})

		switch {
		case errors.Is(err, shift.ErrNotUp):
			return nil
		case err != nil:
			return err
		}

		begun = true

		return nil
	})
	if err != nil {
		return err
	}

	if wait {
		s, err := a.NewShift()
		if err != nil {
			return err
		}

		s.WaitGone([]string{name}, shift.ExitWait)
	}

	return a.WithState(func(s *shift.Shift) error {
		id := ""

		if begun {
			var err error

			if id, err = s.FinishRotationDown(name, claim); err != nil {
				return err
			}

			fmt.Fprintln(a.Out, name, "down")
		}

		err := s.StartRotation(name, id, opts, shift.KindManual)
		if err == nil || errors.Is(err, shift.ErrPartial) {
			// Up: a hand-out that failed is the error, and what was done is kept.
			fmt.Fprintln(a.Out, name, "restarted")
		}

		return err
	})
}
