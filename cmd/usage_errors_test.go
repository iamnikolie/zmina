package cmd

import (
	"errors"
	"strings"
	"testing"

	"github.com/iamnikolie/zmina/internal/cli"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A flag a command does not have is refused with the command's usage line and its flags, on the one line cobra's error is.
func TestFlagRefusalNamesTheUsageAndTheFlagsOfTheCommand(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	out, errOut, err := zm(t, file, "task", "set", "T-1", "--state", "waiting")
	require.Error(t, err)
	assert.Empty(t, out)
	assert.Regexp(t, `^unknown flag: --state for zmina task set; usage: zmina task set <id> \[state\] \[flags\]; flags: --budget, --check, `, err.Error())
	assert.Contains(t, err.Error(), "--note, --on, --project, --ref, --role, --title, --unref, --url")
	assert.NotContains(t, err.Error(), "\n")
	assert.NotContains(t, err.Error(), "--help,", "the flags every command takes are not listed")
	assert.NotContains(t, err.Error(), "--crew", "nor the root's")
	assert.Equal(t, "Error: "+err.Error()+"\n", errOut, "one line on the error stream, no usage page")

	var unknown interface{ Unwrap() error }
	require.ErrorAs(t, err, &unknown)
	assert.Equal(t, "unknown flag: --state", unknown.Unwrap().Error(), "cobra's own error is under it")
}

func TestFlagRefusalCoversShortFlagsAndFlagsWithoutValues(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	_, _, err := zm(t, file, "grep", "-n", "x")
	require.Error(t, err)
	assert.Regexp(t, `^unknown shorthand flag: 'n' in -n for zmina grep; usage: zmina grep <regex> \[path\.\.\.\] \[flags\]; flags: --count/-c, --fixed/-F, `, err.Error())

	// A flag that is there and wants a value gets the usage; its flags are not what was wrong.
	_, _, err = zm(t, file, "task", "set", "T-1", "--note")
	require.Error(t, err)
	assert.Equal(t, "flag needs an argument: --note for zmina task set; usage: zmina task set <id> [state] [flags]", err.Error())
}

// A command with many flags names the first ones, then where the rest is, so the line stays a line.
func TestFlagRefusalCutsALongListOfFlags(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	_, _, err := zm(t, file, "seat", "add", "--nope")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown flag: --nope for zmina seat add; usage: zmina seat add <role> [flags]; flags: --about, ")
	assert.True(t, strings.HasSuffix(err.Error(), ", ... (zmina seat add --help lists all)"), err.Error())
	assert.Less(t, len(err.Error()), 500)
}

// A command that only groups others lists them in place of flags it does not have.
func TestFlagRefusalOnAGroupNamesItsCommands(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	_, _, err := zm(t, file, "task", "--nope")
	require.Error(t, err)
	assert.Regexp(t, `^unknown flag: --nope for zmina task; usage: zmina task <command> \[flags\]; commands: accept, .*, set, show$`, err.Error())
}

func TestArgsRefusalNamesTheUsage(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"task", "done", "T-1", "a note"}, "accepts 1 arg(s), received 2 for zmina task done; usage: zmina task done <id> [flags]"},
		{[]string{"lines", "show", "in-1", "in-2"}, "accepts at most 1 arg(s), received 2 for zmina lines show; usage: zmina lines show [<id> | S-n] [flags]"},
		{[]string{"version", "now"}, `unknown command "now" for "zmina version"; usage: zmina version [flags]`},
	} {
		_, errOut, err := zm(t, file, tc.args...)
		require.Error(t, err, "%v", tc.args)
		assert.Equal(t, tc.want, err.Error(), "%v", tc.args)
		assert.Equal(t, "Error: "+tc.want+"\n", errOut, "%v", tc.args)
	}

	_, _, err := zm(t, file, "todo", "add")
	require.Error(t, err)
	assert.Regexp(t, `^requires at least 1 arg\(s\), only received 0 for zmina todo add; usage: zmina todo add <text\.\.\.> `, err.Error())
}

// A word after a group of commands keeps the refusal that names the commands meant, and a command's own validator keeps its own words.
func TestArgsRefusalLeavesAGroupsAndACommandsOwnWords(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	_, _, err := zm(t, file, "todo", "nonsense")
	require.EqualError(t, err, `unknown command "nonsense" for "zmina todo"`)

	own := &cobra.Command{Use: "own <x>", Args: func(*cobra.Command, []string) error { return errors.New("give it an x") }}
	root := &cobra.Command{Use: "zmina"}
	root.AddCommand(own)
	cli.WrapArgErrors(root)
	assert.EqualError(t, own.Args(own, nil), "give it an x")
}

// The refusals of cobra's own validators are the ones that get the usage: if a cobra release says them otherwise, this fails and the list
// in cobraArgsErrors is brought up to date.
func TestArgsRefusalRecognisesEveryCobraValidator(t *testing.T) {
	for name, check := range map[string]cobra.PositionalArgs{
		"NoArgs":        cobra.NoArgs,
		"ExactArgs":     cobra.ExactArgs(2),
		"MinimumNArgs":  cobra.MinimumNArgs(2),
		"MaximumNArgs":  cobra.MaximumNArgs(0),
		"RangeArgs":     cobra.RangeArgs(2, 3),
		"OnlyValidArgs": cobra.OnlyValidArgs,
		"MatchAll":      cobra.MatchAll(cobra.ExactArgs(2), cobra.OnlyValidArgs),
	} {
		c := &cobra.Command{Use: "thing <x>", ValidArgs: []string{"a"}, Args: check}
		root := &cobra.Command{Use: "zmina"}
		root.AddCommand(c)
		cli.WrapArgErrors(root)

		err := c.Args(c, []string{"b"})
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), "; usage: zmina thing <x>", name)
	}
}
