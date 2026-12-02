package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/iamnikolie/zmina/internal/codex"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/tmux"
)

// TestMain runs the package's tests in a sandbox: HOME is a temp dir, so a test that forgets its own never reads or
// writes the operator's ~/.zmina; the environment a role or a tmux pane leaves (ZMINA_CREW, ZMINA_ROLE, Claude Code's
// session variables, TMUX, CODEX_HOME, XDG_*) is dropped, so a test run from inside a role does not act on its live crew; git
// commits as alex, whatever the host is called; and tmux keeps its sockets in a short temp dir, under macOS's 104-byte
// socket path limit.
func TestMain(m *testing.M) {
	os.Exit(sandboxed(m))
}

// sandboxMark is set in the sandbox: a test that runs this binary again as a child (a fake peer, a hint run by sh)
// hands it the environment it set up on purpose, which the child keeps.
const sandboxMark = "ZMINA_TEST_SANDBOX"

func sandboxed(m *testing.M) int {
	// The tests' files are thrown away and no test loses power: nothing is synced to the disk, in this process and in a
	// child that runs this binary again. On macOS each sync is a full flush of the drive's cache, the most of a write.
	fsx.NoSync = true

	if os.Getenv(sandboxMark) != "" {
		return m.Run()
	}

	home, err := os.MkdirTemp("", "zmina-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "cmd tests:", err)

		return 1
	}
	defer func() { _ = os.RemoveAll(home) }()

	sockets, err := os.MkdirTemp("/tmp", "zt")
	if err != nil {
		fmt.Fprintln(os.Stderr, "cmd tests:", err)

		return 1
	}
	defer func() { _ = os.RemoveAll(sockets) }()
	defer stopTestServers(sockets)

	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if inheritedFromARole(name) {
			_ = os.Unsetenv(name)
		}
	}

	// Nor does git, in the repositories the tests make: core.fsync=none, given as command-line config so a test's own
	// GIT_CONFIG_GLOBAL does not drop it.
	_ = os.Setenv("GIT_CONFIG_COUNT", "1")
	_ = os.Setenv("GIT_CONFIG_KEY_0", "core.fsync")
	_ = os.Setenv("GIT_CONFIG_VALUE_0", "none")
	// Every commit made in the sandbox, the code under test's own among them (the loop's merge), has an identity of its
	// own: git does not guess one from the host's name, which on a Linux host without a mail domain it refuses to.
	for _, name := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		_ = os.Setenv(name, "alex")
	}
	for _, name := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		_ = os.Setenv(name, "alex@example.com")
	}
	_ = os.Setenv("HOME", home)
	_ = os.Setenv("TMUX_TMPDIR", sockets)
	_ = os.Setenv(sandboxMark, home)

	return m.Run()
}

// stopTestServers ends every tmux server with its socket in sockets, the sandbox's own dir, before the dir goes: one a
// test started after its cleanup had run (a goroutine a failed test left behind) would otherwise outlive the run with
// no socket to reach it by. Only this run's servers have a socket there.
func stopTestServers(sockets string) {
	entries, _ := os.ReadDir(filepath.Join(sockets, "tmux-"+strconv.Itoa(os.Getuid())))
	for _, e := range entries {
		tmux.KillServer(e.Name())
	}
}

// inheritedFromARole is an environment variable a role session, the cockpit or a tmux pane sets, which would point a
// test at the live crew or the operator's session.
func inheritedFromARole(name string) bool {
	switch name {
	case "TMUX", "TMUX_PANE", "CLAUDECODE", "CLAUDE_CONFIG_DIR", "CODEX_THREAD_ID", "CODEX_HOME":
		return true
	}

	// XDG_* moves config, data and state dirs (systemd units among them) off HOME.
	return strings.HasPrefix(name, "ZMINA_") || strings.HasPrefix(name, "CLAUDE_CODE_") || strings.HasPrefix(name, "XDG_")
}

func TestTheSandboxHoldsNoLiveCrew(t *testing.T) {
	home, _ := os.UserHomeDir()
	if !strings.Contains(home, "zmina-home-") {
		t.Fatalf("HOME is %s, not the sandbox", home)
	}

	for _, name := range []string{"ZMINA_CREW", "ZMINA_ROLE", "TMUX", "CLAUDE_CONFIG_DIR", "CLAUDE_CODE_SESSION_ID",
		"CODEX_HOME", "XDG_CONFIG_HOME"} {
		if v, ok := os.LookupEnv(name); ok {
			t.Errorf("%s=%s reached the tests", name, v)
		}
	}

	// What reads them falls back inside the sandbox.
	if dir := systemdDir(); !strings.HasPrefix(dir, home+string(os.PathSeparator)) {
		t.Errorf("systemd units go to %s, outside the sandbox", dir)
	}

	_, err := codex.LoadProfile("", "review")
	if err == nil || !strings.Contains(err.Error(), filepath.Join(home, ".codex")) {
		t.Errorf("the Codex profile is read outside the sandbox: %v", err)
	}

	// Nothing the tests write is synced to the disk: not zmina's files, not git's.
	if !fsx.NoSync {
		t.Error("fsx.NoSync is off in the sandbox")
	}

	out, err := exec.Command("git", "config", "core.fsync").Output()
	if got := strings.TrimSpace(string(out)); err != nil || got != "none" {
		t.Errorf("git's core.fsync in the sandbox is %q (%v), not none", got, err)
	}

	// A commit has the sandbox's identity, not one git guesses from the host's name.
	out, err = exec.Command("git", "var", "GIT_COMMITTER_IDENT").Output()
	if err != nil || !strings.HasPrefix(string(out), "alex <alex@example.com> ") {
		t.Errorf("git's committer in the sandbox is %q (%v), not alex", out, err)
	}
}
