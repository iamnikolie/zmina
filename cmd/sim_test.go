package cmd

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/simulate"
	"github.com/iamnikolie/zmina/internal/sim"
)

// runSim runs one seed through a root of the whole command tree (simulate.Run over a run cmd wired).
func runSim(base string, seed uint64, steps int, faults []string, roles string, keep bool) (sim.Result, string, error) {
	a := &app{App: &cli.App{}}
	a.wired()

	return simulate.Run(a.App, base, seed, steps, faults, roles, keep)
}

// simTestEnv keeps what a run changes in the environment to the test.
func simTestEnv(t *testing.T) {
	t.Helper()

	for _, k := range simulate.Env {
		t.Setenv(k, "")
	}
}

// A few seeded shifts under every fault hold every invariant. Seed 4 is the partial ledger read: a task file that does
// not read for a while, taken by the go-on tracking as the task closed, lost the go-on owed to a seat that compacted
// while the task was open (step 43, before the tracking kept it through a file that does not read).
func TestSimSeedsHold(t *testing.T) {
	simTestEnv(t)

	for _, seed := range []uint64{4, 3, 204} {
		res, _, err := runSim(filepath.Join(t.TempDir(), "run"), seed, 150, nil, simulate.DefaultRoles, false)
		require.NoError(t, err)

		if res.Violation != nil {
			var out bytes.Buffer
			simulate.Report(&out, res, "", "", 20)
			t.Errorf("seed %d:\n%s", seed, out.String())
		}
	}
}

// Seed 303 is a copy that dies on its boot with its task's packet still queued: the beat forgot the copy, its queue with
// it, and nothing said what became of the packet (step 209, before forget closed the card of every line it drops).
func TestSimForgottenCopyAccountsForItsQueue(t *testing.T) {
	simTestEnv(t)

	res, _, err := runSim(filepath.Join(t.TempDir(), "run"), 303, 209, nil, simulate.DefaultRoles, false)
	require.NoError(t, err)

	if res.Violation != nil {
		var out bytes.Buffer
		simulate.Report(&out, res, "", "", 20)
		t.Errorf("seed 303:\n%s", out.String())
	}
}

// Seed 14 (no faults) is a review reject that hands the task to another instance of its role while the instance that worked
// it still runs the task's conversation on its next task: the new one must not resume that conversation too (step 402,
// before TaskStart passed over a conversation another instance runs).
func TestSimReopenedTaskNeverResumesAConversationAnotherInstanceRuns(t *testing.T) {
	simTestEnv(t)

	res, _, err := runSim(filepath.Join(t.TempDir(), "run"), 14, 402, []string{}, simulate.DefaultRoles, false)
	require.NoError(t, err)

	if res.Violation != nil {
		var out bytes.Buffer
		simulate.Report(&out, res, "", "", 20)
		t.Errorf("seed 14:\n%s", out.String())
	}
}

// A seed is the whole input: run twice in the same place, every step leaves the crew's files byte for byte the same.
func TestSimReplaysExactly(t *testing.T) {
	simTestEnv(t)

	base := filepath.Join(t.TempDir(), "run")

	a, _, err := runSim(base, 5, 120, nil, simulate.DefaultRoles, false)
	require.NoError(t, err)

	b, _, err := runSim(base, 5, 120, nil, simulate.DefaultRoles, false)
	require.NoError(t, err)

	require.Len(t, a.Steps, 120)
	assert.Empty(t, simulate.Diverged(a, b))
}

// A seed's run does not depend on where it is run from: from a checkout with a built ./zmina in it and from a clean dir,
// every step is the same (before the sim's zmina was the bare word "zmina", which the hooks check looked up in the cwd).
func TestSimIgnoresTheWorkingDirectory(t *testing.T) {
	simTestEnv(t)

	base := filepath.Join(t.TempDir(), "run")
	checkout, clean := t.TempDir(), t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(checkout, "zmina"), []byte("#!/bin/sh\n"), 0o700))

	t.Chdir(checkout)

	a, _, err := runSim(base, 5, 120, nil, simulate.DefaultRoles, false)
	require.NoError(t, err)

	t.Chdir(clean)

	b, _, err := runSim(base, 5, 120, nil, simulate.DefaultRoles, false)
	require.NoError(t, err)

	require.Len(t, a.Steps, 120)
	assert.Empty(t, simulate.Diverged(a, b))
}

