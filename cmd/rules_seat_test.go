package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ruling"
	"github.com/iamnikolie/zmina/internal/host"
	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/task"
)

// seatRuleCrew is a crew with dev on two instances, rules: {seat: {mode: shadow, max: 3}}, T-1 handed to dev and T-2 queued at it
// behind T-1 for 45 minutes, and a fresh Claude reading under its pace line and every checkpoint.
func seatRuleCrew(t *testing.T) string {
	t.Helper()

	file := testCrew(t, "  dev:\n    instances: 2\n  designer:\n")

	raw, err := os.ReadFile(file)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file, append(raw, []byte("rules: {seat: {mode: shadow, max: 3}}\n")...), 0o600))

	c := mustCrew(t, file)
	store := cli.TaskStore(c)
	now := time.Now()

	_, err = store.Add(task.Task{ID: "T-1", Role: "dev", Asked: "fix the login", State: task.Open,
		Delivery: &task.Delivery{Role: "dev", QueuedAt: now.Add(-time.Hour)}}, now.Add(-time.Hour))
	require.NoError(t, err)
	_, err = store.Add(task.Task{ID: "T-2", Role: "dev", Asked: "fix the form", State: task.Open}, now.Add(-45*time.Minute))
	require.NoError(t, err)

	week, five := now.Add(4*24*time.Hour), now.Add(3*time.Hour)
	reading, err := json.Marshal(limits.Claude{At: now, Source: limits.SourceStatusline,
		FiveHour: &limits.Window{Used: 30, Resets: &five}, SevenDay: &limits.Window{Used: 20, Resets: &week}})
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(c.Layout().Limits(), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(c.Layout().Limits(), limits.ClaudeFile), reading, 0o600))

	return file
}

// seatRulePass runs a pass of the rules on a host that says m and measures no seat.
func seatRulePass(t *testing.T, file string, m host.Memory) {
	t.Helper()

	var out bytes.Buffer

	a := &app{App: &cli.App{Out: &out, Err: &out, CrewFile: file, RuleHost: &rulework.RuleHost{
		Figures: func() host.Memory { return m },
		RSS:     func(int) (int64, bool) { return 0, false },
	}}}

	_, err := ruling.Pass(context.Background(), a.wired())
	require.NoError(t, err, out.String())
}

func seatFailedFacts(a asks.Ask) []string {
	var out []string

	for _, f := range a.Rule.Facts {
		if !f.Held {
			out = append(out, f.Name)
		}
	}

	return out
}

// The owner decides a typed seat ask today: zmina gathers the queue, the cap, the host's memory and the plan's pace itself; the
// verdict is kept from every view until he answers, then compared with his answer. Nothing is started.
func TestRuleSeatShadowOwnerAnswers(t *testing.T) {
	file := seatRuleCrew(t)

	out, _, err := zm(t, file, "todo", "add", "--rule", "seat", "--task", "T-2", "--from", "dev")
	require.NoError(t, err)
	assert.Equal(t, "A-1\n", out)

	a := ruleAskOf(t, file, "A-1")
	require.NotNil(t, a.Rule)
	assert.Equal(t, "seat", a.Rule.Kind)
	assert.Equal(t, "One more instance of dev for T-2, queued at a busy one?", a.Text)
	assert.Equal(t, "add one instance of dev", a.Rec)

	seatRulePass(t, file, host.Memory{OS: "darwin", Level: 1})

	a = ruleAskOf(t, file, "A-1")
	require.True(t, a.Rule.Gathered())
	require.Equal(t, asks.AnswerYes, a.Rule.Answer, "failed: %v", seatFailedFacts(a))
	assert.True(t, a.RuleHidden())

	got := map[string]string{}
	for _, f := range a.Rule.Facts {
		got[f.Name] = f.Got
	}

	assert.Contains(t, got["queue"], "T-2 4", "T-2 queued at dev behind T-1")
	assert.Equal(t, "2 to 3 of 3", got["cap"])
	assert.Equal(t, "0", got["held starts"])

	for _, args := range [][]string{{"todo", "ls", "--json"}, {"show", "A-1"}, {"log"}} {
		out, _, err := zm(t, file, args...)
		require.NoError(t, err)
		assert.NotContains(t, out, "seat v1: yes", "%v", args)
		assert.NotContains(t, out, "held starts", "%v", args)
	}

	_, _, err = zm(t, file, "todo", "yes", "A-1")
	require.NoError(t, err)
	assert.Equal(t, asks.RuleAgree, ruleAskOf(t, file, "A-1").Rule.Agreed)
	assert.Equal(t, 1, askCount(t, file), "an agreement puts no look to the owner")

	c := mustCrew(t, file)
	assert.Equal(t, 2, c.Roles["dev"].Instances, "the rule only judges: no instance is added")
}

// A role took it (a decided item) on a host whose seats zmina cannot measure: the rule says owner, the two disagree, and one
// look about one more dev goes to the owner.
func TestRuleSeatShadowDecidedDisagrees(t *testing.T) {
	file := seatRuleCrew(t)

	_, _, err := zm(t, file, "todo", "decided", "--rule", "seat", "--task", "T-2", "--reason", "the queue is long", "--from", "dev")
	require.NoError(t, err)

	full := 0.1
	seatRulePass(t, file, host.Memory{OS: "linux", Avail: 16 << 20, Total: 32 << 20, Full: &full})

	item := ruleAskOf(t, file, "A-1")
	require.True(t, item.Rule.Gathered())
	assert.Equal(t, asks.AnswerOwner, item.Rule.Answer)
	assert.Equal(t, []string{"memory after start", "memory per seat"}, seatFailedFacts(item), "no live seat measured")
	assert.Equal(t, asks.RuleMissed, item.Rule.Agreed)
	require.Equal(t, "A-2", item.Rule.Look)

	look := ruleAskOf(t, file, "A-2")
	assert.Equal(t, "Look: one more dev for T-2?", look.Title)
	assert.Contains(t, look.Text, "Should dev get one more instance for T-2")
	assert.Equal(t, "add one instance of dev", look.Rec)
	assert.True(t, look.RuleHidden())
}

// A seat ask is about a task whose role has instances:; another kind this build does not gather is refused.
func TestRuleSeatRefusals(t *testing.T) {
	file := seatRuleCrew(t)

	_, err := cli.TaskStore(mustCrew(t, file)).Add(task.Task{ID: "T-3", Role: "designer", Asked: "draw it", State: task.Open}, time.Now())
	require.NoError(t, err)

	_, _, err = zm(t, file, "todo", "add", "--rule", "seat", "--task", "T-3")
	assert.ErrorContains(t, err, "T-3's role designer has no instances:")

	_, _, err = zm(t, file, "todo", "add", "--rule", "priority", "--task", "T-2")
	assert.ErrorContains(t, err, "this build gathers the facts of accept, crew-sync, seat and criteria:<kind> only")
}
