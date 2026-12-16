package clitest

import (
	"context"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/require"
)

// ResolveLine finds the command a line names in this zmina and parses its flags: the command's path and the flags
// the line sets. A name or flag this zmina does not know fails the test.
func ResolveLine(t *testing.T, args []string) (string, []string) {
	t.Helper()

	root := TreeOver(Wired(&cli.App{Out: io.Discard, Err: io.Discard}))
	c, rest, err := root.Find(args)
	require.NoError(t, err, "%v", args)
	require.NotSame(t, root, c, "%v names a command", args)

	// An old name parses no flag itself: the command it runs does.
	if to, ok := c.Annotations[cli.AliasTo]; ok {
		return ResolveLine(t, append(strings.Fields(to), rest...))
	}
	require.NoError(t, c.ParseFlags(rest), "%v: every flag exists", args)

	var flags []string

	c.Flags().Visit(func(f *pflag.Flag) { flags = append(flags, f.Name) })

	return c.CommandPath(), flags
}

// ShellSplit splits a command line zmina quoted (single quotes) the way sh does.
func ShellSplit(t *testing.T, line string) []string {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, "/bin/sh", "-c", `printf '%s\0' `+line).Output()
	require.NoError(t, err, line)

	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
}

// StopFailure is what Claude Code hands a StopFailure hook (a live payload).
const StopFailure = `{"session_id":"s-1","hook_event_name":"StopFailure","error":"model_not_found",` +
	`"last_assistant_message":"There's an issue with the selected model (…). It may not exist or you may not have access ` +
	`to it. Run /model to pick a different model."}`
