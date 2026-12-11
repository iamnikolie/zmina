package cmd

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Every command says in its help line what it does, and every top-level one sits in a help group.
func TestEveryCommandHasAHelpLineAndAGroup(t *testing.T) {
	root := NewRoot(io.Discard, io.Discard)

	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		if !c.Hidden && c != root {
			assert.NotEmpty(t, c.Short, "%s has no help line", c.CommandPath())
		}

		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)

	ids := map[string]bool{}
	for _, g := range root.Groups() {
		ids[g.ID] = true
	}

	for _, c := range root.Commands() {
		assert.True(t, ids[c.GroupID], "%s is in no help group", c.Name())
	}
}

// up --fresh on a role that is up names restart, which does what the flag asked.
func TestUpFreshOnARoleThatIsUpNamesRestart(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux")
	}

	file := testCrew(t, "  dev: {}\n")

	_, _, err := zm(t, file, "up", "dev")
	require.NoError(t, err)

	t.Cleanup(func() { _, _, _ = zm(t, file, "down", "dev") })

	_, _, err = zm(t, file, "up", "dev", "--fresh")
	require.ErrorContains(t, err, "zmina restart dev --fresh")

	_, _, err = zm(t, file, "up", "dev")
	require.ErrorContains(t, err, "zmina attach dev", "a plain up keeps pointing at attach")
}

// zmHelp runs one command line on a fresh tree, with no crew flag of its own.
func zmHelp(t *testing.T, args ...string) (string, error) {
	t.Helper()

	var out bytes.Buffer

	root := NewRoot(&out, io.Discard)
	root.SetArgs(args)
	err := root.Execute()

	return out.String(), err
}

// zmina, zmina --help and zmina help list the owner's commands, exactly these, and one line to the rest.
func TestOwnerHelpListsTheOwnersCommands(t *testing.T) {
	want := []string{"ls", "attach", "peek", "send", "todo", "decisions", "later", "remind", "show", "log", "doc", "ui", "usage", "limits", "up", "down"}

	for _, args := range [][]string{{}, {"--help"}, {"-h"}, {"help"}} {
		out, err := zmHelp(t, args...)
		require.NoError(t, err)

		_, list, ok := strings.Cut(out, "For the owner:\n")
		require.True(t, ok, "%v: %s", args, out)
		list, rest, _ := strings.Cut(list, "\n\n")

		var names []string
		for _, l := range strings.Split(list, "\n") {
			names = append(names, strings.Fields(l)[0])
		}

		assert.Equal(t, want, names, "%v", args)
		assert.Contains(t, rest, "zmina help all")
		assert.Contains(t, rest, "zmina skill")
		assert.NotRegexp(t, `(?m)^\s+--config`, out)
		assert.NotRegexp(t, `(?m)^  completion\s`, out)
	}
}

// The owner's page gives each command one short line; zmina help <command> and zmina <command> --help keep its whole
// description.
func TestOwnerHelpLinesAreShortAndHelpKeepsTheWholeText(t *testing.T) {
	out, err := zmHelp(t, "--help")
	require.NoError(t, err)

	_, list, _ := strings.Cut(out, "For the owner:\n")
	list, _, _ = strings.Cut(list, "\n\n")
	lines := strings.Split(list, "\n")
	require.Len(t, lines, len(ownerCommands))

	for i, l := range lines {
		n := ownerCommands[i]
		require.NotEmpty(t, ownerLines[n], "%s has no owner line", n)
		assert.Equal(t, n, strings.Fields(l)[0])
		assert.True(t, strings.HasSuffix(l, "  "+ownerLines[n]), "%q", l)
		assert.LessOrEqual(t, len(l), 70, "%q", l)
	}

	assert.Len(t, ownerLines, len(ownerCommands), "an owner line for a command not on the page")

	root := NewRoot(io.Discard, io.Discard)

	for _, n := range ownerCommands {
		c, _, err := root.Find([]string{n})
		require.NoError(t, err)

		whole := c.Long
		if whole == "" {
			whole = c.Short
		}

		for _, args := range [][]string{{"help", n}, {n, "--help"}} {
			got, err := zmHelp(t, args...)
			require.NoError(t, err)
			assert.Contains(t, got, strings.TrimSpace(whole), "%v", args)
		}
	}
}

// zmina help all lists every command that is not hidden, by group; completion and --config are hidden and still work.
func TestHelpAllListsEveryVisibleCommand(t *testing.T) {
	out, err := zmHelp(t, "help", "all")
	require.NoError(t, err)

	for _, c := range NewRoot(io.Discard, io.Discard).Commands() {
		if !c.IsAvailableCommand() {
			continue
		}

		assert.Regexp(t, regexp.MustCompile(`(?m)^  `+regexp.QuoteMeta(c.Name())+`\s`), out, "help all lists %s", c.Name())
	}

	assert.Regexp(t, `(?m)^  help\s`, out)
	assert.Contains(t, out, "--crew")
	assert.NotRegexp(t, `(?m)^\s+--config`, out)
	assert.NotRegexp(t, `(?m)^  completion\s`, out)

	one, err := zmHelp(t, "help", "todo")
	require.NoError(t, err)
	assert.Contains(t, one, "zmina todo [command]")

	_, err = zmHelp(t, "help", "no-such-command")
	require.ErrorContains(t, err, "zmina help all")

	comp, err := zmHelp(t, "completion", "zsh")
	require.NoError(t, err)
	assert.Contains(t, comp, "zmina")

	// --config still picks ~/.zmina/<name>/crew.yaml.
	file := testCrew(t, "")
	raw, err := os.ReadFile(file)
	require.NoError(t, err)

	acme := filepath.Join(os.Getenv("HOME"), ".zmina", "acme", "crew.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(acme), 0o700))
	require.NoError(t, os.WriteFile(acme, raw, 0o600))

	_, _, err = zm(t, acme, "todo", "add", "Which logo for acme?", "--title", "logo")
	require.NoError(t, err)

	byConfig, err := zmHelp(t, "--config", "acme", "todo", "ls")
	require.NoError(t, err)
	assert.Contains(t, byConfig, "logo")
}
