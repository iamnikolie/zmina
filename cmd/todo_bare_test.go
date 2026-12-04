package cmd

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// todo with no command is todo ls: the same stdout, stderr and error, its flags taken on the bare form too.
func TestBareTodoIsTodoLs(t *testing.T) {
	crewFile := testCrew(t, "  dev:\n")

	same := func(flags ...string) {
		t.Helper()

		out, errOut, err := zm(t, crewFile, append([]string{"todo"}, flags...)...)
		wantOut, wantErr, wantE := zm(t, crewFile, append([]string{"todo", "ls"}, flags...)...)

		assert.Equal(t, wantOut, out, "%v", flags)
		assert.Equal(t, wantErr, errOut, "%v", flags)
		assert.Equal(t, wantE, err, "%v", flags)
	}

	same()

	out, _, err := zm(t, crewFile, "todo")
	require.NoError(t, err)
	assert.Equal(t, "nothing waits on you\n", out)

	_, _, err = zm(t, crewFile, "todo", "add", "--from", "dispatcher", "--rec", "keep the old name", "--reason", "links point at it",
		"--title", "the flag", "rename", "the", "flag?")
	require.NoError(t, err)
	_, _, err = zm(t, crewFile, "todo", "decided", "kept the old name", "--reason", "links point at it")
	require.NoError(t, err)

	for _, flags := range [][]string{nil, {"--json"}, {"--full"}, {"--json", "--full"}} {
		same(flags...)
	}

	out, _, err = zm(t, crewFile, "todo")
	require.NoError(t, err)
	assert.Contains(t, out, "the flag")

	out, _, err = zm(t, crewFile, "todo", "--full")
	require.NoError(t, err)
	assert.Contains(t, out, "rename the flag?")

	// A crew file that does not load fails the bare form as it fails ls.
	crewFile = t.TempDir() + "/crew.yaml"
	same()
}

// todo --help and help todo still show the help; a word that is no command of todo's fails with the commands meant
// and prints no list; its commands are as they were.
func TestBareTodoKeepsHelpAndRefusals(t *testing.T) {
	crewFile := testCrew(t, "  dev:\n")

	for _, line := range [][]string{{"todo", "--help"}, {"help", "todo"}, {"todo", "help"}} {
		out, _, err := zm(t, crewFile, line...)
		require.NoError(t, err, "%v", line)
		assert.Contains(t, out, "Available Commands:", "%v", line)
		assert.Contains(t, out, "zmina todo [command]", "%v", line)
		assert.NotContains(t, out, "nothing waits on you", "%v", line)
	}

	out, errOut, err := zm(t, crewFile, "todo", "lss")
	require.Error(t, err)
	assert.Empty(t, out)
	assert.Contains(t, errOut, "unknown command \"lss\" for \"zmina todo\"")
	assert.Contains(t, errOut, "Did you mean this?\n\tls\n")
	assert.NotContains(t, errOut, "nothing waits on you")

	out, _, err = zm(t, crewFile, "todo", "nonsense")
	require.EqualError(t, err, "unknown command \"nonsense\" for \"zmina todo\"")
	assert.Empty(t, out)

	_, _, err = zm(t, crewFile, "todo", "ls", "extra")
	require.ErrorContains(t, err, "unknown command \"extra\" for \"zmina todo ls\"")

	out, _, err = zm(t, crewFile, "todo", "add", "check the invoices")
	require.NoError(t, err)
	assert.Equal(t, "A-1\n", out)

	out, _, err = zm(t, crewFile, "todo", "done", "A-1")
	require.NoError(t, err)
	assert.NotContains(t, out, "nothing waits on you")
}

// A crew named before the bare todo runs it there, as --config does; a role named before it is refused with the line
// to type, and prints no list.
func TestBareTodoByName(t *testing.T) {
	nameWorld(t)

	_, _, err := zmLine("--config", "acme-office", "todo", "add", "check the invoices", "--title", "invoices")
	require.NoError(t, err)

	for _, c := range []struct{ line, want []string }{
		{[]string{"--config", "acme-office", "todo"}, []string{"--config", "acme-office", "todo", "ls"}},
		{[]string{"acme", "office", "todo"}, []string{"--config", "acme-office", "todo", "ls"}},
		{[]string{"acme", "office", "todo", "--json"}, []string{"--config", "acme-office", "todo", "ls", "--json"}},
		{[]string{"acme", "todo"}, []string{"--config", "acme", "todo", "ls"}},
		{[]string{"solo", "todo", "--full"}, []string{"--config", "solo", "todo", "ls", "--full"}},
	} {
		out, errOut, err := zmLine(c.line...)
		wantOut, wantErr, wantE := zmLine(c.want...)

		require.NoError(t, wantE, "%v", c.want)
		assert.Equal(t, wantOut, out, "%v", c.line)
		assert.Equal(t, wantErr, errOut, "%v", c.line)
		assert.NoError(t, err, "%v", c.line)
	}

	out, _, err := zmLine("acme", "office", "todo")
	require.NoError(t, err)
	assert.Contains(t, out, "invoices")

	out, errOut, err := zmLine("acme", "office", "alex", "todo")
	require.EqualError(t, err, "todo takes no role: zmina acme office todo")
	assert.Equal(t, "Error: todo takes no role: zmina acme office todo\n", errOut)
	assert.Empty(t, out)

	out, _, err = zmLine("acme", "alex", "todo", "--json")
	require.EqualError(t, err, "todo takes no role: zmina acme todo --json")
	assert.Empty(t, out)
}

// A command that only groups others prints its help alone and with help after it, and refuses a word that is none of its
// commands, exit 1, naming the one meant, as todo does.
func TestAGroupRefusesAWordThatIsNoneOfItsCommands(t *testing.T) {
	crewFile := testCrew(t, "  dev:\n")

	for _, line := range [][]string{{"later"}, {"later", "help"}} {
		out, _, err := zm(t, crewFile, line...)
		require.NoError(t, err, "%v", line)
		assert.Contains(t, out, "Available Commands:", "%v", line)
	}

	out, errOut, err := zm(t, crewFile, "later", "lss")
	require.Error(t, err)
	assert.Empty(t, out)
	assert.Contains(t, errOut, "unknown command \"lss\" for \"zmina later\"")
	assert.Contains(t, errOut, "Did you mean this?\n\tls\n")
}