// simCmd runs zmina sim with args, its temp dirs under tmp, and gives back what it printed and its error.
func simCmd(t *testing.T, tmp string, args ...string) (string, string, error) {
	t.Helper()
	simTestEnv(t)
	t.Setenv("TMPDIR", tmp)

	var out, errb bytes.Buffer

	root := NewRoot(&out, &errb)
	root.SetArgs(append([]string{"sim", "run"}, args...))
	root.SetIn(strings.NewReader(""))

	err := root.Execute()

	return out.String(), errb.String(), err
}

// snapshot is every file under dir, by its path, with its bytes.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()

	files := map[string]string{}
	require.NoError(t, filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}

		b, err := os.ReadFile(p)
		files[p] = string(b)

		return err
	}))

	return files
}

// A crew file is read for what its YAML means — anchors, aliases and merge keys resolved, a role declared with nothing
// an empty role — and nothing is written beside it: no history, no notice. A key it does not know is a warning, said.
func TestSimCrewFileIsReadAsMeantAndLeftAlone(t *testing.T) {
	src := t.TempDir()
	file := filepath.Join(src, "crew.yaml")
	require.NoError(t, os.WriteFile(file, []byte(`x-defaults: &defaults
  context_max: 60k
  keep: manual
  instances: 3
dispatcher: dispatcher
unknown_setting: true
roles:
  dispatcher:
  dev:
    <<: *defaults
    boot: run the build
    dir: /nowhere
  reviewer:
    runtime: codex
`), 0o600))

	before := snapshot(t, src)
	tmp := t.TempDir()

	out, errs, err := simCmd(t, tmp, "--crew-file", file, "--seed", "540001", "--steps", "1", "--faults", "none", "--keep")
	require.NoError(t, err, out+errs)
	assert.Contains(t, errs, "unknown_setting")
	assert.Equal(t, before, snapshot(t, src), "the crew file's directory is left as it was")

	made, err := os.ReadFile(filepath.Join(simulate.Base(540001), "crew", "crew.yaml"))
	require.NoError(t, err, out)

	var got struct {
		Roles map[string]map[string]any `yaml:"roles"`
	}
	require.NoError(t, yaml.Unmarshal(made, &got))
	assert.Equal(t, map[string]any{"boot": "sim boot", "context_max": "60k", "keep": "manual", "instances": 3}, got.Roles["dev"])
	assert.Equal(t, map[string]any{"boot": "sim boot"}, got.Roles["dispatcher"])
	assert.Equal(t, map[string]any{"boot": "sim boot", "model": "gpt-5"}, got.Roles["reviewer"])
}

// --keep with --replay-check keeps the files it names: the replay's, in the same dir.
func TestSimKeepWithReplayCheckKeepsTheFiles(t *testing.T) {
	out, errs, err := simCmd(t, t.TempDir(), "--seed", "540002", "--steps", "20", "--faults", "none", "--keep", "--replay-check")
	require.NoError(t, err, out+errs)

	_, dir, ok := strings.Cut(strings.TrimSpace(out), "(files: ")
	require.True(t, ok, out)
	assert.DirExists(t, strings.TrimSuffix(dir, ")"))
}

func TestSimDuration(t *testing.T) {
	tmp := t.TempDir()
	out, _, err := simCmd(t, tmp, "--duration", "10m", "--seed", "4", "--replay-check")
	require.NoError(t, err)
	require.Contains(t, out, "simulated span")
	_, _, err = simCmd(t, tmp, "--duration", "72h", "--steps", "1", "--seed", "4")
	require.ErrorContains(t, err, "step limit")
	_, _, err = simCmd(t, tmp, "--duration", "0")
	require.ErrorContains(t, err, "positive duration")
}
