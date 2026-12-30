package shifting

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/bypassing"
	"github.com/iamnikolie/zmina/internal/crew"
)

func init() { commands.Add(cli.GroupOwner, build((*area).bypassCommand)) }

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

func (a *area) switchBypass(want string, now bool) error {
	if err := bypassing.Switch(a.App, want, cli.By(), now); err != nil {
		return err
	}

	v, err := bypassing.Read(a.App, a.Err)
	if err != nil {
		return err
	}

	var waits []string

	for _, r := range v.Roles {
		if r.Stale {
			waits = append(waits, r.Role)
		}
	}

	if len(waits) > 0 {
		fmt.Fprintf(a.Out, "still in the old mode, started again when their turn ends: %s\n", strings.Join(waits, ", "))
	}

	return nil
}

func (a *area) showBypass(asJSON bool) error {
	v, err := bypassing.Read(a.App, a.Err)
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
