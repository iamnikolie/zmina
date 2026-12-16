package cmd

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/meshing"
	"github.com/iamnikolie/zmina/internal/peercli"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// zmAliased runs one command line on a fresh tree with old names made for the test: asks and todo list for todo ls, remark for
// note, brief for the SessionStart hook's lines unacked --brief.
func zmAliased(t *testing.T, args ...string) (string, string, error) {
	t.Helper()

	var out, errb bytes.Buffer

	a := &app{App: &cli.App{Out: &out, Err: &errb}}
	root := newRoot(a)
	root.AddCommand(a.AliasCommand("asks", "todo", "ls"), a.AliasCommand("remark", "note"), a.AliasCommand("brief", "lines", "unacked", "--brief"))

	todo, _, err := root.Find([]string{"todo"})
	require.NoError(t, err)
	todo.AddCommand(a.AliasCommand("list", "todo", "ls"))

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

	var we, ge *cli.ExitError
	require.ErrorAs(t, wantErr, &we)
	require.ErrorAs(t, gotErr, &ge)
	assert.Equal(t, meshing.ExitDown, ge.Code)
	assert.Equal(t, we.Msg, ge.Msg)
	assert.Equal(t, want, got)
	assert.Equal(t, 1, strings.Count(gotErrOut, "Error: "+we.Msg), "the error is printed once: %s", gotErrOut)
	assert.Equal(t, 1, strings.Count(wantErrOut, "Error: "+we.Msg))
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
	marks, err := filepath.Glob(filepath.Join(filepath.Dir(file), "noise", "alias", "????????????????"))
	require.NoError(t, err)
	require.Len(t, marks, 2)

	for _, m := range marks {
		old := time.Now().Add(-cli.AliasNoticeEvery - time.Minute)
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
	want, wantErrOut, wantErr := zm(t, file, "lines", "unacked", "--brief")
	got, gotErrOut, gotErr := zmAliased(t, "--crew", file, "brief")
	assert.Equal(t, wantErr == nil, gotErr == nil)
	assert.Equal(t, want, got)
	assert.Equal(t, wantErrOut, gotErrOut)
	assert.NotContains(t, gotErrOut, "is now")

	marks, err = filepath.Glob(filepath.Join(filepath.Dir(file), "noise", "alias", "????????????????"))
	require.NoError(t, err)
	assert.Len(t, marks, 2, "a hook's run marks nothing")
}

// The ticker's run is as quiet as a hook's, whatever word reaches tick.
func TestAliasQuiet(t *testing.T) {
	assert.True(t, cli.AliasQuiet("tick", false))
	assert.True(t, cli.AliasQuiet("sys tick", false))
	assert.True(t, cli.AliasQuiet("pending", true))
	assert.False(t, cli.AliasQuiet("todo ls", false))
	assert.False(t, cli.AliasQuiet("ticker status", false))
}

// Runs side by side tell it once between them.
func TestAliasNoticeOnceAcrossRuns(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "crew.yaml")
	require.NoError(t, os.WriteFile(file, []byte("name: acme\n"), 0o600))

	a := &app{App: &cli.App{CrewFile: file}}
	now := time.Now()

	var (
		wg   sync.WaitGroup
		told atomic.Int32
	)

	for range 32 {
		wg.Add(1)

		go func() {
			defer wg.Done()

			if a.AliasNoticeDue("asks", now) {
				told.Add(1)
			}
		}()
	}

	wg.Wait()
	assert.Equal(t, int32(1), told.Load())
}

