package cmd

import (
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/iamnikolie/zmina/internal/cli/tasking"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/taskproof"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// exampleWords splits a command line of an Example into words as a shell does for the plain cases examples use:
// single and double quotes group, and a word that starts with # ends the line.
func exampleWords(line string) []string {
	var (
		words []string
		cur   strings.Builder
		quote rune
		in    bool
	)

	flush := func() {
		if in {
			words = append(words, cur.String())
			cur.Reset()

			in = false
		}
	}

	for _, r := range line {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			cur.WriteRune(r)
		case r == '\'' || r == '"':
			quote, in = r, true
		case r == ' ' || r == '\t':
			flush()
		case r == '#' && !in:
			return words
		default:
			cur.WriteRune(r)

			in = true
		}
	}

	flush()

	return words
}

// exampleCommands are the lines of an Example that are commands: comments out, and of a pipeline the last command.
func exampleCommands(example string) []string {
	var out []string

	for _, line := range strings.Split(example, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		if i := strings.LastIndex(line, "| "); i >= 0 {
			line = line[i+2:]
		}

		out = append(out, line)
	}

	return out
}

// The commands agents get wrong most carry an Example in their --help, and each Example line is a form the command
// accepts: its command and flags exist and its arguments are the number the command takes, so an example cannot rot
// when a flag is renamed.
func TestTaskExamplesParse(t *testing.T) {
	root := NewRoot(io.Discard, io.Discard)

	var with []string

	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		if c.Example != "" {
			with = append(with, c.CommandPath())

			for _, line := range exampleCommands(c.Example) {
				checkExampleLine(t, c.CommandPath(), line)
			}
		}

		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)

	for _, want := range []string{"task show", "task accept", "task checkpoint", "task result", "task done", "task set", "task new", "task ls"} {
		assert.Contains(t, with, "zmina "+want, "no Example on %s", want)
	}
}

// checkExampleLine runs one example line through the parser of the command it names, on a tree of its own: nothing it
// sets reaches the next line.
func checkExampleLine(t *testing.T, owner, line string) {
	t.Helper()

	words := exampleWords(line)
	require.NotEmpty(t, words, "%s: %q", owner, line)
	require.Equal(t, "zmina", words[0], "%s: an example line is a zmina command: %q", owner, line)

	cmd, rest, err := NewRoot(io.Discard, io.Discard).Find(words[1:])
	require.NoError(t, err, "%s: %q", owner, line)
	require.NotEqual(t, "zmina", cmd.CommandPath(), "%s: %q names no command", owner, line)

	require.NoError(t, cmd.ParseFlags(rest), "%s: %q", owner, line)
	require.NoError(t, cmd.ValidateArgs(cmd.Flags().Args()), "%s: %q", owner, line)
	require.NoError(t, cmd.ValidateRequiredFlags(), "%s: %q", owner, line)
	require.NoError(t, cmd.ValidateFlagGroups(), "%s: %q", owner, line)
}

// zmina task <command> --help prints the examples.
func TestTaskHelpShowsTheExamples(t *testing.T) {
	for _, name := range []string{"show", "accept", "checkpoint", "result", "done", "set", "new", "ls"} {
		out, err := zmHelp(t, "task", name, "--help")
		require.NoError(t, err, name)

		_, examples, ok := strings.Cut(out, "Examples:\n")
		require.True(t, ok, "task %s --help has no Examples:\n%s", name, out)
		assert.Contains(t, examples, "zmina task "+name+" ", name)
	}
}

// The exact form agents got wrong: the state of task set is the word after the id, and task done takes only the id.
func TestTaskExamplesShowTheFormsAgentsGotWrong(t *testing.T) {
	set := NewRoot(io.Discard, io.Discard)
	cmd, _, err := set.Find([]string{"task", "set"})
	require.NoError(t, err)
	assert.Contains(t, cmd.Example, "zmina task set T-1 waiting --on alex")
	assert.NotContains(t, strings.Join(exampleCommands(cmd.Example), "\n"), "--state", "task set has no --state flag")

	done, _, err := set.Find([]string{"task", "done"})
	require.NoError(t, err)

	for _, line := range exampleCommands(done.Example) {
		words := exampleWords(line)
		cmd, rest, err := NewRoot(io.Discard, io.Discard).Find(words[1:])
		require.NoError(t, err)
		require.NoError(t, cmd.ParseFlags(rest))
		assert.Len(t, cmd.Flags().Args(), 1, "%q: task done takes the id only", line)
	}
}

// The JSON of the checkpoint and result examples is a record the default handoff shape accepts: its sections are read
// from the code (crew.HandoffFor), so a section added to the default shape is in the example, or this fails.
func TestTaskRecordExamplesCarryTheDefaultShape(t *testing.T) {
	var (
		c crew.Crew
		r crew.Role
	)

	shape := taskproof.RecordShape(c.HandoffFor(&r))
	require.NotEmpty(t, shape.Sections)

	for _, kind := range []string{"checkpoint", "result"} {
		example := tasking.RecordExample(kind)

		_, afterEcho, ok := strings.Cut(example, "echo '")
		require.True(t, ok, kind)

		raw, _, ok := strings.Cut(afterEcho, "' |")
		require.True(t, ok, kind)

		var values map[string]string
		require.NoError(t, json.Unmarshal([]byte(raw), &values), "%s: %s", kind, raw)
		require.NoError(t, record.Validate(shape, values), kind)

		// In the shape's order, so the skeleton reads as the record does.
		var order []string

		dec := json.NewDecoder(strings.NewReader(raw))
		_, err := dec.Token()
		require.NoError(t, err)

		for dec.More() {
			key, err := dec.Token()
			require.NoError(t, err)

			order = append(order, key.(string))

			_, err = dec.Token()
			require.NoError(t, err)
		}

		var names []string
		for _, s := range shape.Sections {
			names = append(names, s.Name)
		}

		assert.Equal(t, names, order, kind)
		assert.Contains(t, example, "your crew's handoff shape", "the example says the sections are the crew's own")
	}
}
