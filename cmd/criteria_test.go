package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/criteria"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A role's criteria set is refused and writes nothing; the owner's hand writes a version, the same text again is no new
// one, and ls and show read them.
func TestCriteriaSetIsTheOwnersHand(t *testing.T) {
	crewFile := testCrew(t, "  dev: {}\n")
	t.Setenv("CODEX_THREAD_ID", "")

	md := filepath.Join(t.TempDir(), "cards.md")
	require.NoError(t, os.WriteFile(md, []byte("- names its source\n- one idea a card\n"), 0o600))

	dir := filepath.Join(filepath.Dir(crewFile), "criteria")

	out, _, err := zm(t, crewFile, "criteria", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "no criteria")

	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err = zm(t, crewFile, "criteria", "set", "cards", "--file", md)
	require.ErrorContains(t, err, "zmina criteria set is the owner's; a role (dev) does not run it")

	_, statErr := os.Stat(dir)
	assert.ErrorIs(t, statErr, os.ErrNotExist, "a role's set writes nothing")

	t.Setenv("ZMINA_ROLE", "")

	out, _, err = zm(t, crewFile, "criteria", "set", "cards", "--file", md)
	require.NoError(t, err)
	assert.Regexp(t, `^criteria cards v1 [0-9a-f]{12} · 37 bytes\n$`, out)

	out, _, err = zm(t, crewFile, "criteria", "set", "cards", "--file", md)
	require.NoError(t, err)
	assert.Contains(t, out, "criteria cards v1")
	assert.Contains(t, out, "unchanged")

	require.NoError(t, os.WriteFile(md, []byte("- names its source\n"), 0o600))

	out, _, err = zm(t, crewFile, "criteria", "set", "cards", "--file", md)
	require.NoError(t, err)
	assert.Contains(t, out, "criteria cards v2")

	out, _, err = zm(t, crewFile, "criteria", "ls")
	require.NoError(t, err)
	assert.Regexp(t, `^cards  v2  [0-9a-f]{12}  \S+  2 versions\n$`, out)

	out, _, err = zm(t, crewFile, "criteria", "show", "cards")
	require.NoError(t, err)
	assert.Regexp(t, `^criteria cards v2 [0-9a-f]{64} · written \S+ ago\n\n- names its source\n$`, out)

	out, _, err = zm(t, crewFile, "criteria", "show", "cards", "--version", "1")
	require.NoError(t, err)
	assert.Contains(t, out, "- one idea a card")

	_, _, err = zm(t, crewFile, "criteria", "show", "proposals")
	require.ErrorContains(t, err, "proposals has no criteria")

	_, _, err = zm(t, crewFile, "criteria", "set", "Cards", "--file", md)
	require.ErrorContains(t, err, "is no kind's name")

	_, _, err = zm(t, crewFile, "criteria", "set", "cards")
	require.ErrorContains(t, err, "--file")

	// A role reads them: only writing is the owner's.
	t.Setenv("ZMINA_ROLE", "dev")

	out, _, err = zm(t, crewFile, "criteria", "show", "cards")
	require.NoError(t, err)
	assert.Contains(t, out, "criteria cards v2")
}

// zmCheck runs one command line with a fake checker: it records each run and answers with answer, or fails with fail.
func zmCheck(t *testing.T, crewFile string, runs *[]criteria.Run, answer string, fail error, args ...string) (string, error) {
	t.Helper()

	var out, errb bytes.Buffer

	fake := func(_ context.Context, r criteria.Run) (criteria.Reply, error) {
		*runs = append(*runs, r)

		return criteria.Reply{Answer: []byte(answer), Cost: 0.02}, fail
	}

	root := newRoot(&app{App: &cli.App{Out: &out, Err: &errb, Checker: fake}})
	root.SetArgs(append([]string{"--crew", crewFile}, args...))
	err := root.Execute()

	return out.String(), err
}

