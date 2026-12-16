package roleops

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/iamnikolie/zmina/internal/alarm"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/spf13/cobra"
)

// ReadNote reads --note: a file, or - for stdin; empty is no note.
func ReadNote(in io.Reader, path string) (string, error) {
	var (
		raw []byte
		err error
	)

	switch path {
	case "":
		return "", nil
	case "-":
		raw, err = io.ReadAll(in)
	default:
		raw, err = os.ReadFile(crew.ExpandHome(path))
	}

	if err != nil {
		return "", fmt.Errorf("--note: %w", err)
	}

	return strings.TrimSpace(string(raw)), nil
}

// SleepRole puts a role down holding what it holds and wakes it at until (zmina down <role> --until): it starts on its last
// conversation and is told note, a file or - for cmd's stdin, with Enter.
func SleepRole(a *cli.App, cmd *cobra.Command, name, until, note string, clear bool) error {
	body, err := ReadNote(cmd.InOrStdin(), note)
	if err != nil {
		return err
	}

	var (
		al   alarm.Alarm
		wait bool
		line string
	)

	err = a.WithState(func(s *shift.Shift) error {
		when, err := alarm.When(until, s.Now(), s.Clock())
		if err != nil {
			return err
		}

		if al, wait, err = s.Sleep(name, when, until, body, shift.DownOptions{Clear: clear}); err != nil {
			return err
		}

		line = fmt.Sprintf("%s asleep until %s · %s", name, cli.AlarmTime(s, al.At), al.ID)
		if tasks := HeldBy(s, name); len(tasks) > 0 {
			line += " · holds " + strings.Join(tasks, ", ")
		}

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

		if err := a.WithState(func(s *shift.Shift) error { return s.FinishDown(name) }); err != nil {
			return err
		}
	}

	fmt.Fprintln(a.Out, line)

	return nil
}

// HeldBy is the ids of the active tasks the role name holds.
func HeldBy(s *shift.Shift, name string) []string {
	var out []string

	for _, t := range s.Tasks.Active() {
		if t.Role == name {
			out = append(out, t.ID)
		}
	}

	return out
}
