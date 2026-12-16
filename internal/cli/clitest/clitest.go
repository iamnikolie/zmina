// Package clitest is what the tests of the command areas share and the root of cmd does not: the sandbox every test
// package of commands runs in (Main), and a root of one area's commands to run lines on (Run). It never imports cmd:
// tests that need the whole tree, several areas, the hook lines or aliases live in cmd.
package clitest

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/testtmux"
)

// SandboxMark is set in the sandbox: a test that runs its binary again as a child (a fake peer, a hint run by sh)
// hands it the environment it set up on purpose, which the child keeps.
const SandboxMark = "ZMINA_TEST_SANDBOX"

// Main runs a package's tests in a sandbox: HOME is a temp dir, so a test that forgets its own never reads or writes
// the operator's ~/.zmina; the environment a role or a tmux pane leaves (ZMINA_CREW, ZMINA_ROLE, Claude Code's session
// variables, TMUX, CODEX_HOME, XDG_*) is dropped, so a test run from inside a role does not act on its live crew; git
// commits as alex, whatever the host is called; and tmux keeps its sockets in testtmux's sandbox, a short dir under
// macOS's 104-byte socket path limit that no server of the run outlives. setup, when not nil, runs first, in the child
// too: what the package itself turns off for its tests. A package's TestMain is os.Exit(clitest.Main(m, setup)).
func Main(m *testing.M, setup func()) int {
	// The tests' files are thrown away and no test loses power: nothing is synced to the disk, in this process and in
	// a child that runs this binary again. On macOS each sync is a full flush of the drive's cache, the most of a write.
	fsx.NoSync = true

	// The tests' crew files lie in temp dirs, in no git repository: the commit of a seat edit is off, and the tests
	// of the source turn it on.
	crew.SourceCommits = false

	if setup != nil {
		setup()
	}

	if os.Getenv(SandboxMark) != "" {
		return m.Run()
	}

	home, err := os.MkdirTemp("", "zmina-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "tests:", err)

		return 1
	}
	defer func() { _ = os.RemoveAll(home) }()

	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if InheritedFromARole(name) {
			_ = os.Unsetenv(name)
		}
	}

	// Nor does git, in the repositories the tests make: core.fsync=none, given as command-line config so a test's own
	// GIT_CONFIG_GLOBAL does not drop it.
	_ = os.Setenv("GIT_CONFIG_COUNT", "1")
	_ = os.Setenv("GIT_CONFIG_KEY_0", "core.fsync")
	_ = os.Setenv("GIT_CONFIG_VALUE_0", "none")
	// Every commit made in the sandbox, the code under test's own among them (the loop's merge), has an identity of
	// its own: git does not guess one from the host's name, which on a Linux host without a mail domain it refuses to.
	for _, name := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		_ = os.Setenv(name, "alex")
	}

	for _, name := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		_ = os.Setenv(name, "alex@example.com")
	}

	_ = os.Setenv("HOME", home)
	_ = os.Setenv(SandboxMark, home)

	return testtmux.Main(m)
}

// InheritedFromARole is an environment variable a role session, the cockpit or a tmux pane sets, which would point a
// test at the live crew or the operator's session.
func InheritedFromARole(name string) bool {
	switch name {
	case "TMUX", "TMUX_PANE", "CLAUDECODE", "CLAUDE_CONFIG_DIR", "CODEX_THREAD_ID", "CODEX_HOME":
		return true
	}

	// XDG_* moves config, data and state dirs (systemd units among them) off HOME.
	return strings.HasPrefix(name, "ZMINA_") || strings.HasPrefix(name, "CLAUDE_CODE_") || strings.HasPrefix(name, "XDG_")
}

// Root is a root of the given commands only, bound to a fresh run as cmd's root is (cli.Bind): --crew, --config, the
// verb, the help groups.
func Root(out, errw *bytes.Buffer, commands ...[]cli.Command) (*cobra.Command, *cli.App) {
	a := &cli.App{Out: out, Err: errw}
	root := &cobra.Command{Use: "zmina", SilenceUsage: true}
	root.SetOut(out)
	root.SetErr(errw)
	cli.Bind(root, a)

	cli.AddGroups(root)

	for _, c := range commands {
		if err := cli.AddTo(root, a, c); err != nil {
			panic(err)
		}
	}

	return root, a
}

// Run runs one command line on a fresh root of the given commands, as a fresh process would: --crew crewFile first
// when it is not empty. It returns what was printed and on the error stream.
func Run(t *testing.T, crewFile string, commands []cli.Command, args ...string) (string, string, error) {
	t.Helper()

	var out, errb bytes.Buffer

	root, _ := Root(&out, &errb, commands)

	if crewFile != "" {
		args = append([]string{"--crew", crewFile}, args...)
	}

	root.SetArgs(args)
	err := root.Execute()

	return out.String(), errb.String(), err
}