// A role checks its own draft at the default model and budget, by a checker of the other family; naming another author, a
// model or a budget is the owner's; the owner names the author, or the task does. Nothing spends: the checker is a fake.
func TestCriteriaCheck(t *testing.T) {
	crewFile := testCrew(t, "  dev:\n    runtime: codex\n  writer: {}\n")
	t.Setenv("CODEX_THREAD_ID", "")

	dir := t.TempDir()
	md := filepath.Join(dir, "cards.md")
	require.NoError(t, os.WriteFile(md, []byte("# Cards\n\n- names its source\n- one idea a card\n"), 0o600))

	draft := filepath.Join(dir, "proposal.md")
	require.NoError(t, os.WriteFile(draft, []byte("A card about acme, from the acme wiki.\n"), 0o600))

	var runs []criteria.Run

	pass := `{"criteria":[{"n":1,"pass":true,"quote":"from the acme wiki"},{"n":2,"pass":true,"quote":"A card about"}]}`

	_, err := zmCheck(t, crewFile, &runs, pass, nil, "criteria", "check", "cards", draft, "--author", "dev")
	require.ErrorContains(t, err, "cards has no criteria")
	assert.Empty(t, runs)

	_, _, err = zm(t, crewFile, "criteria", "set", "cards", "--file", md)
	require.NoError(t, err)

	t.Setenv("ZMINA_ROLE", "dev")

	out, err := zmCheck(t, crewFile, &runs, pass, nil, "criteria", "check", "cards", draft)
	require.NoError(t, err)
	assert.Regexp(t, `^criteria check cards 1: pass · criteria v1 [0-9a-f]{12} · checker claude sonnet for dev \(codex\) · \$0\.02\n`, out)
	assert.Contains(t, out, "  pass  1  names its source  · \"from the acme wiki\"\n")
	require.Len(t, runs, 1)
	assert.Equal(t, criteria.Claude, runs[0].Family, "dev runs on Codex: a Claude checker")
	assert.InDelta(t, criteria.DefaultBudget, runs[0].Budget, 1e-9)

	for _, args := range [][]string{{"--model", "haiku"}, {"--budget", "2"}, {"--author", "writer"}} {
		_, err = zmCheck(t, crewFile, &runs, pass, nil, append([]string{"criteria", "check", "cards", draft}, args...)...)
		require.ErrorContains(t, err, "naming a check's author, model or budget is the owner's; a role (dev) does not run it")
	}

	require.Len(t, runs, 1, "a refused check runs nothing")

	t.Setenv("ZMINA_ROLE", "")

	_, err = zmCheck(t, crewFile, &runs, pass, nil, "criteria", "check", "cards", draft)
	require.ErrorContains(t, err, "name the draft's author")

	// The task names the author: writer runs on Claude, so its checker would be Codex, which nothing holds to a spend cap
	// or to the two texts: it is not run, and the check is kept as an error.
	tk, err := taskStoreOf(t, crewFile).Add(task.Task{Role: "writer", Asked: "write the cards"}, time.Now())
	require.NoError(t, err)

	_, err = zmCheck(t, crewFile, &runs, pass, nil, "criteria", "check", "cards", draft, "--task", tk.ID)
	require.ErrorContains(t, err, "criteria check cards 2: no answer: not run: codex exec has no spend cap")
	require.Len(t, runs, 1, "a codex checker is never started")

	out, err = zmCheck(t, crewFile, &runs, `{"criteria":[{"n":1,"pass":true,"quote":"from the acme wiki"},{"n":2,"pass":false,"quote":"two ideas"}]}`, nil,
		"criteria", "check", "cards", draft, "--author", "dev", "--model", "opus", "--json")
	require.NoError(t, err)
	require.Len(t, runs, 2)
	assert.Equal(t, criteria.Claude, runs[1].Family)
	assert.Equal(t, "opus", runs[1].Model)

	var ch criteria.Check
	require.NoError(t, json.Unmarshal([]byte(out), &ch))
	assert.Equal(t, 3, ch.N)
	assert.Equal(t, criteria.Fail, ch.Outcome)
	assert.Equal(t, "dev", ch.Author)
	assert.Equal(t, "hand", ch.By)

	// A run that fails is kept, and the command says so with its exit.
	_, err = zmCheck(t, crewFile, &runs, "", errors.New("claude: error_max_budget_usd"), "criteria", "check", "cards", draft, "--author", "dev")
	require.ErrorContains(t, err, "criteria check cards 4: no answer: claude: error_max_budget_usd")

	evs, err := (&events.Log{Path: filepath.Join(filepath.Dir(crewFile), "events.jsonl")}).Read(events.Filter{})
	require.NoError(t, err)

	var lines []string

	for _, e := range evs {
		if e.Event == "criteria-check" {
			lines = append(lines, e.Role+" "+e.Detail)
		}
	}

	require.Len(t, lines, 4)
	assert.Regexp(t, `^dev cards 1 v1 [0-9a-f]{12}: pass, 2 of 2 met, checker claude for dev$`, lines[0])
	assert.Contains(t, lines[1], ": error (not run: codex exec has no spend cap")
	assert.Contains(t, lines[2], ": fail, 1 of 2 met, checker claude for dev")
	assert.Contains(t, lines[3], ": error (claude: error_max_budget_usd)")
}
