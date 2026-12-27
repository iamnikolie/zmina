package meshing

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"syscall"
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

// passSettle is how long the zmina on disk must have stood unchanged before the pass goes on as it: an install under
// way is not started half written.
const passSettle = 20 * time.Second

// passRenewedEnv marks a pass that went on from an older zmina (passRenewer): the new one logs it and drops the mark.
const passRenewedEnv = "ZMINA_PASS_RENEWED"

// passExec replaces this process with the program at path: the same arguments, console and pid, env as its
// environment. It returns only when that failed. A var for the tests.
var passExec = func(path string, env []string) error { return syscall.Exec(path, os.Args, env) }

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

			// A zmina installed while this pass runs: it goes on as the new one, as the courier starts again on it. The
			// ticker's beats are new processes already; the pass is the one that lives across an install.
			if os.Getenv(passRenewedEnv) != "" {
				_ = os.Unsetenv(passRenewedEnv)

				if o.Log != nil {
					o.Log("pass-renew", "the pass goes on as the zmina installed since it started")
				}
			}

			if exe, err := os.Executable(); err == nil {
				o.Renew = passRenewer(func() (fileSig, error) { return statSig(exe) }, exe, time.Now)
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

// passRenewer is pass.Options.Renew for this process, whose program is the file at path, stat'ed by stat: once the file
// is no longer the one the process started from, and has stood as it is for passSettle, the process goes on as it
// (passExec) and nothing returns. A file that cannot be stat'ed at the start is not watched (nil). A new program that
// could not be started is an error, and is tried again at each ask: the next install is a change like any other.
func passRenewer(stat func() (fileSig, error), path string, now func() time.Time) func() error {
	at, err := stat()
	if err != nil || !at.Present {
		return nil
	}

	var (
		seen  fileSig
		since time.Time
	)

	return func() error {
		cur, err := stat()
		if err != nil || !cur.Present || cur == at {
			seen, since = fileSig{}, time.Time{}

			return nil
		}

		if cur != seen {
			seen, since = cur, now()

			return nil
		}

		if now().Sub(since) < passSettle {
			return nil
		}

		if err := passExec(path, append(os.Environ(), passRenewedEnv+"=1")); err != nil {
			return fmt.Errorf("a newer zmina is installed and could not be started (%w): the pass serves on as the one it "+
				"started from, which may refuse a crew file the new one reads; zmina restart of this role starts it anew", err)
		}

		return nil
	}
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
