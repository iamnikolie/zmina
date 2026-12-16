// Package clitest is what the tests of the command areas share and the root of cmd does not: the sandbox every test
// package of commands runs in (Main), and a root of one area's commands to run lines on (Run). It never imports cmd:
// tests that need the whole tree, several areas, the hook lines or aliases live in cmd.
package clitest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/host"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/roleproc"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/iamnikolie/zmina/internal/testtmux"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/turn"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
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

	// Nor is the gate of the crew file's source (a crew starts only from a committed file) on: the source's own tests
	// turn it on.
	cli.SourceOf = nil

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
// verb, the help groups. A command that hangs under a parent (zmina sys retention) is there, and under its old
// top-level name too, as cmd keeps it.
func Root(out, errw io.Writer, commands ...[]cli.Command) (*cobra.Command, *cli.App) {
	a := &cli.App{Out: out, Err: errw}

	return RootOver(a, commands...), a
}

// RootOver is Root bound to a run the test made, with its seams.
func RootOver(a *cli.App, commands ...[]cli.Command) *cobra.Command {
	root := &cobra.Command{Use: "zmina", SilenceUsage: true}
	root.SetOut(a.Out)
	root.SetErr(a.Err)
	cli.Bind(root, a)

	cli.AddGroups(root)

	// A single area may supply children of a parent owned by another.
	// Stand in for only those missing parents, once across all groups.
	parents := map[string]bool{}
	for _, group := range commands {
		for _, c := range group {
			if c.Parent != "" {
				parents[c.Parent] = true
			}
		}
	}
	var children []cli.Command
	for _, group := range commands {
		for _, c := range group {
			if c.Parent != "" {
				children = append(children, c)
				continue
			}
			built := c.Build(a)
			built.GroupID = c.Group
			root.AddCommand(built)
			delete(parents, built.Name())
		}
	}
	for name := range parents {
		root.AddCommand(&cobra.Command{Use: name, Hidden: true})
	}
	if err := cli.AddTo(root, a, children); err != nil {
		panic(err)
	}
	for _, parent := range root.Commands() {
		if parent.Name() == "sys" {
			for _, child := range parent.Commands() {
				root.AddCommand(a.AliasCommand(child.Name(), "sys", child.Name()))
			}
		}
	}
	if err := cli.CheckNamesOn(root); err != nil {
		panic(err)
	}
	return root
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

// FakeClaude prints its arguments and an input line (a ❯ under a rule), logs every line it takes to typed.log next
// to itself, echoes it and ends on /exit. C-c drops what is typed and draws a fresh input line, as Claude Code does.
// bash, not sh: dash (Debian's sh) runs the INT trap only once read returns, so C-c would draw nothing.
const FakeClaude = `#!/usr/bin/env bash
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

// Crew writes a crew file in a temp dir with its own tmux server and a fake claude (FakeClaude), and returns its
// path. HOME is a temp dir of its own, the role's environment is cleared, the fake claude's sessions all count as
// kept, and the tmux server is killed after the test.
func Crew(t *testing.T, roles string) string {
	t.Helper()
	// Tests must not discover the operator's mesh or crew files through HOME.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("ZMINA_ROLE", "")

	dir := t.TempDir()
	name := fmt.Sprintf("t%d", time.Now().UnixNano()%1_000_000_000)

	claude := filepath.Join(dir, "claude")
	require.NoError(t, os.WriteFile(claude, []byte(FakeClaude), 0o700))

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
	keep := roleproc.HasTranscript
	roleproc.HasTranscript = func(string, string) bool { return true }
	t.Cleanup(func() { roleproc.HasTranscript = keep })

	// The free space of the machine the tests run on is no business of theirs: a crew has room unless a test says not.
	keepFree := host.DiskFree
	host.DiskFree = func(string) (host.DiskSpace, error) {
		return host.DiskSpace{Free: 200 << 30, Total: 500 << 30, ID: "test"}, nil
	}
	t.Cleanup(func() { host.DiskFree = keepFree })

	return path
}

// MustRead is the file at path; a file that does not read fails the test.
func MustRead(t *testing.T, path string) []byte {
	t.Helper()

	raw, err := os.ReadFile(path)
	require.NoError(t, err)

	return raw
}

// MustCrew is the crew of the file; one that does not load fails the test.
func MustCrew(t *testing.T, file string) *crew.Crew {
	t.Helper()

	c, err := crew.Load(file)
	require.NoError(t, err)

	return c
}

// StateOf is the saved state of the crew of the file.
func StateOf(t *testing.T, file string) *shift.State {
	t.Helper()

	st, err := shift.Read(filepath.Dir(file))
	require.NoError(t, err)

	return st
}

// SignalsOf are the dispatcher's queued notes and signals, as their text.
func SignalsOf(t *testing.T, c interface{ StateDir() string }) []string {
	t.Helper()

	st, err := shift.Read(c.StateDir())
	require.NoError(t, err)

	out := append([]string{}, st.Notes...)
	out = append(out, st.Signals...)

	return out
}

// LessonsRepo is an agentic-os with an origin, the crew's agents dir in it.
func LessonsRepo(t *testing.T) (origin, checkout string) {
	t.Helper()

	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "alex")
	t.Setenv("GIT_AUTHOR_EMAIL", "alex@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "alex")
	t.Setenv("GIT_COMMITTER_EMAIL", "alex@example.com")

	root := t.TempDir()
	origin, checkout = filepath.Join(root, "origin.git"), filepath.Join(root, "agentic-os")

	run := testgit.For(t)

	run(root, "init", "-q", "--bare", "-b", "main", origin)
	run(root, "clone", "-q", origin, checkout)
	run(checkout, "checkout", "-q", "-b", "main")
	require.NoError(t, os.MkdirAll(filepath.Join(checkout, "agents", "dev"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(checkout, "CLAUDE.md"), []byte("# Rules\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(checkout, "agents", "dev", "AGENT.md"), []byte("# dev\n"), 0o644))
	run(checkout, "add", ".")
	run(checkout, "commit", "-q", "-m", "start")
	run(checkout, "push", "-q", "origin", "main")
	run(checkout, "remote", "set-head", "origin", "main")

	return origin, checkout
}

// AddPlugins appends a plugins block to a test crew file (the YAML list, indented under `plugins:`).
func AddPlugins(t *testing.T, file, plugins string) {
	t.Helper()

	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
	require.NoError(t, err)
	_, err = f.WriteString("\nplugins:\n" + plugins)
	require.NoError(t, err)
	require.NoError(t, f.Close())
}

// Recorder writes a plugin program into the crew's plugins/ directory: it appends `<event>|<line>` to the returned log
// for each event it gets, then runs after (a shell fragment, default: exit 0).
func Recorder(t *testing.T, crewFile, name, after string) string {
	t.Helper()

	dir := filepath.Join(filepath.Dir(crewFile), "plugins")
	require.NoError(t, os.MkdirAll(dir, 0o700))

	log := filepath.Join(filepath.Dir(crewFile), name+".got")
	body := "#!/bin/sh\nIFS= read -r line\nprintf '%s|%s|%s\\n' \"$ZMINA_PLUGIN_EVENT\" \"$ZMINA_PLUGIN\" \"$line\" >> " + log + "\n" + after + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o700))

	return log
}

// PluginLine is one event a Recorder got: the event, the plugin it went to, and the line.
type PluginLine struct {
	Event, Plugin string
	Line          map[string]any
}

// Told is what a Recorder got, in order.
func Told(t *testing.T, log string) []PluginLine {
	t.Helper()

	raw, err := os.ReadFile(log)
	if os.IsNotExist(err) {
		return nil
	}

	require.NoError(t, err)

	var out []PluginLine

	for _, l := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		parts := strings.SplitN(l, "|", 3)
		require.Len(t, parts, 3, l)

		g := PluginLine{Event: parts[0], Plugin: parts[1]}
		require.NoError(t, json.Unmarshal([]byte(parts[2]), &g.Line), l)
		out = append(out, g)
	}

	return out
}

// WithTop puts top-level keys into a test crew file (Crew writes roles last).
func WithTop(t *testing.T, path, top string) {
	t.Helper()

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, []byte(strings.Replace(string(raw), "roles:\n", top+"roles:\n", 1)), 0o600))
}

// Runner runs one command line of the whole tree against a crew file, as a fresh process would (cmd's tests and the
// areas' integration tests each have one over cmd's root).
type Runner func(t *testing.T, file string, args ...string) (string, string, error)

// HelperProcess is the body of a test binary's TestTellReceiptsHelperProcess: run as a child with
// ZMINA_TELL_RECEIPTS_PROCESS=1, it runs the words after -- on a fresh root and exits with its outcome (FarBox's far
// node).
func HelperProcess(t *testing.T, newRoot func(out, errw io.Writer) *cobra.Command) {
	if os.Getenv("ZMINA_TELL_RECEIPTS_PROCESS") != "1" {
		return
	}

	for i, arg := range os.Args {
		if arg == "--" {
			root := newRoot(os.Stdout, os.Stderr)
			root.SetArgs(os.Args[i+1:])

			if root.Execute() != nil {
				os.Exit(1)
			}

			os.Exit(0)
		}
	}

	t.Fatal("missing child command")
}

// NodeHome makes a home with a default crew and an ops crew, and a node that holds the owner key.
func NodeHome(t *testing.T, zm Runner) (def, ops string) {
	t.Helper()

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ZMINA_ROLE", "")

	crewText := "namespace: " + filepath.Join(home, "ns") + "\ndir: " + home +
		"\nclaude: /usr/bin/true\nremote_control: false\nroles:\n  dispatcher:\n    boot: hello\n"
	def = filepath.Join(home, ".zmina", "crew.yaml")
	ops = filepath.Join(home, ".zmina", "ops", "crew.yaml")

	require.NoError(t, os.MkdirAll(filepath.Dir(ops), 0o700))
	require.NoError(t, os.WriteFile(def, []byte(crewText), 0o600))
	require.NoError(t, os.WriteFile(ops, []byte("name: ops\n"+crewText), 0o600))

	_, _, err := zm(t, def, "node", "init", "--name", "laptop", "--owner")
	require.NoError(t, err)

	return def, ops
}

// FarBox is a second node of this owner in its own home, reached through a helper process (the calling test binary's TestTellReceiptsHelperProcess, HelperProcess), with one crew named ops.
func FarBox(t *testing.T, homeA, from string, zm Runner) string {
	t.Helper()

	homeB := t.TempDir()
	ops := filepath.Join(homeB, ".zmina", "ops", "crew.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(ops), 0o700))
	require.NoError(t, os.WriteFile(ops, []byte("name: acme\nnamespace: "+filepath.Join(homeB, "ns")+"\ndir: "+homeB+
		"\nroles:\n  dispatcher:\n  dev:\n"), 0o600))

	r, err := mesh.Init(filepath.Join(homeB, ".zmina", "mesh"), "box")
	require.NoError(t, err)
	g, err := mesh.SignRequest(filepath.Join(homeA, ".zmina", "mesh"), r, time.Now())
	require.NoError(t, err)
	require.NoError(t, mesh.Accept(filepath.Join(homeB, ".zmina", "mesh"), g))

	script := filepath.Join(t.TempDir(), "box-zmina")
	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\nHOME='"+homeB+"' ZMINA_TELL_RECEIPTS_PROCESS=1 exec '"+
		os.Args[0]+"' -test.run='^TestTellReceiptsHelperProcess$' -- \"$@\"\n"), 0o700))
	_, _, err = zm(t, from, "node", "peer", "add", "box", "--cmd", script)
	require.NoError(t, err)

	return ops
}

// OutboxBodies are the bodies of this node's outbox, in order.
func OutboxBodies(t *testing.T) []string {
	t.Helper()

	me, err := mesh.Open(localnode.MeshDir())
	require.NoError(t, err)

	out, err := me.Outbox()
	require.NoError(t, err)

	var bodies []string
	for _, e := range out {
		bodies = append(bodies, e.Body)
	}

	return bodies
}

// fakeAuth is a claude that passes doctor's flag check and answers auth status with the given JSON.
func FakeAuth(t *testing.T, dir, status string) {
	t.Helper()

	script := fmt.Sprintf(`#!/bin/sh
if [ "$1" = auth ]; then echo '%s'; exit 0; fi
echo '--name --resume --remote-control --model'
`, status)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o700))
}

// listing is every file under dir with its time and mode: what a read must leave as it was.
func Listing(t *testing.T, dir string) []string {
	t.Helper()

	var out []string

	require.NoError(t, filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			out = append(out, p+" "+info.ModTime().String()+" "+info.Mode().String())
		}

		return err
	}))

	return out
}

// MachineTurn points the machine's test turn at a directory of the test's own and returns its slot files' prefix.
func MachineTurn(t *testing.T) string {
	t.Helper()

	prefix := filepath.Join(t.TempDir(), "turn")
	t.Setenv(turn.EnvLock, prefix)
	t.Setenv(turn.EnvSlots, "")
	t.Setenv(turn.EnvTurn, "")

	old := turn.PollEvery
	turn.PollEvery = 20 * time.Millisecond

	t.Cleanup(func() { turn.PollEvery = old })

	return prefix
}

// HoldSlot locks a slot file as flock(1) or lockf(1) would, and returns its release.
func HoldSlot(t *testing.T, path string) func() {
	t.Helper()

	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o666)
	require.NoError(t, err)
	require.NoError(t, unix.Flock(int(f.Fd()), unix.LOCK_EX))

	t.Cleanup(func() { _ = f.Close() })

	return func() { _ = f.Close() }
}

// UnitCrew is a crew whose files, and whose launchd and systemd units, are in a directory of the test's own: HOME is
// moved there, so the units the install writes are in no one's real ~/Library or ~/.config.
func UnitCrew(t *testing.T, name, courier string) *crew.Crew {
	t.Helper()

	home := t.TempDir()
	t.Setenv("HOME", home)

	return &crew.Crew{Path: filepath.Join(home, ".zmina", "crew.yaml"), Name: name, Courier: courier}
}
