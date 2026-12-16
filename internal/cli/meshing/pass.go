package meshing

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/pass"
	"github.com/spf13/cobra"
)

// passSeatTimeout is how long one dispatcher run may take.
const passSeatTimeout = 3 * time.Minute

// passZminaTimeout is how long one zmina command of the pass may take.
const passZminaTimeout = 2 * time.Minute

func init() { commands.Add(cli.GroupSetup, build((*area).passCommand)) }

// passCommand is the console process of the dispatcher pass (runtime: pass) in its tmux pane.
func (a *area) passCommand() *cobra.Command {
	var o pass.Options

	c := &cobra.Command{Use: "_pass", Hidden: true, Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if o.Model == "" {
				o.Model = "sonnet"
			}

			seat := lesson.ClaudeSeatWithin(os.Getenv("CLAUDE_CONFIG_DIR"), o.Model, passSeatTimeout)
			o.Seat = func(ctx context.Context, prompt, schema string, budget float64, out any) (float64, error) {
				dir, err := os.MkdirTemp("", "zmina-pass-")
				if err != nil {
					return 0, err
				}
				defer func() { _ = os.RemoveAll(dir) }()

				// A run that gave nothing back (no login, no network, stopped) reports no cost: it is counted at nothing, not at
				// its whole budget as the triage counts it, so that an hour offline does not spend the day.
				raw, err := seat(ctx, dir, prompt, schema, budget)
				if err != nil && len(raw) == 0 {
					return 0, err
				}

				// What it printed says its cost and its error (is_error) itself.
				return lesson.Ask(ctx, func(context.Context, string, string, string, float64) ([]byte, error) {
					return raw, nil
				}, dir, prompt, schema, budget, out)
			}
			o.Zmina = passZmina
			// The crew file is read for each batch: an order or a note added to it holds from the next batch on.
			o.Rules = func() pass.Rules {
				c, err := a.LoadCrew()
				if err != nil {
					return pass.Rules{}
				}

				return pass.RulesOf(c)
			}
			if c, err := a.LoadCrew(); err == nil {
				// A crew of an organization: home's dispatcher acts for it, or this one stands in (internal/pass, org.go).
				if c.Org != "" {
					last := localnode.DispatchStandOf(c, a.CrewKey(), time.Now())
					o.Org = passOrg{A: a, Dir: o.Dir, Last: &last}
				}

				log := cli.EventLog(c)
				o.Log = func(event, detail string) {
					_ = log.Add(events.Event{Role: o.Role, Event: event, By: o.Role, Detail: detail})
				}
			}

			return pass.Run(o, os.Stdin, a.Out)
		},
	}

	c.Flags().StringVar(&o.Name, "session", "", "Role session name")
	c.Flags().StringVar(&o.Role, "role", "", "Crew role key")
	c.Flags().StringVar(&o.Dir, "state-dir", "", "The pass's state directory")
	c.Flags().StringVar(&o.Model, "model", "", "Model of each run")
	c.Flags().Float64Var(&o.Budget, "budget", 0, "What the runs may cost a day, API-equivalent dollars")

	return c
}

// passZmina runs one zmina command as the dispatcher: this binary, the seat's environment (ZMINA_CREW, ZMINA_ROLE).
func passZmina(parent context.Context, args ...string) (string, error) {
	bin, err := os.Executable()
	if err != nil {
		bin = "zmina"
	}

	return passRun(parent, bin, args...)
}

// passRun runs bin with args as passZmina runs zmina: its output, and a passError when it fails.
func passRun(parent context.Context, bin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(parent, passZminaTimeout)
	defer cancel()

	var out bytes.Buffer

	c := exec.CommandContext(ctx, bin, args...)
	c.Stdout, c.Stderr = &out, &out

	if err := c.Run(); err != nil {
		return out.String(), &passError{err: err, out: out.String()}
	}

	return out.String(), nil
}

// passError is a zmina command that failed, with what it said.
type passError struct {
	err error
	out string
}

// Unwrap is the command's own error: its exit code, a refusal's among them (word.RefusedExit).
func (e *passError) Unwrap() error { return e.err }

func (e *passError) Error() string {
	if s := bytes.TrimSpace([]byte(e.out)); len(s) > 0 {
		if len(s) > 300 {
			s = s[len(s)-300:]
		}

		return e.err.Error() + ": " + string(s)
	}

	return e.err.Error()
}
