package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/worklist"
	"github.com/iamnikolie/zmina/internal/cli/working"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const workCrewRoles = "  dev:\n    boot: hi\n  reviewer:\n    boot: hi\n"

// A work is filed with what changes, why and a done check; a title that names the doing is refused.
func TestWorkNewChecksWhatIsFiled(t *testing.T) {
	crewFile := testCrew(t, workCrewRoles)

	_, _, err := zm(t, crewFile, "work", "new", "--title", "The tool signs in with a stolen link no more")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no --why")
	assert.Contains(t, err.Error(), "no --done-when")

	_, _, err = zm(t, crewFile, "work", "new", "--title", "Audit the login", "--why", "alex asked", "--done-when", "x")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "names the doing")

	out, _, err := zm(t, crewFile, "work", "new", "--title", "Audit the login", "--why", "alex asked", "--done-when", "x", "--as-is")
	require.NoError(t, err)
	assert.Equal(t, "W-1 · Audit the login\n", out)

	_, _, err = zm(t, crewFile, "work", "new", "--title", "A part", "--why", "w", "--done-when", "d", "--parent", "W-9")
	require.ErrorIs(t, err, work.ErrNotFound)
}

// A task filed with --work is a step of the work; the work's status follows its steps, its review is a step too, and a work
// whose steps are all done is ready.
func TestWorkFollowsItsSteps(t *testing.T) {
	crewFile := testCrew(t, workCrewRoles)

	_, _, err := zm(t, crewFile, "work", "new", "--title", "A new release of the tool is out", "--why", "alex asked",
		"--done-when", "the release page lists it")
	require.NoError(t, err)

	out, _, err := zm(t, crewFile, "task", "new", "dev", "--work", "W-1", "build the release")
	require.NoError(t, err)
	assert.Contains(t, out, "T-1")

	c, err := crew.Load(crewFile)
	require.NoError(t, err)

	tk, err := cli.TaskStore(c).Get("T-1")
	require.NoError(t, err)
	assert.Equal(t, []string{"W-1"}, tk.Works)

	out, _, err = zm(t, crewFile, "work", "show", "W-1", "--json")
	require.NoError(t, err)

	var v working.View
	require.NoError(t, json.Unmarshal([]byte(out), &v))
	assert.Equal(t, work.Going, v.Status.State)
	assert.Equal(t, 1, v.Status.Steps)
	assert.Equal(t, "dev: build the release", v.Status.Now)

	_, _, err = zm(t, crewFile, "task", "done", "T-1")
	require.NoError(t, err)

	out, _, err = zm(t, crewFile, "work", "ls", "--json")
	require.NoError(t, err)

	var rows []working.Row
	require.NoError(t, json.Unmarshal([]byte(out), &rows))
	require.Len(t, rows, 1)
	assert.True(t, rows[0].Status.Ready)

	_, _, err = zm(t, crewFile, "task", "new", "dev", "--work", "W-7", "x")
	require.ErrorIs(t, err, work.ErrNotFound)
}

// A work is a part of another; the parent counts it, and a loop of parents is refused.
func TestWorkParts(t *testing.T) {
	crewFile := testCrew(t, workCrewRoles)

	for _, title := range []string{"The tools are safe from a stolen link", "A new release of the tool is out"} {
		_, _, err := zm(t, crewFile, "work", "new", "--title", title, "--why", "alex asked", "--done-when", "x")
		require.NoError(t, err)
	}

	out, _, err := zm(t, crewFile, "work", "part", "W-2", "W-1")
	require.NoError(t, err)
	assert.Equal(t, "W-2 · part of W-1\n", out)

	_, _, err = zm(t, crewFile, "work", "part", "W-1", "W-2")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already a part of")

	_, _, err = zm(t, crewFile, "work", "part", "W-1", "W-1")
	require.Error(t, err)

	out, _, err = zm(t, crewFile, "work", "show", "W-1")
	require.NoError(t, err)
	assert.Contains(t, out, "parts (0/1 done)")
	assert.Contains(t, out, "W-2")

	out, _, err = zm(t, crewFile, "work", "ls", "--top")
	require.NoError(t, err)
	assert.Contains(t, out, "W-1")
	assert.NotContains(t, out, "W-2 ")
}

