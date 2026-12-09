//go:build slow

// A far zmina built by go from this tree (and from an older commit): the real go tool and a real second zmina over sh.
// They run in make test and make test-slow, not in the fast gate (see AGENTS.md, the slow tag).

package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// buildEnv is the environment before any test moved HOME.
var buildEnv = os.Environ()

// buildZmina builds zmina at the commit rev ("" for this tree) into dir.
func buildZmina(t *testing.T, dir, rev string) string {
	t.Helper()
	src := ".."
	if rev != "" {
		if exec.Command("git", "-C", "..", "cat-file", "-e", rev+"^{commit}").Run() != nil {
			t.Skip("no commit " + rev + " in this clone")
		}

		src = filepath.Join(dir, "src-"+rev)
		require.NoError(t, os.MkdirAll(src, 0o700))
		archive := exec.Command("sh", "-c", "git archive "+rev+" | tar -x -C "+src)
		archive.Dir = ".."
		out, err := archive.CombinedOutput()
		require.NoError(t, err, string(out))
	}

	bin := filepath.Join(dir, "zmina-"+rev)
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Dir, build.Env = src, buildEnv // the go caches of the HOME the tests started with
	out, err := build.CombinedOutput()
	require.NoError(t, err, string(out))

	return bin
}

// farNode is a node "far" run by the zmina at bin, with a default crew (role alpha) and an ops crew (role beta),
// its $ZMINA_CREW set to ops; withDefaultDir adds a crew dir named default (role gamma). It is this crew's peer.
func farNode(t *testing.T, file, bin string, withDefaultDir bool) {
	t.Helper()
	far := t.TempDir()
	crews := map[string]string{".zmina": "alpha", ".zmina/ops": "beta"}
	if withDefaultDir {
		crews[".zmina/default"] = "gamma"
	}
	for crewDir, role := range crews {
		require.NoError(t, os.MkdirAll(filepath.Join(far, crewDir), 0o700))
		body := "name: far" + role + "\nnamespace: " + filepath.Join(far, "ns") + "\ndir: " + far + "\nclaude: /bin/false\nroles:\n  dispatcher: {}\n  " + role + ": {}\n"
		require.NoError(t, os.WriteFile(filepath.Join(far, crewDir, "crew.yaml"), []byte(body), 0o600))
	}
	line := "env HOME=" + far + " ZMINA_CREW=" + filepath.Join(far, ".zmina", "ops", "crew.yaml") + " " + bin
	out, err := exec.Command("sh", "-c", line+" node init --name far --owner").CombinedOutput()
	require.NoError(t, err, string(out))
	_, _, _ = zm(t, file, "node", "peer", "rm", "far")
	_, _, err = zm(t, file, "node", "peer", "add", "far", "--cmd", line)
	require.NoError(t, err)
}

// A real far zmina, its $ZMINA_CREW set to another crew: <node>/default is its default crew all the same, and
// <node>/ops its ops crew — also next to a crew dir named default.
func TestRemoteDefaultIsTheDefaultCrew(t *testing.T) {
	if testing.Short() {
		t.Skip("builds zmina")
	}

	file, dir := remoteCrew(t)
	bin := buildZmina(t, dir, "")

	for _, withDefaultDir := range []bool{false, true} {
		farNode(t, file, bin, withDefaultDir)

		got, _, err := zm(t, file, "ls", "far/default", "--all")
		require.NoError(t, err)
		assert.Contains(t, got, "alpha")
		assert.NotContains(t, got, "beta", "its $ZMINA_CREW does not pick the crew")
		assert.NotContains(t, got, "gamma", "nor a crew dir named default")

		got, _, err = zm(t, file, "ls", "far/ops", "--all")
		require.NoError(t, err)
		assert.Contains(t, got, "beta")
	}
}

// A far zmina older than this one (it names no crew files): its named crews as before; its default crew is refused,
// with or without a crew dir named default, never another crew.
func TestRemoteOlderFarZmina(t *testing.T) {
	if testing.Short() {
		t.Skip("builds zmina")
	}

	file, dir := remoteCrew(t)
	old := buildZmina(t, dir, "6e1307a")

	for _, withDefaultDir := range []bool{false, true} {
		farNode(t, file, old, withDefaultDir)

		_, _, err := zm(t, file, "ls", "far/default", "--all")
		require.ErrorContains(t, err, "update zmina on far")

		got, _, err := zm(t, file, "ls", "far/ops", "--all")
		require.NoError(t, err)
		assert.Contains(t, got, "beta")
		assert.NotContains(t, got, "alpha")
	}
}
