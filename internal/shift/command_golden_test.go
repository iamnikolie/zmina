package shift

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// goldenCrew is a crew with no kit whose roles between them use the keys that shape a start command.
const goldenCrew = `namespace: /ns
claude: claude
read_guard: true
drop_tools: [Artifact, Workflow]
skills: {desc_max: 300, off: [docx], name_only: [kreida]}
output_cap: {bash: 12k}
context_max: 200k
roles:
  dispatcher:
    boot: read d and boot
  alex:
    model: opus
    args: [--chrome]
    boot: read AGENTS.md
    keep_tools: [Workflow]
    drop_tools: [Agent]
  sam:
    delivery: tmux
    remote_control: false
    read_guard: false
  pat:
    runtime: codex
    model: gpt-5
    boot: read AGENTS.md
  lee:
    instances: 2
    resume: always
    context_max: 'off'
    restart_at: 'off'
`

// A crew with no kit starts every role with the very command it did before kits existed: the golden file holds each
// role's command line (and an instance's, a resumed start's and one in a worktree), byte for byte. A change to it is a
// change to every running crew's starts; -update records the new one only when that is meant.
func TestCommandsOfACrewWithoutKitAreUnchanged(t *testing.T) {
	// Its Claude roles take lines on their own channel, so their starts carry zmina's settings: hooks, status line tap.
	f, _ := nativeFixture(t, goldenCrew)
	f.s.Self = "/opt/zmina"

	dir := filepath.Dir(f.s.Crew.Path)
	bin, err := os.Executable()
	require.NoError(t, err)

	var b strings.Builder

	write := func(what string, argv []string) {
		fmt.Fprintf(&b, "== %s\n", what)

		for _, w := range argv {
			w = strings.ReplaceAll(w, bin, "<zmina>")
			w = strings.ReplaceAll(w, dir, "<dir>")
			fmt.Fprintf(&b, "%q\n", w)
		}
	}

	for _, name := range f.s.Crew.Names() {
		r := f.s.Crew.Roles[name]
		require.False(t, r.HasKit())
		write(name, f.s.Command(r, ""))
	}

	lee := f.s.Crew.Roles["lee"]
	write("lee#2", f.s.Command(lee.Instance(2), ""))
	write("alex resumed", f.s.Command(f.s.Crew.Roles["alex"], "0b1c2d3e"))
	argv, err := f.s.commandIn(f.s.Crew.Roles["alex"], "", filepath.Join(dir, "worktrees", "T-1"))
	require.NoError(t, err)
	write("alex in a worktree", argv)

	path := filepath.Join("testdata", "commands.golden")
	if *updateStateGolden {
		require.NoError(t, os.WriteFile(path, []byte(b.String()), 0o600))
	}

	want, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(want), b.String(), "a crew without kit starts as before; go test ./internal/shift -run %s -update records a meant change", t.Name())
}
