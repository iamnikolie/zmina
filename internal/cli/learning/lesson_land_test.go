package learning_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/learning"
	"github.com/iamnikolie/zmina/internal/cli/ops/itemview"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// landSeat: LS-1 is an edit the checker passes and finds widening nothing (widens says so unless widen), LS-2 written.
func landSeat(t *testing.T, widen bool) {
	t.Helper()

	was := (*learning.LessonSeat)
	t.Cleanup(func() { *learning.LessonSeat = was })

	*learning.LessonSeat = func(string) lesson.Seat {
		return func(_ context.Context, _, _, schema string, _ float64) ([]byte, error) {
			var structured any = lesson.Plan{Items: []lesson.Item{
				{ID: "LS-1", Verdict: "every", File: "CLAUDE.md", New: "- Say which file a result is in.", Reason: "all"},
				{ID: "LS-2", Verdict: "written", Reason: "said in CLAUDE.md"},
			}}
			if schema == lesson.CheckSchema {
				structured = map[string]any{"checks": []map[string]any{{"id": "LS-1", "ok": true, "widens": widen, "reason": "fine"}}}
			}

			raw, _ := json.Marshal(structured)

			return json.Marshal(map[string]any{"subtype": "success", "total_cost_usd": 0.2,
				"structured_output": json.RawMessage(raw)})
		}
	}
}

// lessons.merge: auto: what needs nothing of the owner lands on main with no MR, the roles' checkout catches up, and
// the owner gets one look with the revert command; his revert takes it back, and the rule is not filed again.
func TestLessonsAutoMergeEndToEnd(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	origin, checkout := lessonsRepo(t)
	withTop(t, file, "agents: "+filepath.Join(checkout, "agents")+"\nlessons:\n  merge: auto\n")
	t.Setenv("ZMINA_ROLE", "dev")

	for _, rule := range []string{"Say which file a result is in", "Reply short"} {
		_, _, err := zm(t, file, "lesson", "add", rule, "--why", "the owner asked", "--applies", "every")
		require.NoError(t, err)
	}

	landSeat(t, false)

	out, _, err := zm(t, file, "lesson", "triage")
	require.NoError(t, err)
	assert.Contains(t, out, "LS-1 -> CLAUDE.md")

	assert.Contains(t, testgit.Run(t, origin, "show", "main:CLAUDE.md"), "Say which file a result is in", "landed on main")
	assert.Empty(t, testgit.Run(t, origin, "for-each-ref", "refs/heads/lessons/"), "no MR branch")
	assert.Contains(t, testgit.Run(t, checkout, "show", "HEAD:CLAUDE.md"), "Say which file a result is in", "caught up")

	out, _, err = zm(t, file, "lesson", "ls", "--all")
	require.NoError(t, err)
	assert.Contains(t, out, "LS-1   merged")
	assert.Contains(t, out, "LS-2   dropped")

	var landed asks.Ask

	require.NoError(t, (over(&cli.App{CrewFile: file})).ReadState(func(s *shift.Shift) error {
		l, err := itemview.LessonStore(s.Crew).Get("LS-1")
		require.NoError(t, err)
		assert.Equal(t, testgit.Run(t, origin, "rev-parse", "main"), l.Commit)

		all, _, err := cli.AskStore(s.Crew).Scan()
		require.NoError(t, err)

		for _, a := range all {
			assert.NotEqual(t, "Lessons MR to review", a.Title, "no MR, no MR todo")

			if a.Title == lesson.LandedTitle {
				landed = a
			}
		}

		st, _ := lesson.LoadState(itemview.LessonDir(s.Crew))
		assert.Nil(t, st.Open)

		return nil
	}))
	require.NotEmpty(t, landed.ID, "the owner's look")
	assert.Equal(t, asks.Look, landed.Class)
	assert.Contains(t, landed.Text, "LS-1 -> CLAUDE.md: Say which file a result is in")
	assert.Contains(t, landed.Text, "Revert: zmina lesson revert LS-1")

	// The same mistake filed again while the rule is on probation: it did not hold, and the owner gets both texts.
	_, errOut, err := zm(t, file, "lesson", "add", "Say which file a result is in", "--why", "it happened again", "--task", "T-1")
	require.NoError(t, err)
	assert.Contains(t, errOut, "you filed this rule already (merged)")

	todo, _, err := zm(t, file, "todo", "ls")
	require.NoError(t, err)
	assert.Contains(t, todo, "Lesson did not hold: LS-1")

	require.NoError(t, (over(&cli.App{CrewFile: file})).ReadState(func(s *shift.Shift) error {
		l, err := itemview.LessonStore(s.Crew).Get("LS-1")
		require.NoError(t, err)
		assert.True(t, l.Relapsed)

		all, _, err := cli.AskStore(s.Crew).Scan()
		require.NoError(t, err)

		for _, a := range all {
			if a.Title == "Lesson did not hold: LS-1" {
				assert.Equal(t, asks.Look, a.Class)
				assert.Contains(t, a.Text, "Merged: Say which file a result is in Why: the owner asked")
				assert.Contains(t, a.Text, "Why: it happened again (from dev, T-1")
			}
		}

		return nil
	}))

	// A role does not revert; the owner's hand does.
	_, _, err = zm(t, file, "lesson", "revert", "LS-1")
	require.ErrorContains(t, err, "the owner's")

	t.Setenv("ZMINA_ROLE", "")

	out, _, err = zm(t, file, "lesson", "revert", "LS-1")
	require.NoError(t, err)
	assert.Contains(t, out, "LS-1 reverted on main")
	assert.NotContains(t, testgit.Run(t, origin, "show", "main:CLAUDE.md"), "Say which file")
	assert.NotContains(t, testgit.Run(t, checkout, "show", "HEAD:CLAUDE.md"), "Say which file", "caught up")

	out, _, err = zm(t, file, "lesson", "ls", "--all")
	require.NoError(t, err)
	assert.Contains(t, out, "LS-1   reverted")

	// Another role learning the same rule files nothing new.
	t.Setenv("ZMINA_ROLE", "dev")

	out, errOut, err = zm(t, file, "lesson", "add", "say which file a result is in.", "--why", "again", "--from", "ops")
	require.NoError(t, err)
	assert.Equal(t, "LS-1", strings.TrimSpace(out))
	assert.Contains(t, errOut, "the owner reverted this rule")
}

// A lesson the checker finds widening goes to the draft MR as without auto; nothing lands.
func TestLessonsAutoMergeKeepsAWideningLessonForTheOwner(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	origin, checkout := lessonsRepo(t)
	withTop(t, file, "agents: "+filepath.Join(checkout, "agents")+"\nlessons:\n  merge: auto\n")
	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err := zm(t, file, "lesson", "add", "Say which file a result is in", "--why", "x", "--applies", "every")
	require.NoError(t, err)

	landSeat(t, true)

	_, _, err = zm(t, file, "lesson", "triage")
	require.NoError(t, err)

	assert.NotContains(t, testgit.Run(t, origin, "show", "main:CLAUDE.md"), "Say which file", "nothing landed")
	assert.NotEmpty(t, testgit.Run(t, origin, "for-each-ref", "refs/heads/lessons/"), "the draft MR's branch")

	todo, _, err := zm(t, file, "todo", "ls")
	require.NoError(t, err)
	assert.Contains(t, todo, "Lessons MR to review")
	assert.NotContains(t, todo, lesson.LandedTitle)
}
