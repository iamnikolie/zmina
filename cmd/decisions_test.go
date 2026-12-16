package cmd

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/worklist"
	"github.com/iamnikolie/zmina/internal/decisions"
	"github.com/iamnikolie/zmina/internal/todolist"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/stretchr/testify/require"
)

func TestDecisionCommandsPreserveIndividualSafeguards(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	t.Setenv("CODEX_THREAD_ID", "")
	c := mustCrew(t, file)
	newWork(t, file)
	now := time.Now()
	base := asks.Ask{Kind: asks.Decision, Text: "Pick a month", Role: "hand", About: "calendar", Class: asks.Look, Work: "W-1", Options: []string{"April", "May"}, Rec: "April", Reason: "Fits the release"}
	store := cli.AskStore(c)
	one, err := store.Add(base, now)
	require.NoError(t, err)
	two, err := store.Add(base, now)
	require.NoError(t, err)
	base.Security = true
	sensitive, err := store.Add(base, now)
	require.NoError(t, err)
	run := func(args ...string) string {
		t.Helper()
		out, e, err := zm(t, file, append([]string{"decisions"}, args...)...)
		require.NoError(t, err, "%v %s", args, e)
		return out
	}
	var queue []todolist.Item
	require.NoError(t, json.Unmarshal([]byte(run("queue", "--five")), &queue))
	require.Len(t, queue, 3)
	require.Equal(t, sensitive.ID, queue[0].ID)
	require.Contains(t, run("why", one.ID), "Fits the release")
	groups := func() []decisions.Group {
		t.Helper()
		var groups []decisions.Group
		require.NoError(t, json.Unmarshal([]byte(run("groups")), &groups))
		return groups
	}
	group := groups()
	require.Len(t, group, 1)
	require.Equal(t, []string{one.ID, two.ID}, group[0].IDs)
	token := group[0].Token
	_, err = worklist.WorkStore(c).Close("W-1", work.Done, "hand", "delivered", now)
	require.NoError(t, err)
	deliveryRun(t, file, "work", "reopen", "W-1")
	_, _, err = zm(t, file, "decisions", "answer", token, "--option", "April")
	require.ErrorContains(t, err, "stale")
	group = groups()
	require.Len(t, group, 1)
	require.NotEqual(t, token, group[0].Token)
	token = group[0].Token
	t.Setenv("ZMINA_ROLE", "dev")
	_, _, err = zm(t, file, "decisions", "answer", token, "--option", "April")
	require.ErrorContains(t, err, "owner")
	_, _, err = zm(t, file, "decisions", "changes", "--mark")
	require.ErrorContains(t, err, "owner")
	t.Setenv("ZMINA_ROLE", "")
	run("changes", "--mark")
	var delta decisions.Delta
	require.NoError(t, json.Unmarshal([]byte(run("changes")), &delta))
	require.Empty(t, delta.Changes)
	two.Security = true
	require.NoError(t, store.Put(two))
	_, _, err = zm(t, file, "decisions", "answer", token, "--option", "April")
	require.ErrorContains(t, err, "stale")
	first, err := store.Get(one.ID)
	require.NoError(t, err)
	require.True(t, first.Open())
	require.NoError(t, json.Unmarshal([]byte(run("changes")), &delta))
	require.Len(t, delta.Changes, 1)
	require.Equal(t, two.ID, delta.Changes[0].ID)
	two.Security = false
	two.Updated = now.Add(time.Nanosecond)
	require.NoError(t, store.Put(two))
	group = groups()
	require.Len(t, group, 1)
	require.NotEqual(t, token, group[0].Token)
	require.JSONEq(t, `["A-1","A-2"]`, run("answer", group[0].Token, "--option", "April"))
	require.Empty(t, groups())
	for _, id := range group[0].IDs {
		q, err := store.Get(id)
		require.NoError(t, err)
		require.Equal(t, asks.Answered, q.State)
		require.Equal(t, "owner", q.ClosedBy)
		require.Equal(t, "April", q.Answer)
	}
	still, err := store.Get(sensitive.ID)
	require.NoError(t, err)
	require.True(t, still.Open())
	_, err = store.CloseBy(sensitive.ID, asks.Answered, "May", "owner", time.Now())
	require.NoError(t, err)
	require.Contains(t, run("conflicts"), "different answers")
	_, err = worklist.WorkStore(c).Close("W-1", work.Done, "hand", "delivered", time.Now())
	require.NoError(t, err)
	var counts []decisions.Intervention
	require.NoError(t, json.Unmarshal([]byte(run("interventions")), &counts))
	require.Len(t, counts, 1)
	require.Equal(t, 2, counts[0].Count)
	require.Len(t, counts[0].Answers, 3)
}

func TestDecisionCommitmentDeadlineFromRecovery(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	t.Setenv("ZMINA_ROLE", "dev")
	_, _, err := zm(t, file, "context", "followup", "add", "ship guide", "--due", "invalid")
	require.ErrorContains(t, err, "RFC3339")
	_, _, err = zm(t, file, "context", "followup", "add", "ship guide", "--due", "2023-02-01T10:00:00Z", "--source", "owner request")
	require.NoError(t, err)
	out, _, err := zm(t, file, "decisions", "commitments")
	require.NoError(t, err)
	require.Contains(t, out, "overdue")
	require.Contains(t, out, "dev")
	_, _, err = zm(t, file, "context", "followup", "resolve", "F-1")
	require.NoError(t, err)
	out, _, err = zm(t, file, "decisions", "commitments")
	require.NoError(t, err)
	require.Contains(t, out, "resolved late")
}

func TestDecisionCommitmentsKeepUndatedSeparate(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	_, _, err := zm(t, file, "context", "followup", "add", "check draft")
	require.NoError(t, err)
	out, warning, err := zm(t, file, "decisions", "commitments")
	require.NoError(t, err)
	require.JSONEq(t, "[]", out)
	require.Contains(t, warning, "1 undated")
	out, _, err = zm(t, file, "decisions", "commitments", "--all")
	require.NoError(t, err)
	require.Contains(t, out, "undated")
}