// Runs side by side that read their own clocks tell it once between them, whichever takes the lock first, over a mark
// that has run out; a mark a day or more ahead of the clock is told again, and does not silence the name for good.
func TestAliasNoticeOnceAcrossClocks(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "crew.yaml")
	require.NoError(t, os.WriteFile(file, []byte("name: acme\n"), 0o600))

	a := &app{App: &cli.App{CrewFile: file}}
	base := time.Now()

	// A later clock first, an earlier one after it: the earlier is not told again.
	require.True(t, a.AliasNoticeDue("asks", base.Add(time.Second)))
	assert.False(t, a.AliasNoticeDue("asks", base))

	marks, err := filepath.Glob(filepath.Join(dir, "noise", "alias", "????????????????"))
	require.NoError(t, err)
	require.Len(t, marks, 1)

	for round, at := range []time.Time{base.Add(-cli.AliasNoticeEvery - time.Minute), base.Add(cli.AliasNoticeEvery + time.Minute)} {
		require.NoError(t, os.Chtimes(marks[0], at, at))

		var (
			wg    sync.WaitGroup
			start = make(chan struct{})
			told  atomic.Int32
		)

		for i := range 32 {
			wg.Add(1)

			go func() {
				defer wg.Done()

				<-start
				// Each run reads its own clock, some later than the run that locks first.
				now := time.Now().Add(time.Duration((i*7)%32) * time.Millisecond)

				if a.AliasNoticeDue("asks", now) {
					told.Add(1)
				}
			}()
		}

		close(start)
		wg.Wait()
		assert.Equal(t, int32(1), told.Load(), "round %d", round)
	}
}

// zmina help <Tab> offers the topics as cobra's own help did, all among them, and no files.
func TestHelpCompletesTopics(t *testing.T) {
	out, err := zmHelp(t, "__complete", "help", "ta")
	require.NoError(t, err)
	assert.Contains(t, out, "task\t")
	assert.True(t, strings.HasSuffix(out, ":4\n"), out)

	out, err = zmHelp(t, "__complete", "help", "")
	require.NoError(t, err)
	assert.Contains(t, out, "all\t")
	assert.Contains(t, out, "todo\t")
	assert.NotContains(t, out, "_courier")

	out, err = zmHelp(t, "__complete", "help", "todo", "ad")
	require.NoError(t, err)
	assert.Contains(t, out, "add\t")
	assert.NotContains(t, out, "all\t")
	assert.True(t, strings.HasSuffix(out, ":4\n"), out)
}

// No crew file: the notice is said each time and nothing is made where the crew would be.
func TestAliasNoticeWithoutACrew(t *testing.T) {
	dir := t.TempDir()
	a := &app{App: &cli.App{CrewFile: filepath.Join(dir, "acme", "crew.yaml")}}
	now := time.Now()

	assert.True(t, a.AliasNoticeDue("asks", now))
	assert.True(t, a.AliasNoticeDue("asks", now))

	_, err := os.Stat(filepath.Join(dir, "acme"))
	assert.True(t, errors.Is(err, os.ErrNotExist))
}

// A name keeps one file under noise/alias, its mark, which is also its lock; the lock file an earlier build kept beside a
// mark goes with the next notice of that name.
func TestAliasNoticeKeepsOneFilePerName(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "crew.yaml")
	require.NoError(t, os.WriteFile(file, []byte("name: acme\n"), 0o600))

	a := &app{App: &cli.App{CrewFile: file}}
	now := time.Now()

	require.True(t, a.AliasNoticeDue("asks", now))

	marks, err := filepath.Glob(filepath.Join(dir, "noise", "alias", "*"))
	require.NoError(t, err)
	require.Len(t, marks, 1)

	require.NoError(t, os.WriteFile(marks[0]+".lock", nil, 0o600))
	assert.False(t, a.AliasNoticeDue("asks", now))
	assert.True(t, a.AliasNoticeDue("todo list", now))

	all, err := filepath.Glob(filepath.Join(dir, "noise", "alias", "*"))
	require.NoError(t, err)
	assert.Len(t, all, 2, "two names, two marks, no lock files: %v", all)
}

// What a far zmina says on its error stream reaches the owner without its old-name notice: this zmina asked with the old
// word on purpose, and the notice is never taken for the far side's reason.
func TestDropOldNameNotices(t *testing.T) {
	assert.Equal(t, "Error: no crew here\n", peercli.DropOldNameNotices("Error: no crew here\nzmina space is now zmina org space\n"))
	assert.Equal(t, "", peercli.DropOldNameNotices("zmina connect is now zmina ui connect\n"))
	assert.Equal(t, "zmina ui is not running\n", peercli.DropOldNameNotices("zmina ui is not running\n"))
}
