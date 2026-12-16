package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/work"
)

// The talker answers, and zmina does what it names from the short list on the crews here, as the talker; anything else
// is refused, and the model sees the works and the talk so far but nothing it kept itself.
func TestTalkerDoesOnlyWhatItMay(t *testing.T) {
	file := testCrew(t, workCrewRoles)
	t.Setenv("ZMINA_CREW", file)

	var prompt string

	crews := cli.LocalCrews(file)
	require.NotEmpty(t, crews)
	key := crews[0].Key

	answer := map[string]any{"reply": "Filed it.", "actions": []map[string]string{
		{"op": "new", "crew": key, "title": "The invoice for November is sent", "why": "the owner asked",
			"done_when": "the client has it", "step_role": "dev", "asked": "draft the invoice"},
		{"op": "new", "crew": "nowhere", "title": "x", "why": "y", "done_when": "z"},
		{"op": "send", "crew": key},
		{"op": "drop", "crew": key},
	}}

	old := talkSeat
	talkSeat = func(string) lesson.Seat {
		return func(_ context.Context, _, p, _ string, _ float64) ([]byte, error) {
			prompt = p
			plan, _ := json.Marshal(answer)

			return json.Marshal(lesson.Answer{Plan: plan})
		}
	}

	t.Cleanup(func() { talkSeat = old })

	var ran [][]string

	oldRun := talkRun
	talkRun = func(_ context.Context, path string, args ...string) (string, error) {
		ran = append(ran, args)

		var out, errb bytes.Buffer

		root := NewRoot(&out, &errb)
		root.SetArgs(append([]string{"--crew", path}, args...))
		err := root.Execute()

		return strings.TrimSpace(out.String()), err
	}

	t.Cleanup(func() { talkRun = oldRun })

	var buf bytes.Buffer

	a := &app{App: &cli.App{Out: &buf, Err: &buf, CrewFile: file}}
	snap := board.Snapshot{
		Crews: []board.CrewView{{Key: "default", Name: "default", Roles: []board.Role{{}}}},
		Works: []board.WorkItem{{Crew: "default", Work: work.Work{ID: "W-9", Title: "An old one"}, Status: work.Status{State: work.Going, Now: "dev: x"}}},
	}

	hist := []board.TalkLineIn{}
	for range talkHistory + 3 {
		hist = append(hist, board.TalkLineIn{Who: "owner", Text: strings.Repeat("a", talkLine+50)})
	}

	out, err := a.talk(context.Background(), board.TalkIn{Text: "file the November invoice", History: hist}, snap, "en")
	require.NoError(t, err)

	assert.Equal(t, "Filed it.", out.Reply)
	assert.Equal(t, []string{"W-1 · The invoice for November is sent\nT-1 · dev"}, out.Done)
	require.Len(t, out.Failed, 3)
	assert.Contains(t, out.Failed[0], "nowhere is no crew of this machine")
	assert.Contains(t, out.Failed[1], `"send" is not something the talker does`)
	assert.Contains(t, out.Failed[2], "drop: no id")
	require.Len(t, ran, 1)

	assert.Contains(t, prompt, "- default/W-9 · going · An old one · dev: x")
	assert.Contains(t, prompt, "The owner now: file the November invoice")
	assert.Equal(t, talkHistory, strings.Count(prompt, "owner: "+strings.Repeat("a", 10)), "the last lines of the talk only")
	assert.NotContains(t, prompt, strings.Repeat("a", talkLine+1))
}
