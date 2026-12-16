package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/doctor"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/stretchr/testify/require"
)

// zm runs one command line against a crew file, as a fresh process would.
func zm(t *testing.T, crewFile string, args ...string) (string, string, error) {
	t.Helper()

	var out, errb bytes.Buffer

	root := NewRoot(&out, &errb)
	root.SetArgs(append([]string{"--crew", crewFile}, args...))
	err := root.Execute()

	return out.String(), errb.String(), err
}

// fakeClaude prints its arguments and an input line (a ❯ under a rule), logs every line it takes to typed.log next
// to itself, echoes it and ends on /exit. C-c drops what is typed and draws a fresh input line, as Claude Code does.
// bash, not sh: dash (Debian's sh) runs the INT trap only once read returns, so C-c would draw nothing.
const fakeClaude = `#!/usr/bin/env bash
echo "claude $*"
prompt() { printf '───\n❯ '; }
trap 'echo; prompt' INT
prompt
while :; do
  read l || { [ $? -gt 128 ] && continue; exit 0; }
  echo "$l" >> "$(dirname "$0")/typed.log"
  [ "$l" = /exit ] && exit 0
  echo "got: $l"
  prompt
done
`

// testCrew writes a crew file in a temp dir with its own tmux server and a fake claude (fakeClaude), and returns
// its path. The tmux server is killed after the test.
func testCrew(t *testing.T, roles string) string {
	t.Helper()
	// Tests must not discover the operator's mesh or crew files through HOME.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("ZMINA_ROLE", "")

	dir := t.TempDir()
	name := fmt.Sprintf("t%d", time.Now().UnixNano()%1_000_000_000)

	claude := filepath.Join(dir, "claude")
	require.NoError(t, os.WriteFile(claude, []byte(fakeClaude), 0o700))

	path := filepath.Join(dir, "crew.yaml")
	require.NoError(t, os.WriteFile(path, []byte(fmt.Sprintf(`name: %s
namespace: %s
dir: %s
claude: %s
remote_control: false
roles:
  dispatcher:
    boot: hello
%s`, name, filepath.Join(dir, "ns"), dir, claude, roles)), 0o600))

	t.Cleanup(func() { tmux.KillServer("zmina-" + name) })

	// The fake claude keeps no transcripts: a resume test names any session it likes. TestUpResumeThatEndsAtOnce puts
	// the real check back.
	keep := cli.HasTranscript
	cli.HasTranscript = func(string, string) bool { return true }
	t.Cleanup(func() { cli.HasTranscript = keep })

	// The free space of the machine the tests run on is no business of theirs: a crew has room unless a test says not.
	keepFree := diskFree
	diskFree = func(string) (diskSpace, error) { return diskSpace{Free: 200 << 30, Total: 500 << 30, ID: "test"}, nil }
	t.Cleanup(func() { diskFree = keepFree })

	// Nor does the claude of the machine say whether its login holds: the ticker asks nothing of it unless a test says so.
	keepLogin := loginRead
	loginRead = func(string, string) (doctor.Login, error) { return doctor.Login{}, errors.New("not asked in tests") }
	t.Cleanup(func() { loginRead = keepLogin })

	return path
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()

	raw, err := os.ReadFile(path)
	require.NoError(t, err)

	return raw
}

func mustCrew(t *testing.T, file string) *crew.Crew {
	t.Helper()

	c, err := crew.Load(file)
	require.NoError(t, err)

	return c
}
