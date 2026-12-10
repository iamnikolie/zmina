// Package testgit runs git for the tests that build a repository to work on: in a dir, as a fixed author, failing the
// test on an error. A test that checks something about the command itself (its exit code, its environment, a run in
// the process's own dir) calls exec.Command on its own. Only tests import it.
package testgit

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Timeout is the most one git call may take, so a git that never answers fails its test instead of holding the run.
const Timeout = 2 * time.Minute

// Run runs git in dir with args as the author t <t@t> and fails the test on an error. It gives git's output, standard
// output and error together, trimmed.
func Run(t testing.TB, dir string, args ...string) string {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), Timeout)
	defer cancel()

	out, err := exec.CommandContext(ctx, "git", append([]string{"-C", dir, "-c", "user.email=t@t", "-c", "user.name=t"}, args...)...).CombinedOutput()
	require.NoError(t, err, "git %v: %s", args, out)

	return strings.TrimSpace(string(out))
}

// For is Run for t, as a func a fixture can hand on: git := testgit.For(t); git(dir, "init", "-q").
func For(t testing.TB) func(dir string, args ...string) string {
	return func(dir string, args ...string) string {
		t.Helper()

		return Run(t, dir, args...)
	}
}

// In is Run for t in dir, as a func: git := testgit.In(t, dir); git("init", "-q").
func In(t testing.TB, dir string) func(args ...string) string {
	return func(args ...string) string {
		t.Helper()

		return Run(t, dir, args...)
	}
}
