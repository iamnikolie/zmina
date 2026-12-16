package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iamnikolie/zmina/internal/cli/clitest"
	"github.com/iamnikolie/zmina/internal/codex"
	"github.com/iamnikolie/zmina/internal/fsx"
)

// TestMain runs the package's tests in the sandbox the command areas share (clitest.Main), with what cmd itself turns
// off for its tests.
func TestMain(m *testing.M) {
	os.Exit(clitest.Main(m, func() {
		// The tests' crew files lie in no git repository: the gate of the crew file's source (a crew starts only from
		// a committed file) is off, and the tests of the source turn it on.
		sourceOf = nil

		// The daily worktree sweep's pass runs in the beat that claims it: a spawn would start this test binary.
		worktreeSweepStart = sweepInBeat
	}))
}

// sandboxMark is clitest's, under the name cmd's tests use for it.
const sandboxMark = clitest.SandboxMark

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
