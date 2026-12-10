package cmd

import (
	"errors"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// usageHint is a refusal of a command line, cobra's words kept and the command's usage line (and, for a flag it does not have, its
// flag names) after them, so that the one line says what to type instead. It unwraps to what cobra said.
type usageHint struct {
	err  error
	text string
}

func (h usageHint) Error() string { return h.text }

func (h usageHint) Unwrap() error { return h.err }

// flagNamesShown is how many characters of flag names an unknown flag's refusal lists before it points at --help: one line, no help page.
const flagNamesShown = 200

// withUsage says what a command line got wrong as cobra does, then how the command is used:
// `unknown flag: --state for zmina task set; usage: zmina task set <id> [state] [flags]; flags: --note, --on, --role, ...`. A flag the
// command does not have is followed by the flags it has (a group of commands: the commands under it); anything else by the usage alone.
func withUsage(c *cobra.Command, err error, flags bool) error {
	text := err.Error()
	if !strings.Contains(text, c.CommandPath()) {
		text += " for " + c.CommandPath()
	}

	if c.HasAvailableSubCommands() && len(strings.Fields(c.Use)) == 1 {
		// A command that only groups others: its run prints its help, and its own use line has no words to say it by.
		text += "; usage: " + c.CommandPath() + " <command> [flags]"
	} else {
		text += "; usage: " + c.UseLine()
	}

	if flags {
		if names := flagNames(c); names != "" {
			text += "; flags: " + names
		} else if subs := commandNames(c); subs != "" {
			text += "; commands: " + subs
		}
	}

	return usageHint{err: err, text: text}
}

// flagNames lists the flags a command has of its own (the ones every command takes are left out), by name, a short name after the
// long one, cut after flagNamesShown characters with where the rest is.
func flagNames(c *cobra.Command) string {
	var names []string

	c.LocalFlags().VisitAll(func(f *pflag.Flag) {
		if f.Hidden || f.Name == "help" {
			return
		}

		name := "--" + f.Name
		if f.Shorthand != "" {
			name += "/-" + f.Shorthand
		}

		names = append(names, name)
	})

	var shown, size int

	for _, n := range names {
		if size > flagNamesShown {
			break
		}

		size += len(n) + 2
		shown++
	}

	list := strings.Join(names[:shown], ", ")
	if shown < len(names) {
		list += ", ... (" + c.CommandPath() + " --help lists all)"
	}

	return list
}

// commandNames lists the commands under a group of commands, by name.
func commandNames(c *cobra.Command) string {
	var names []string

	for _, s := range c.Commands() {
		if s.IsAvailableCommand() {
			names = append(names, s.Name())
		}
	}

	return strings.Join(names, ", ")
}

// flagRefusal is the root's SetFlagErrorFunc, inherited by every command: a flag cobra could not read gets the command's usage line,
// and an unknown one its flags.
func flagRefusal(c *cobra.Command, err error) error {
	if err == nil {
		return nil
	}

	text := err.Error()

	return withUsage(c, err, strings.HasPrefix(text, "unknown flag") || strings.HasPrefix(text, "unknown shorthand flag"))
}

// cobraArgsErrors are the starts of what cobra's own positional validators (NoArgs, ExactArgs, MinimumNArgs, MaximumNArgs, RangeArgs,
// OnlyValidArgs) refuse with. A command's own validator says what it means in its own words, which stay as they are.
var cobraArgsErrors = []string{"accepts ", "requires at least ", "unknown command ", "invalid argument "}

// wrapArgErrors gives every command under c (and c) its positional validator's refusals with the command's usage line after them, where
// the validator is cobra's. A command with no validator takes any words and has nothing to refuse; one with commands under it refuses
// a stray word in its own way (noSubcommand, with the commands meant), which stays as it is.
func wrapArgErrors(c *cobra.Command) {
	if check := c.Args; check != nil && !c.HasSubCommands() {
		c.Args = func(cmd *cobra.Command, args []string) error {
			err := check(cmd, args)
			if err == nil || !cobraArgsError(err) {
				return err
			}

			return withUsage(cmd, err, false)
		}
	}

	for _, s := range c.Commands() {
		wrapArgErrors(s)
	}
}

func cobraArgsError(err error) bool {
	var hint usageHint
	if errors.As(err, &hint) {
		return false
	}

	text := err.Error()

	for _, p := range cobraArgsErrors {
		if strings.HasPrefix(text, p) {
			return true
		}
	}

	return false
}
