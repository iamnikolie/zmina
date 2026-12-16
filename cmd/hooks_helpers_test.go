package cmd

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// runHook runs one hook command line with stdin, as Claude Code runs it: a hook ends with exit 0 whatever it was given.
func runHook(t *testing.T, crewFile, stdin string, args ...string) (string, string) {
	t.Helper()

	var out, errb bytes.Buffer

	root := NewRoot(&out, &errb)
	root.SetIn(strings.NewReader(stdin))
	root.SetArgs(append([]string{"--crew", crewFile}, args...))
	require.NoError(t, root.Execute(), "a hook ends with exit 0 whatever it was given")

	return out.String(), errb.String()
}
