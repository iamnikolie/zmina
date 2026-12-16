package meshing

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/peercli"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"golang.org/x/term"
)

// remoteWord is what a word sent to another node's command line may be: role names, flags and numbers, never
// anything its shells would read.
var remoteWord = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._#=,:+-]*$|^--?[A-Za-z][A-Za-z0-9-]*(=[A-Za-z0-9._#,:+-]*)?$`)

// remote runs cmd on the crew an address names, when args start with one: on this node it aims this run at that
// crew and returns false so the command goes on here; on another it runs the far zmina through the node's address
// (the command line `zmina node peer add` stored) with the same arguments and flags, and returns true. interactive
// runs it on this terminal (ssh -t), for attach.
func (a *area) remote(cmd *cobra.Command, args []string, interactive bool) (bool, []string, error) {
	ad, rest, ok, err := peercli.SplitAddress(args)
	if err != nil || !ok {
		return false, rest, err
	}

	// The command as the far zmina is to read it: task ls, not ls.
	path := strings.Fields(cmd.CommandPath())[1:]

	// Said here, not by a far zmina's arity error.
	switch name := strings.Join(path, " "); name {
	case "ls":
	case "task ls":
		if len(rest) != 0 {
			return false, nil, errors.New("task ls takes nothing after the address: zmina task ls <node>/<crew>")
		}
	case "task show":
		if len(rest) != 1 {
			return false, nil, errors.New("task show takes a task after the address: zmina task show <node>/<crew> <id>")
		}
	case "work ls":
		if len(rest) != 0 {
			return false, nil, errors.New("work ls takes nothing after the address: zmina work ls <node>/<crew>")
		}
	case "work show":
		if len(rest) != 1 {
			return false, nil, errors.New("work show takes a work after the address: zmina work show <node>/<crew> <id>")
		}
	case "attach":
		if d, _ := cmd.Flags().GetBool("dispatcher"); d && len(rest) != 0 {
			return false, nil, errors.New("attach --dispatcher takes no role: zmina attach <node>/<crew> --dispatcher")
		} else if !d && len(rest) != 1 {
			return false, nil, errors.New("attach takes a role after the address: zmina attach <node>/<crew> <role>")
		}
	default:
		if len(rest) != 1 {
			return false, nil, fmt.Errorf("%s takes a role after the address: zmina %s <node>/<crew> <role>", name, name)
		}
	}

	me, err := localnode.Open()
	if err != nil {
		return false, nil, fmt.Errorf("%s: this machine is no node (zmina node init): %w", ad, err)
	}

	if ad.Node == me.Name {
		c, err := localnode.LocalCrew(ad.Crew)
		if err != nil {
			return false, nil, fmt.Errorf("%s: %w", ad, err)
		}

		a.CrewFile = c.Path

		return false, rest, nil
	}

	addr, err := peercli.PeerAddr(me, ad.Node)
	if err != nil {
		return false, nil, err
	}

	selector, err := farCrew(addr, ad)
	if err != nil {
		return false, nil, err
	}

	words := []string{}

	words = append(words, path...)
	words = append(words, rest...)
	// The command's own flags as given (LocalFlags is a fresh set: it knows no flag was set); --crew and --config
	// are this node's.
	local := cmd.LocalFlags()
	cmd.Flags().Visit(func(f *pflag.Flag) {
		if local.Lookup(f.Name) != nil {
			words = append(words, "--"+f.Name+"="+f.Value.String())
		}
	})

	for _, w := range words {
		if !remoteWord.MatchString(w) {
			return false, nil, fmt.Errorf("%q cannot go to another node's command line: plain names, flags and numbers only", w)
		}
	}

	words = append(selector, words...)

	var c *exec.Cmd

	// paste is where an image pasted into the terminal is sent: an attach has it (runRemote), nothing else is interactive.
	var paste *pasteTarget

	if interactive {
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			return false, nil, fmt.Errorf("no terminal here; run it in one: zmina %s %s", cmd.Name(),
				strings.Join(slices.Concat(args, words[len(selector)+len(path)+len(rest):]), " "))
		}

		if c, err = mesh.OwnerCommand(context.Background(), addr, true, words...); err != nil {
			return false, nil, fmt.Errorf("%s: %w", ad.Node, err)
		}

		c.Stdin = os.Stdin

		if cmd.Name() == "attach" && os.Getenv(pasteOffEnv) != "off" {
			paste = &pasteTarget{node: ad.Node, addr: addr, selector: selector}
			if d, _ := cmd.Flags().GetBool("dispatcher"); d {
				paste.dispatcher = true
			} else {
				paste.role = rest[0]
			}
		}
	} else if c, err = mesh.OwnerCommand(context.Background(), addr, false, words...); err != nil {
		return false, nil, fmt.Errorf("%s: %w", ad.Node, err)
	}

	c.Stdout, c.Stderr = a.Out, a.Err

	if err := a.runRemote(c, paste); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() > 0 {
			// The far zmina said why on stderr already.
			cmd.SilenceErrors, cmd.SilenceUsage = true, true

			return true, nil, &cli.ExitError{Code: ee.ExitCode(), Msg: fmt.Sprintf("%s: exit %d", ad, ee.ExitCode())}
		}

		// Stopped by a signal of this terminal's: the exit code of a shell for it, the far zmina's attach hung up.
		if code, ok := signalExit(err); ok {
			cmd.SilenceErrors, cmd.SilenceUsage = true, true

			return true, nil, &cli.ExitError{Code: code, Msg: fmt.Sprintf("%s: %v", ad, err)}
		}

		return true, nil, fmt.Errorf("%s: %w", ad, err)
	}

	return true, nil, nil
}

// farCrew asks the far node for its crews (zmina node ls --json there) and returns the words that select the one the
// address names: --crew <its file> when the far node says where its crews are (every zmina reads --crew alike, and
// $ZMINA_CREW there cannot pick another crew), else --config <crew> for a named crew — what every zmina reads as
// ~/.zmina/<crew>. A far zmina that names no files cannot be told its default crew apart from its $ZMINA_CREW or a
// crew dir named default, so <node>/default is refused there, never guessed.
func farCrew(addr mesh.Addr, ad mesh.Address) ([]string, error) {
	return peercli.FarCrewCtx(context.Background(), addr, ad)
}
