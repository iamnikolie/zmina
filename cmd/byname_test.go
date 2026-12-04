package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// nameWorld is node alpha with organization acme (its main crew acme and acme-office here, acme-lab on beta), a lone
// crew solo and a lone crew peek that the command shadows.
func nameWorld(t *testing.T) {
	t.Helper()

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ZMINA_ROLE", "")
	t.Setenv("ZMINA_CREW", "")
	t.Setenv("CODEX_THREAD_ID", "")

	for _, name := range []string{"acme", "acme-office", "solo", "peek"} {
		path := filepath.Join(home, ".zmina", name, "crew.yaml")
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte("name: "+name+"\nnamespace: "+filepath.Join(home, "ns")+"\ndir: "+home+
			"\nclaude: /usr/bin/true\nremote_control: false\nroles:\n  dispatcher:\n    boot: hello\n  alex: {}\n"), 0o600))
	}

	first := filepath.Join(home, ".zmina", "acme", "crew.yaml")

	_, _, err := zm(t, first, "node", "init", "--name", "alpha", "--owner")
	require.NoError(t, err)

	_, _, err = zm(t, first, "org", "set", "acme", "--home", "alpha", "--member", "acme=alpha", "--member", "acme-office=alpha",
		"--member", "acme-lab=beta")
	require.NoError(t, err)
}

// zmLine runs a command line as zmina's main does, a name first read by byName.
func zmLine(args ...string) (string, string, error) {
	var out, errb bytes.Buffer

	err := runLine(NewRoot(&out, &errb), args)

	return out.String(), errb.String(), err
}

// A name first runs the command in that crew, as --config does: an organization's crew by its short, its main crew, a
// lone crew.
func TestNameRunsTheCommandInThatCrew(t *testing.T) {
	nameWorld(t)

	_, _, err := zmLine("--config", "acme-office", "todo", "add", "check the invoices", "--title", "invoices")
	require.NoError(t, err)

	for _, c := range []struct{ line, config []string }{
		{[]string{"acme", "office", "todo"}, []string{"--config", "acme-office", "todo"}},
		{[]string{"acme", "office", "todo", "ls"}, []string{"--config", "acme-office", "todo", "ls"}},
		{[]string{"acme", "acme-office", "todo", "ls", "--json"}, []string{"--config", "acme-office", "todo", "ls", "--json"}},
		{[]string{"acme", "todo", "ls"}, []string{"--config", "acme", "todo", "ls"}},
		{[]string{"solo", "ls"}, []string{"--config", "solo", "ls"}},
	} {
		out, errOut, err := zmLine(c.line...)
		wantOut, wantErr, wantE := zmLine(c.config...)

		assert.Equal(t, wantOut, out, "%v", c.line)
		assert.Equal(t, wantErr, errOut, "%v", c.line)
		assert.Equal(t, wantE == nil, err == nil, "%v: %v", c.line, err)
	}

	out, _, err := zmLine("acme", "office", "todo", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "invoices")

	out, _, err = zmLine("acme", "todo", "ls")
	require.NoError(t, err)
	assert.NotContains(t, out, "invoices")
}

// A first word that names nothing is cobra's, with the command meant; a command name beats a crew of that name; what
// is not built yet or not on this node says so.
func TestNameLineRefusals(t *testing.T) {
	nameWorld(t)

	_, errOut, err := zmLine("lss")
	require.Error(t, err)
	assert.Contains(t, errOut, "unknown command \"lss\"")
	assert.Contains(t, errOut, "Did you mean this?\n")
	assert.Contains(t, errOut, "\tls\n")

	_, _, err = zmLine("acme", "lab", "todo")
	require.ErrorContains(t, err, "crew acme-lab of organization acme is not on this node")

	for _, line := range [][]string{{"acme", "tasks"}, {"acme", "office"}, {"acme", "office", "alex"}} {
		_, errOut, err = zmLine(line...)
		require.ErrorContains(t, err, "not here yet", "%v", line)
		assert.Contains(t, errOut, "Error: zmina ", "%v", line)
	}

	_, _, err = zmLine("acme", "office", "nobody")
	require.ErrorContains(t, err, "acme-office has no role \"nobody\"")
}

// zmina --help begins with the names to type, but one a command shadows; doctor warns of that one.
func TestNamesInHelpAndDoctor(t *testing.T) {
	nameWorld(t)

	out, _, err := zmLine("--help")
	require.NoError(t, err)
	assert.Contains(t, out, "\n\nNames to type, zmina <name> [<crew>] <command>: acme (lab, office) · solo\n\n")

	out, _, _ = zmLine("--config", "solo", "doctor")
	assert.Contains(t, out, "warn  names     peek is a command: zmina peek runs it, never organization or crew peek\n")
}

// ~/.zmina/crew.yaml and ~/.zmina/default/crew.yaml are both crew default: a name runs in neither, and doctor says so.
func TestNameOfTwoCrewsRunsInNeither(t *testing.T) {
	nameWorld(t)

	home := os.Getenv("HOME")
	primary := filepath.Join(home, ".zmina", "crew.yaml")
	second := filepath.Join(home, ".zmina", "default", "crew.yaml")

	for _, path := range []string{primary, second} {
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte("namespace: "+filepath.Join(home, "ns")+"\ndir: "+home+
			"\nclaude: /usr/bin/true\nremote_control: false\nroles:\n  dispatcher:\n    boot: hello\n"), 0o600))
	}

	_, _, err := zmLine("default", "todo", "add", "check the invoices", "--title", "invoices")
	require.ErrorContains(t, err, "two crews are named default here, "+primary+" and "+second+": name one with --crew <file>")

	for _, path := range []string{primary, second} {
		out, _, err := zmLine("--crew", path, "todo", "ls")
		require.NoError(t, err)
		assert.NotContains(t, out, "invoices", path)
	}

	out, _, _ := zmLine("--crew", primary, "doctor")
	assert.Contains(t, out, "warn  names     two crews are named default, "+primary+" and "+second+": zmina default runs in neither\n")
}
