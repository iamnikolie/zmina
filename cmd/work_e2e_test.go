package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/worklist"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func readTaskIn(t *testing.T, c *crew.Crew, id string) task.Task {
	t.Helper()

	tk, err := cli.TaskStore(c).Get(id)
	require.NoError(t, err)

	return tk
}

// Three works end to end on a trial crew, the roles played by the CLI as their sessions would: a tool release made of
// parts, a design that starts with a plan the owner trims, and an office letter that waits on an answer from outside.
func TestWorksEndToEnd(t *testing.T) {
	file := testCrew(t, "  dev:\n    boot: hi\n  designer:\n    boot: hi\n  office:\n    boot: hi\n")

	c, err := crew.Load(file)
	require.NoError(t, err)

	res := filepath.Join(t.TempDir(), "r.json")
	require.NoError(t, os.WriteFile(res, []byte(`{"summary":"s","done":"d","remaining":"nothing","open_questions":"none",`+
		`"artifacts":"the branch","next_step":"none"}`), 0o600))

	run := func(role string, args ...string) string {
		t.Helper()
		t.Setenv("ZMINA_ROLE", role)

		out, _, err := zm(t, file, args...)
		require.NoError(t, err, strings.Join(args, " "))

		return out
	}

	state := func(id string) work.State {
		t.Helper()

		w, err := worklist.WorkStore(c).Get(id)
		require.NoError(t, err)

		return w.State
	}

	beat := func(at time.Time) { workBeatRun(t, file, at) }

	// 1. A tool release made of two parts; each part's step closes with its handoff, the release step last.
	run("", "work", "new", "--title", "Version 2.4 of the tool is out", "--why", "the owner asked", "--done-when", "the release page lists 2.4")
	run("", "work", "new", "--title", "A stolen link no longer signs anyone in", "--why", "security pass", "--done-when", "an old link fails",
		"--parent", "W-1", "--step", "dev", "--asked", "fix the sign-in")
	run("", "work", "new", "--title", "The install page shows the new steps", "--why", "people get stuck", "--done-when", "the page shows them",
		"--parent", "W-1", "--step", "designer", "--asked", "draw the steps")

	run("dev", "task", "done", "T-1", "--result", res)
	beat(time.Now())
	assert.Equal(t, work.Done, state("W-2"))
	assert.Equal(t, work.Going, state("W-1"), "a part is left")

	run("designer", "task", "done", "T-2", "--result", res)
	beat(time.Now())
	assert.Equal(t, work.Done, state("W-3"))
	assert.Equal(t, work.Going, state("W-1"), "its own step, the release, is not made yet")

	run("", "task", "new", "dev", "--work", "W-1", "tag and publish 2.4")
	run("dev", "task", "done", "T-3", "--result", res)
	beat(time.Now())
	assert.Equal(t, work.Done, state("W-1"))

	// 2. A design that starts with a plan: the designer files the parts and puts the list to the owner, who drops one.
	run("", "work", "new", "--title", "The new site looks like the brand", "--why", "the owner asked", "--done-when", "the pages use the new look",
		"--plan", "designer")
	asked := readTaskIn(t, c, "T-4").Asked
	assert.Contains(t, asked, "zmina work new --parent W-4")

	run("designer", "work", "new", "--title", "The home page has the new look", "--why", "the plan", "--done-when", "it is live", "--parent", "W-4")
	run("designer", "work", "new", "--title", "The blog has the new look", "--why", "the plan", "--done-when", "it is live", "--parent", "W-4")
	list := strings.TrimSpace(run("designer", "todo", "add", "--decide", "--work", "W-4", "--option", "go with the list", "--option", "two pages", "--rec", "go with the list", "Two parts: the home page, the blog"))
	run("designer", "task", "done", "T-4", "--result", res)
	beat(time.Now())
	assert.Equal(t, work.Waiting, state("W-4"), "the owner's answer holds it")

	run("", "work", "drop", "W-6", "--note", "the blog can wait")
	run("", "todo", "yes", list)
	run("", "task", "new", "designer", "--work", "W-5", "apply the look to the home page")
	run("designer", "task", "done", "T-5", "--result", res)
	beat(time.Now())
	assert.Equal(t, work.Done, state("W-5"))
	assert.Equal(t, work.Done, state("W-4"), "a dropped part does not hold its work")

	// 3. An office letter: drafted, sent on the owner's yes, then waited on; no answer by the date brings a reminder step.
	run("", "work", "new", "--title", "The client has our answer on the dates", "--why", "the client asked", "--done-when", "he replied",
		"--step", "office", "--asked", "draft the answer")
	send := strings.TrimSpace(run("office", "todo", "add", "--decide", "--work", "W-7", "--option", "send it", "--option", "hold it", "--rec", "send it", "Send the answer on the dates?"))
	run("office", "task", "done", "T-6", "--result", res)
	run("", "todo", "yes", send)
	run("office", "work", "out", "W-7", "--what", "the answer on the dates", "--to", "the client", "--yes", send)
	run("office", "work", "wait", "W-7", "outside", "--what", "the client's reply", "--until", "2d")
	beat(time.Now())
	assert.Equal(t, work.Waiting, state("W-7"))

	beat(time.Now().Add(3 * 24 * time.Hour))

	w, err := worklist.WorkStore(c).Get("W-7")
	require.NoError(t, err)
	assert.Equal(t, 1, w.Wait.Reminders)
	assert.Len(t, w.Out, 1)

	reminder := readTaskIn(t, c, "T-7")
	assert.Equal(t, "office", reminder.Role)
	assert.Equal(t, []string{"W-7"}, reminder.Works)

	// The owner sees the works done today and the letter waiting.
	t.Setenv("ZMINA_ROLE", "")
	out, _, err := zm(t, file, "work", "ls", "--all", "--top")
	require.NoError(t, err)
	assert.Contains(t, out, "W-1  done")
	assert.Contains(t, out, "W-4  done")
	assert.Contains(t, out, "W-7  waiting")
}
