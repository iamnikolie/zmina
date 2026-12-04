package cmd

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// zmAliased runs one command line on a fresh tree with old names made for the test: asks and todo list for todo ls, remark for
// note, brief for the SessionStart hook's pending --brief.
func zmAliased(t *testing.T, args ...string) (string, string, error) {
	t.Helper()

	var out, errb bytes.Buffer

	a := &app{out: &out, err: &errb}
	root := newRoot(a)
	root.AddCommand(a.aliasCommand("asks", "todo", "ls"), a.aliasCommand("remark", "note"), a.aliasCommand("brief", "pending", "--brief"))

	todo, _, err := root.Find([]string{"todo"})
	require.NoError(t, err)
	todo.AddCommand(a.aliasCommand("list", "todo", "ls"))

	root.SetArgs(args)
	err = root.Execute()

	return out.String(), errb.String(), err
}

// An old name prints what the new command prints, --json and --help included, and ends as it ends, its exit code too.
func TestAliasRunsTheNewCommand(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux")
	}

	file := testCrew(t, "")

	_, _, err := zm(t, file, "todo", "add", "Which logo for acme?", "--title", "logo")
	require.NoError(t, err)

	for _, args := range [][]string{{"--json"}, {}, {"--help"}} {
		want, _, wantErr := zmAliased(t, append([]string{"--crew", file, "todo", "ls"}, args...)...)
		require.NoError(t, wantErr)

		for _, old := range [][]string{{"asks"}, {"todo", "list"}} {
			got, _, gotErr := zmAliased(t, append(append([]string{"--crew", file}, old...), args...)...)
			require.NoError(t, gotErr)
			assert.Equal(t, want, got, "%v %v", old, args)
		}
	}

	// The dispatcher is not up: note --if-up ends with its own code, and so does its old name, flags after it parsed by note.
	want, wantErrOut, wantErr := zmAliased(t, "--crew", file, "note", "--if-up", "hello")
	got, gotErrOut, gotErr := zmAliased(t, "remark", "--if-up", "--crew", file, "hello")

	var we, ge *exitError
	require.ErrorAs(t, wantErr, &we)
	require.ErrorAs(t, gotErr, &ge)
	assert.Equal(t, exitDown, ge.code)
	assert.Equal(t, we.msg, ge.msg)
	assert.Equal(t, want, got)
	assert.Equal(t, 1, strings.Count(gotErrOut, "Error: "+we.msg), "the error is printed once: %s", gotErrOut)
	assert.Equal(t, 1, strings.Count(wantErrOut, "Error: "+we.msg))
}

// An old name says what it is now once a day for each crew and name, and never on a hook's run.
func TestAliasNoticeOnceADay(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux")
	}

	file := testCrew(t, "")
	notice := "zmina asks is now zmina todo ls\n"

	_, errOut, err := zmAliased(t, "--crew", file, "asks")
	require.NoError(t, err)
	assert.Equal(t, notice, errOut)

	_, errOut, err = zmAliased(t, "--crew", file, "asks", "--json")
	require.NoError(t, err)
	assert.Empty(t, errOut, "told once a day")

	_, errOut, err = zmAliased(t, "--crew", file, "todo", "list")
	require.NoError(t, err)
	assert.Equal(t, "zmina todo list is now zmina todo ls\n", errOut, "each name is told")

	// A day later it is told again.
	marks, err := filepath.Glob(filepath.Join(filepath.Dir(file), "noise", "alias", "*"))
	require.NoError(t, err)
	require.Len(t, marks, 2)

	for _, m := range marks {
		old := time.Now().Add(-aliasNoticeEvery - time.Minute)
		require.NoError(t, os.Chtimes(m, old, old))
	}

	_, errOut, err = zmAliased(t, "--crew", file, "asks")
	require.NoError(t, err)
	assert.Equal(t, notice, errOut)

	// Another crew is told on its own.
	other := testCrew(t, "")

	_, errOut, err = zmAliased(t, "--crew", other, "asks")
	require.NoError(t, err)
	assert.Equal(t, notice, errOut)

	// A hook's run says nothing, ever, and prints what the new command prints.
	want, wantErrOut, wantErr := zm(t, file, "pending", "--brief")
	got, gotErrOut, gotErr := zmAliased(t, "--crew", file, "brief")
	assert.Equal(t, wantErr == nil, gotErr == nil)
	assert.Equal(t, want, got)
	assert.Equal(t, wantErrOut, gotErrOut)
	assert.NotContains(t, gotErrOut, "is now")

	marks, err = filepath.Glob(filepath.Join(filepath.Dir(file), "noise", "alias", "*"))
	require.NoError(t, err)
	assert.Len(t, marks, 2, "a hook's run marks nothing")
}

// The ticker's run is as quiet as a hook's, whatever word reaches tick.
func TestAliasQuiet(t *testing.T) {
	assert.True(t, aliasQuiet("tick", false))
	assert.True(t, aliasQuiet("sys tick", false))
	assert.True(t, aliasQuiet("pending", true))
	assert.False(t, aliasQuiet("todo ls", false))
	assert.False(t, aliasQuiet("ticker status", false))
}

// No crew file: the notice is said each time and nothing is made where the crew would be.
func TestAliasNoticeWithoutACrew(t *testing.T) {
	dir := t.TempDir()
	a := &app{crew: filepath.Join(dir, "acme", "crew.yaml")}
	now := time.Now()

	assert.True(t, a.aliasNoticeDue("asks", now))
	assert.True(t, a.aliasNoticeDue("asks", now))

	_, err := os.Stat(filepath.Join(dir, "acme"))
	assert.True(t, errors.Is(err, os.ErrNotExist))
}
