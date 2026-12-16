package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// UsageHint is a refusal of a command line, cobra's words kept and the command's usage line (and, for a flag it does not have, its
// flag names) after them, so that the one line says what to type instead. It unwraps to what cobra said.
type UsageHint struct {
	err  error
	text string
}

func (h UsageHint) Error() string { return h.text }

func (h UsageHint) Unwrap() error { return h.err }

// FlagNamesShown is how many characters of flag names an unknown flag's refusal lists before it points at --help: one line, no help page.
const FlagNamesShown = 200

// WithUsage says what a command line got wrong as cobra does, then how the command is used:
// `unknown flag: --state for zmina task set; usage: zmina task set <id> [state] [flags]; flags: --note, --on, --role, ...`. A flag the
// command does not have is followed by the flags it has (a group of commands: the commands under it); anything else by the usage alone.
func WithUsage(c *cobra.Command, err error, flags bool) error {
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
		if names := FlagNames(c); names != "" {
			text += "; flags: " + names
		} else if subs := CommandNames(c); subs != "" {
			text += "; commands: " + subs
		}
	}

	return UsageHint{err: err, text: text}
}

// FlagNames lists the flags a command has of its own (the ones every command takes are left out), by name, a short name after the
// long one, cut after flagNamesShown characters with where the rest is.
func FlagNames(c *cobra.Command) string {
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
		if size > FlagNamesShown {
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

// CommandNames lists the commands under a group of commands, by name.
func CommandNames(c *cobra.Command) string {
	var names []string

	for _, s := range c.Commands() {
		if s.IsAvailableCommand() {
			names = append(names, s.Name())
		}
	}

	return strings.Join(names, ", ")
}

// FlagRefusal is the root's SetFlagErrorFunc, inherited by every command: a flag cobra could not read gets the command's usage line,
// and an unknown one its flags.
func FlagRefusal(c *cobra.Command, err error) error {
	if err == nil {
		return nil
	}

	text := err.Error()

	return WithUsage(c, err, strings.HasPrefix(text, "unknown flag") || strings.HasPrefix(text, "unknown shorthand flag"))
}

// CobraArgsErrors are the starts of what cobra's own positional validators (NoArgs, ExactArgs, MinimumNArgs, MaximumNArgs, RangeArgs,
// OnlyValidArgs) refuse with. A command's own validator says what it means in its own words, which stay as they are.
var CobraArgsErrors = []string{"accepts ", "requires at least ", "unknown command ", "invalid argument "}

// WrapArgErrors gives every command under c (and c) its positional validator's refusals with the command's usage line after them, where
// the validator is cobra's. A command with no validator takes any words and has nothing to refuse; one with commands under it refuses
// a stray word in its own way (noSubcommand, with the commands meant), which stays as it is.
func WrapArgErrors(c *cobra.Command) {
	if check := c.Args; check != nil && !c.HasSubCommands() {
		c.Args = func(cmd *cobra.Command, args []string) error {
			err := check(cmd, args)
			if err == nil || !CobraArgsError(err) {
				return err
			}

			return WithUsage(cmd, err, false)
		}
	}

	for _, s := range c.Commands() {
		WrapArgErrors(s)
	}
}

func CobraArgsError(err error) bool {
	var hint UsageHint
	if errors.As(err, &hint) {
		return false
	}

	text := err.Error()

	for _, p := range CobraArgsErrors {
		if strings.HasPrefix(text, p) {
			return true
		}
	}

	return false
}

// NoSubcommand is the Args of a command that runs on its own and has commands under it: a word after it is no
// command of its, refused as cobra refuses one at the top, with the commands meant (cobra checks only the root so).
// help alone is let by: its run prints the help, as zmina help does at the top.
func NoSubcommand(cmd *cobra.Command, args []string) error {
	if len(args) == 0 || len(args) == 1 && args[0] == "help" {
		return nil
	}

	msg := fmt.Sprintf("unknown command %q for %q", args[0], cmd.CommandPath())

	if cmd.SuggestionsMinimumDistance <= 0 {
		cmd.SuggestionsMinimumDistance = 2 // cobra's default, which it sets only on the way to the root's suggestions
	}

	if meant := cmd.SuggestionsFor(args[0]); len(meant) > 0 {
		msg += "\n\nDid you mean this?\n"
		for _, m := range meant {
			msg += "\t" + m + "\n"
		}
	}

	return errors.New(msg)
}

// RefuseStrayWords gives every command under root that only groups others (no run of its own) noSubcommand: a word after it
// that is none of its commands is refused, exit 1, with the commands meant, where cobra printed the help and exited 0; with
// no word, or help, it prints its help as before.
func RefuseStrayWords(root *cobra.Command) {
	for _, c := range root.Commands() {
		if c.HasSubCommands() && c.Run == nil && c.RunE == nil && c.Args == nil {
			c.Args = NoSubcommand
			c.RunE = func(cmd *cobra.Command, _ []string) error { return cmd.Help() }
		}

		RefuseStrayWords(c)
	}
}