// A work waits on an answer from outside until a date; done and drop close it, reopen opens it again.
func TestWorkWaitAndClose(t *testing.T) {
	crewFile := testCrew(t, workCrewRoles)

	_, _, err := zm(t, crewFile, "work", "new", "--title", "The client has our answer on the dates", "--why", "the client asked",
		"--done-when", "the answer is sent and he replied")
	require.NoError(t, err)

	_, _, err = zm(t, crewFile, "work", "wait", "W-1", "outside")
	require.Error(t, err, "an answer from outside needs a follow-up date")

	out, _, err := zm(t, crewFile, "work", "wait", "W-1", "outside", "--what", "the client's reply", "--until", "3d")
	require.NoError(t, err)
	assert.Contains(t, out, "waits on outside: the client's reply")

	out, _, err = zm(t, crewFile, "work", "show", "W-1")
	require.NoError(t, err)
	assert.Contains(t, out, "waiting on the client's reply, follow up")

	_, _, err = zm(t, crewFile, "work", "set", "W-1", "--now", "sent Monday, follow up Thursday")
	require.NoError(t, err)

	out, _, err = zm(t, crewFile, "work", "drop", "W-1", "--note", "the client went elsewhere")
	require.NoError(t, err)
	assert.Contains(t, out, "W-1 · dropped")

	_, _, err = zm(t, crewFile, "task", "new", "dev", "--work", "W-1", "x")
	require.Error(t, err, "a closed work takes no step")

	_, _, err = zm(t, crewFile, "work", "reopen", "W-1")
	require.NoError(t, err)

	c, err := crew.Load(crewFile)
	require.NoError(t, err)

	w, err := worklist.WorkStore(c).Get("W-1")
	require.NoError(t, err)
	assert.Equal(t, work.Going, w.State)
	assert.Nil(t, w.Closed)
}

// work add makes an existing task a step, and --remove takes it out.
func TestWorkAddTakesExistingTasks(t *testing.T) {
	crewFile := testCrew(t, workCrewRoles)

	_, _, err := zm(t, crewFile, "task", "new", "dev", "--work", "-", "fix the export")
	require.NoError(t, err)

	_, _, err = zm(t, crewFile, "work", "new", "--title", "The export opens in the bank's tool", "--why", "alex asked",
		"--done-when", "the bank's tool reads it")
	require.NoError(t, err)

	out, _, err := zm(t, crewFile, "work", "add", "W-1", "T-1")
	require.NoError(t, err)
	assert.Equal(t, "T-1 · step of W-1\n", out)

	c, err := crew.Load(crewFile)
	require.NoError(t, err)

	tk, err := cli.TaskStore(c).Get("T-1")
	require.NoError(t, err)
	assert.Equal(t, []string{"W-1"}, tk.Works)

	_, _, err = zm(t, crewFile, "work", "add", "W-1", "T-1", "--remove")
	require.NoError(t, err)

	tk, err = cli.TaskStore(c).Get("T-1")
	require.NoError(t, err)
	assert.Empty(t, tk.Works)
	assert.Equal(t, task.Open, tk.State)
}

// A step a role files while it holds a work's step is a step of the same work; --work - files it outside.
func TestWorkStepFiledByARoleOnAWork(t *testing.T) {
	crewFile := testCrew(t, workCrewRoles)

	_, _, err := zm(t, crewFile, "work", "new", "--title", "A new release of the tool is out", "--why", "alex asked",
		"--done-when", "the release page lists it")
	require.NoError(t, err)

	_, _, err = zm(t, crewFile, "task", "new", "dev", "--work", "W-1", "build the release")
	require.NoError(t, err)

	t.Setenv("ZMINA_ROLE", "dev")

	_, errOut, err := zm(t, crewFile, "task", "new", "reviewer", "look at the changelog")
	require.NoError(t, err)
	assert.Contains(t, errOut, "T-2 is a step of W-1, as T-1 is")

	_, _, err = zm(t, crewFile, "task", "new", "reviewer", "--work", "-", "something else")
	require.NoError(t, err)

	c, err := crew.Load(crewFile)
	require.NoError(t, err)

	t2, err := cli.TaskStore(c).Get("T-2")
	require.NoError(t, err)
	assert.Equal(t, []string{"W-1"}, t2.Works)

	t3, err := cli.TaskStore(c).Get("T-3")
	require.NoError(t, err)
	assert.Empty(t, t3.Works)
}

