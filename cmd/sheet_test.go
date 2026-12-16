package cmd

import (
	"io"
	"strings"
	"testing"

	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/shift"
)

// TestCommandSheetParsesAgainstTheCommandTree: the command sheet every role but the dispatcher hears at boot
// (shift.CommandSheet) is a promise that each line works. Every line is read by the real command tree: the command
// exists (a current name, not an old one), each flag exists and is not hidden or deprecated, and the arguments it is
// given are the ones the command takes. A renamed command or flag, or a changed argument order, fails here and not
// in a role's session.
func TestCommandSheetParsesAgainstTheCommandTree(t *testing.T) {
	var examples []string

	for _, line := range strings.Split(shift.CommandSheet, "\n") {
		if cmdline, _, ok := strings.Cut(line, " # "); ok {
			examples = append(examples, cmdline)
		}
	}

	assert.GreaterOrEqual(t, len(examples), 10, "a sheet of the commands a worker uses")
	assert.LessOrEqual(t, len(examples), 15, "a short sheet")

	seen := map[string]bool{}

	for _, example := range examples {
		words := sheetWords(t, example)
		require.Equal(t, "zmina", words[0], example)

		root := newRoot(&app{App: &cli.App{Out: io.Discard, Err: io.Discard}})
		c, rest, err := root.Find(words[1:])
		require.NoError(t, err, example)
		require.NotSame(t, root, c, "%s names a command", example)
		assert.NotContains(t, c.Annotations, cli.AliasTo, "%s: an old name; the sheet names the current command", example)
		assert.False(t, c.Hidden, example)
		assert.Empty(t, c.Deprecated, example)

		require.NoError(t, c.ParseFlags(rest), "%s: every flag exists", example)
		c.Flags().Visit(func(f *pflag.Flag) {
			assert.False(t, f.Hidden, "%s: --%s is hidden", example, f.Name)
			assert.Empty(t, f.Deprecated, "%s: --%s is deprecated", example, f.Name)
		})

		require.NoError(t, c.ValidateArgs(c.Flags().Args()), "%s: the arguments the command takes", example)

		seen[c.CommandPath()] = true
	}

	// The commands a worker is told it uses: the sheet lists each of them.
	for _, path := range []string{
		"zmina task show", "zmina task set", "zmina task checkpoint", "zmina task result", "zmina task done",
		"zmina send", "zmina ack", "zmina ls", "zmina log", "zmina read", "zmina grep", "zmina todo ls",
	} {
		assert.True(t, seen[path], "no line for %s", path)
	}
}

// sheetWords splits a line of the sheet into words as a shell would, for what the sheet uses: words, and double or
// single quotes around one.
func sheetWords(t *testing.T, line string) []string {
	t.Helper()

	var (
		words []string
		word  strings.Builder
		quote rune
		open  bool
	)

	for _, r := range line {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '"' || r == '\'':
			quote, open = r, true
		case r == ' ':
			if open || word.Len() > 0 {
				words = append(words, word.String())
				word.Reset()

				open = false
			}
		default:
			word.WriteRune(r)
		}
	}

	require.Zero(t, quote, "a quote left open: %s", line)

	if open || word.Len() > 0 {
		words = append(words, word.String())
	}

	return words
}
