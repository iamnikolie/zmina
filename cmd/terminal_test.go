package cmd

import (
	"io"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// attach with no role lists the terminals as terminal ls did, byte for byte, and terminal ls is its old name.
func TestAttachWithNoRoleListsTheTerminals(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux")
	}

	file := testCrew(t, "  alex: {}\n")

	for _, flags := range [][]string{nil, {"--json"}} {
		out, _, err := zm(t, file, append([]string{"attach"}, flags...)...)
		require.NoError(t, err)

		old, errOut, err := zm(t, file, append([]string{"terminal", "ls"}, flags...)...)
		require.NoError(t, err)
		assert.Equal(t, out, old, "terminal ls %v", flags)

		if flags == nil {
			assert.Contains(t, out, "crew/alex · ")
			assert.Contains(t, out, "crew/dispatcher · ")
			assert.Contains(t, errOut, "zmina terminal ls is now zmina attach")
		}
	}

	_, _, err := zm(t, file, "terminal", "ls", "node1", "node2")
	require.ErrorContains(t, err, "accepts at most 1 arg(s), received 2")

	_, _, err = zm(t, file, "attach", "alex", "--json")
	require.ErrorContains(t, err, "attach --json lists the terminals and takes no role")
}

// terminal attach <role> is attach <role>: here, with no terminal, both say the same.
func TestTerminalAttachIsAttach(t *testing.T) {
	file := testCrew(t, "  alex: {}\n")

	_, _, want := zm(t, file, "attach", "alex")
	require.Error(t, want)

	_, _, got := zm(t, file, "terminal", "attach", "alex")
	require.Error(t, got)
	assert.Equal(t, want.Error(), got.Error())
}

func TestTerminalListWords(t *testing.T) {
	flags := NewRoot(io.Discard, io.Discard).PersistentFlags()
	for _, tc := range []struct {
		args, want []string
	}{
		{nil, []string{}},
		{[]string{"--json"}, []string{"--json"}},
		{[]string{"node1", "--json"}, []string{"--node=node1", "--json"}},
		{[]string{"--crew", "/x/crew.yaml", "node1"}, []string{"--crew", "/x/crew.yaml", "--node=node1"}},
		{[]string{"--crew=/x/crew.yaml", "node1"}, []string{"--crew=/x/crew.yaml", "--node=node1"}},
	} {
		got, err := terminalListWords(flags, tc.args)
		require.NoError(t, err)
		assert.Equal(t, tc.want, got)
	}
}