// A role closes a step of a work only with its handoff; the owner's hand closes it without.
func TestWorkStepClosesWithItsHandoff(t *testing.T) {
	crewFile := testCrew(t, workCrewRoles)

	_, _, err := zm(t, crewFile, "work", "new", "--title", "A new release of the tool is out", "--why", "alex asked",
		"--done-when", "the release page lists it")
	require.NoError(t, err)

	for range 2 {
		_, _, err = zm(t, crewFile, "task", "new", "dev", "--work", "W-1", "build the release")
		require.NoError(t, err)
	}

	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err = zm(t, crewFile, "task", "done", "T-1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "a step closes with its handoff")

	res := filepath.Join(t.TempDir(), "result.json")
	require.NoError(t, os.WriteFile(res, []byte(`{"summary":"built","done":"the release is built","remaining":"nothing",`+
		`"open_questions":"none","artifacts":"dist/","next_step":"publish"}`), 0o600))

	_, _, err = zm(t, crewFile, "task", "done", "T-1", "--result", res)
	require.NoError(t, err)

	t.Setenv("ZMINA_ROLE", "")

	_, _, err = zm(t, crewFile, "task", "done", "T-2")
	require.NoError(t, err, "the owner's hand closes a step without a handoff")
}

// Backfill files a task with its review as one work, prints the plan first, and leaves alone a task of a work.
func TestWorkBackfill(t *testing.T) {
	crewFile := testCrew(t, workCrewRoles)

	for _, asked := range []string{"fix the export", "write the notes for T-1"} {
		_, _, err := zm(t, crewFile, "task", "new", "dev", "--work", "-", asked)
		require.NoError(t, err)
	}

	c, err := crew.Load(crewFile)
	require.NoError(t, err)

	rev, err := cli.TaskStore(c).Get("T-2")
	require.NoError(t, err)
	rev.Review, rev.Asked = &task.Review{Of: "T-1", Round: 1}, "review T-1"
	require.NoError(t, cli.TaskStore(c).Put(rev))

	_, _, err = zm(t, crewFile, "task", "new", "dev", "--work", "-", "a separate thing, after T-1")
	require.NoError(t, err)

	out, _, err := zm(t, crewFile, "work", "backfill")
	require.NoError(t, err)
	assert.Contains(t, out, "T-1 T-2: fix the export")
	assert.Contains(t, out, "T-3: a separate thing, after T-1  (names T-1: maybe one work)")
	assert.Contains(t, out, "2 works; --apply files them")

	_, _, err = zm(t, crewFile, "work", "backfill", "--apply")
	require.NoError(t, err)

	for id, want := range map[string]string{"T-1": "W-1", "T-2": "W-1", "T-3": "W-2"} {
		tk, err := cli.TaskStore(c).Get(id)
		require.NoError(t, err)
		assert.Equal(t, []string{want}, tk.Works, id)
	}

	all, _, err := cli.AskStore(c).Scan()
	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.Contains(t, all[0].Text, "T-3 with T-1")

	out, _, err = zm(t, crewFile, "work", "backfill")
	require.NoError(t, err)
	assert.Equal(t, "no task of no work\n", out)
}

// work new --plan files a broad work with its plan step; --step with --asked any first step.
func TestWorkNewWithItsFirstStep(t *testing.T) {
	crewFile := testCrew(t, workCrewRoles)

	out, _, err := zm(t, crewFile, "work", "new", "--title", "The tools are safe to put online", "--why", "alex asked",
		"--done-when", "every part is done", "--plan", "dev")
	require.NoError(t, err)
	assert.Equal(t, "W-1 · The tools are safe to put online\nT-1 · dev\n", out)

	c, err := crew.Load(crewFile)
	require.NoError(t, err)

	tk, err := cli.TaskStore(c).Get("T-1")
	require.NoError(t, err)
	assert.Equal(t, []string{"W-1"}, tk.Works)
	assert.Contains(t, tk.Asked, "zmina work new --parent W-1")

	_, _, err = zm(t, crewFile, "work", "new", "--title", "The letter is sent", "--why", "w", "--done-when", "d", "--step", "dev")
	require.Error(t, err, "--step needs --asked")

	out, _, err = zm(t, crewFile, "work", "new", "--title", "The letter is sent", "--why", "w", "--done-when", "d", "--step", "dev",
		"--asked", "draft the letter")
	require.NoError(t, err)
	assert.Contains(t, out, "T-2 · dev")

	_, _, err = zm(t, crewFile, "work", "new", "--title", "Another", "--why", "w", "--done-when", "d", "--step", "nobody", "--asked", "x")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "W-3 is filed, its first step is not")
}

// Something goes out for a work only on the owner's own yes to an ask about it, one yes for one thing.
func TestWorkOutNeedsTheOwnersYes(t *testing.T) {
	crewFile := testCrew(t, workCrewRoles)

	_, _, err := zm(t, crewFile, "work", "new", "--title", "The client has our answer on the dates", "--why", "the client asked",
		"--done-when", "the answer is sent")
	require.NoError(t, err)

	_, _, err = zm(t, crewFile, "todo", "add", "--work", "W-1", "--decide", "--rec", "send it", "Send the answer?")
	require.NoError(t, err)

	out := func(args ...string) error {
		_, _, err := zm(t, crewFile, append([]string{"work", "out", "W-1", "--what", "the answer on the dates", "--to", "the client"}, args...)...)

		return err
	}

	err = out("--yes", "A-1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not answered yet")

	t.Setenv("ZMINA_ROLE", "dev")
	_, _, err = zm(t, crewFile, "todo", "yes", "A-1")
	require.NoError(t, err)

	err = out("--yes", "A-1")
	require.Error(t, err, "a role's yes is not the owner's")
	assert.Contains(t, err.Error(), "not by the owner")

	t.Setenv("ZMINA_ROLE", "")
	_, _, err = zm(t, crewFile, "todo", "add", "--work", "W-1", "--decide", "--rec", "send it", "Send the answer now?")
	require.NoError(t, err)
	_, _, err = zm(t, crewFile, "todo", "yes", "A-2")
	require.NoError(t, err)

	require.NoError(t, out("--yes", "A-2"))

	err = out("--yes", "A-2")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "one yes, one thing out")

	text, _, err := zm(t, crewFile, "work", "show", "W-1")
	require.NoError(t, err)
	assert.Contains(t, text, "the answer on the dates to the client (yes: A-2)")
}
