package criteria

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The items are the list items at the line's start; an indented line belongs to the item above it, a heading or a
// paragraph is context, a fenced block is never an item.
func TestItems(t *testing.T) {
	text := "# Cards\n\nEvery card the librarian proposes:\n\n- names its source\n  with a link\n- one idea a card\n" +
		"  - nested: no list of ideas\n\n## Style\n\n1. plain words\n2) no ticket ids\n\n```\n- not a criterion\n```\n" +
		"+ dated\n*bold* is no item\n"

	assert.Equal(t, []string{
		"names its source with a link",
		"one idea a card - nested: no list of ideas",
		"plain words",
		"no ticket ids",
		"dated",
	}, Items([]byte(text)))

	assert.Empty(t, Items([]byte("A card names its source.\n")))
	require.ErrorContains(t, CheckItems(nil), "list no item")
	require.ErrorContains(t, CheckItems(make([]string, MaxItems+1)), "over the")
}

// An answer counts only when it answers every criterion once, by its number.
func TestJudge(t *testing.T) {
	items := []string{"names its source", "one idea a card"}
	draft := []byte("A card about acme,\nfrom the acme wiki.\n")

	results, outcome, err := Judge(items, draft, []byte(`{"criteria":[{"n":2,"pass":true,"quote":"A card about"},{"n":1,"pass":true,"quote":"acme, from the acme"}]}`))
	require.NoError(t, err)
	assert.Equal(t, Pass, outcome)
	assert.Equal(t, []Result{{N: 1, Text: "names its source", Pass: true, Quote: "acme, from the acme"},
		{N: 2, Text: "one idea a card", Pass: true, Quote: "A card about"}}, results)

	results, outcome, err = Judge(items, draft, []byte(`{"criteria":[{"n":1,"pass":false,"quote":"`+strings.Repeat("x", 300)+`"},{"n":2,"pass":true,"quote":"A card about"}]}`))
	require.NoError(t, err)
	assert.Equal(t, Fail, outcome)
	assert.Len(t, []rune(results[0].Quote), maxQuote, "a long quote is clipped")

	// A pass that shows nothing of the draft, or quotes what it does not say, is a fail.
	results, outcome, err = Judge(items, draft, []byte(`{"criteria":[{"n":1,"pass":true,"quote":""},{"n":2,"pass":true,"quote":"one idea, cited"}]}`))
	require.NoError(t, err)
	assert.Equal(t, Fail, outcome)
	assert.Equal(t, []Result{{N: 1, Text: "names its source", Why: "a pass with no quote from the draft"},
		{N: 2, Text: "one idea a card", Quote: "one idea, cited", Why: "a pass whose quote is not in the draft"}}, results)

	// A quote of a word or two is in almost any draft: it grounds nothing.
	results, outcome, err = Judge(items, draft, []byte(`{"criteria":[{"n":1,"pass":true,"quote":"acme"},{"n":2,"pass":true,"quote":"A card"}]}`))
	require.NoError(t, err)
	assert.Equal(t, Fail, outcome)
	assert.Equal(t, []Result{{N: 1, Text: "names its source", Quote: "acme", Why: "a pass whose quote is under 3 words of the draft"},
		{N: 2, Text: "one idea a card", Quote: "A card", Why: "a pass whose quote is under 3 words of the draft"}}, results)

	for name, answer := range map[string]string{
		"missing":   `{"criteria":[{"n":1,"pass":true,"quote":""}]}`,
		"twice":     `{"criteria":[{"n":1,"pass":true,"quote":""},{"n":1,"pass":true,"quote":""},{"n":2,"pass":true,"quote":""}]}`,
		"no such":   `{"criteria":[{"n":1,"pass":true,"quote":""},{"n":2,"pass":true,"quote":""},{"n":3,"pass":true,"quote":""}]}`,
		"no pass":   `{"criteria":[{"n":1,"quote":""},{"n":2,"pass":true,"quote":""}]}`,
		"not json":  `all good`,
		"empty":     `{}`,
		"zero":      `{"criteria":[{"n":0,"pass":true,"quote":""},{"n":2,"pass":true,"quote":""}]}`,
		"pass text": `{"criteria":[{"n":1,"pass":"yes","quote":""},{"n":2,"pass":true,"quote":""}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := Judge(items, draft, []byte(answer))
			assert.Error(t, err)
		})
	}
}

// checkFixture is a store with criteria v1 and a draft beside it.
func checkFixture(t *testing.T) (Store, string) {
	t.Helper()

	st := Store{Dir: filepath.Join(t.TempDir(), "criteria")}
	_, _, err := st.Set("cards", []byte("# Cards\n\n- names its source\n- one idea a card\n"))
	require.NoError(t, err)

	draft := filepath.Join(t.TempDir(), "proposal.md")
	require.NoError(t, os.WriteFile(draft, []byte("A card about acme, from the acme wiki.\n"), 0o600))

	return st, draft
}

func ask(draft string) Ask {
	return Ask{Kind: "cards", Draft: draft, By: "dev", Author: "dev", AuthorFamily: Codex, Budget: DefaultBudget,
		At: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
}

// A check runs a checker of the other family, hands it the two texts alone, and keeps its word with both sums.
func TestHoldRunsTheOtherFamilyOnTheTwoTexts(t *testing.T) {
	st, draft := checkFixture(t)

	var got Run

	run := func(_ context.Context, r Run) (Reply, error) {
		got = r

		entries, err := os.ReadDir(r.Dir)
		require.NoError(t, err)

		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}

		assert.Equal(t, []string{"criteria.md", "draft.md"}, names, "the checker's directory holds the two texts, nothing else")

		text, err := os.ReadFile(filepath.Join(r.Dir, "draft.md"))
		require.NoError(t, err)
		assert.Equal(t, "A card about acme, from the acme wiki.\n", string(text))

		return Reply{Answer: []byte(`{"criteria":[{"n":1,"pass":true,"quote":"from the acme wiki"},{"n":2,"pass":false,"quote":""}]}`), Cost: 0.03}, nil
	}

	c, err := st.Hold(context.Background(), ask(draft), run)
	require.NoError(t, err)

	assert.Equal(t, Claude, got.Family, "a Codex author's draft goes to a Claude checker")
	assert.Equal(t, "sonnet", got.Model, "at its default model")
	assert.Equal(t, Schema, got.Schema)
	assert.Equal(t, DefaultBudget, got.Budget)
	assert.Contains(t, got.Prompt, "1. names its source\n2. one idea a card\n")
	tag := "draft-" + Sum([]byte("A card about acme, from the acme wiki.\n"))[:16]
	assert.Contains(t, got.Prompt, "<"+tag+">\nA card about acme, from the acme wiki.\n\n</"+tag+">\n")
	assert.Contains(t, got.Prompt, "# Cards", "the criteria's headings go along")

	assert.Equal(t, 1, c.N)
	assert.Equal(t, Fail, c.Outcome)
	assert.Equal(t, Claude, c.Family)
	assert.Equal(t, Codex, c.AuthorFamily)
	assert.Contains(t, c.Bounds, "--max-budget-usd", "the check says what held its checker")
	assert.Equal(t, 1, c.Version)
	assert.Equal(t, Sum([]byte("# Cards\n\n- names its source\n- one idea a card\n")), c.Sum)
	assert.Equal(t, Sum([]byte("A card about acme, from the acme wiki.\n")), c.DraftSum)
	assert.InDelta(t, 0.03, c.Cost, 1e-9)
	assert.Equal(t, []Result{{N: 2, Text: "one idea a card"}}, c.Failed())

	_, err = os.Stat(got.Dir)
	require.ErrorIs(t, err, os.ErrNotExist, "the checker's directory is gone after the run")

	kept, err := st.Checks("cards")
	require.NoError(t, err)
	require.Len(t, kept, 1)
	assert.Equal(t, c, kept[0])

	info, err := os.Stat(filepath.Join(st.Dir, "cards", "checks", "1.json"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o444), info.Mode().Perm(), "a check is written once")

	vs, err := st.Versions("cards")
	require.NoError(t, err)
	assert.Len(t, vs, 1, "the checks directory is no version")

}

// A Claude author's draft would go to a Codex checker, whose CLI has no spend cap and whose sandbox reads the whole disk:
// it is never run, and its check is kept as an error, never a pass.
func TestHoldNeverRunsAnUnboundedChecker(t *testing.T) {
	st, draft := checkFixture(t)
	ran := false

	a := ask(draft)
	a.AuthorFamily = Claude

	c, err := st.Hold(context.Background(), a, func(context.Context, Run) (Reply, error) {
		ran = true

		return Reply{Answer: []byte(`{"criteria":[{"n":1,"pass":true,"quote":""},{"n":2,"pass":true,"quote":""}]}`)}, nil
	})
	require.NoError(t, err)
	assert.False(t, ran, "a codex checker is never started")
	assert.Equal(t, Error, c.Outcome)
	assert.Equal(t, Codex, c.Family)
	assert.Contains(t, c.Problem, "not run: codex exec has no spend cap")
	assert.Empty(t, c.Bounds)

	kept, err := st.Checks("cards")
	require.NoError(t, err)
	require.Len(t, kept, 1, "the refusal is kept, so the rule says why it went to the owner")

	_, err = Exec(context.Background(), Run{Family: Codex, Budget: DefaultBudget})
	require.ErrorContains(t, err, "never run", "Exec refuses it too")
}

// A run that fails or answers outside the schema is kept as an error, never a pass.
func TestHoldKeepsAFailedRunAsAnError(t *testing.T) {
	st, draft := checkFixture(t)

	c, err := st.Hold(context.Background(), ask(draft), func(context.Context, Run) (Reply, error) {
		return Reply{Cost: 0.5}, errors.New("claude: error_max_budget_usd")
	})
	require.NoError(t, err)
	assert.Equal(t, Error, c.Outcome)
	assert.Contains(t, c.Problem, "error_max_budget_usd")
	assert.InDelta(t, 0.5, c.Cost, 1e-9)

	c, err = st.Hold(context.Background(), ask(draft), func(context.Context, Run) (Reply, error) {
		return Reply{Answer: []byte(`{"criteria":[{"n":1,"pass":true,"quote":""}]}`)}, nil
	})
	require.NoError(t, err)
	assert.Equal(t, Error, c.Outcome)
	assert.Contains(t, c.Problem, "did not answer criteria 2")
	assert.Empty(t, c.Results)
}

// The sum the check keeps is compared with the files, never taken from them: a version file rewritten or a draft changed
// while the checker read them leaves an error, and one changed after the check makes it stale.
func TestHoldComparesTheSums(t *testing.T) {
	st, draft := checkFixture(t)
	pass := []byte(`{"criteria":[{"n":1,"pass":true,"quote":"from the acme wiki"},{"n":2,"pass":true,"quote":"A card about acme"}]}`)
	v1 := filepath.Join(st.Dir, "cards", "v1.md")

	c, err := st.Hold(context.Background(), ask(draft), func(context.Context, Run) (Reply, error) {
		require.NoError(t, os.Chmod(v1, 0o644))
		require.NoError(t, os.WriteFile(v1, []byte("- anything goes\n"), 0o444))

		return Reply{Answer: pass}, nil
	})
	require.NoError(t, err)
	assert.Equal(t, Error, c.Outcome)
	assert.Contains(t, c.Problem, "criteria cards v1 is no longer the text checked")

	st, draft = checkFixture(t)

	c, err = st.Hold(context.Background(), ask(draft), func(context.Context, Run) (Reply, error) {
		require.NoError(t, os.WriteFile(draft, []byte("Another card.\n"), 0o600))

		return Reply{Answer: pass}, nil
	})
	require.NoError(t, err)
	assert.Equal(t, Error, c.Outcome)
	assert.Contains(t, c.Problem, "changed since it was checked")

	st, draft = checkFixture(t)

	c, err = st.Hold(context.Background(), ask(draft), func(context.Context, Run) (Reply, error) { return Reply{Answer: pass}, nil })
	require.NoError(t, err)
	assert.Equal(t, Pass, c.Outcome)

	why, err := st.Stale(c)
	require.NoError(t, err)
	assert.Empty(t, why)

	v1 = filepath.Join(st.Dir, "cards", "v1.md")
	require.NoError(t, os.Chmod(v1, 0o644))
	require.NoError(t, os.WriteFile(v1, []byte("- anything goes\n"), 0o444))

	why, err = st.Stale(c)
	require.NoError(t, err)
	assert.Contains(t, why, "no longer the text checked")

	// The version as it now reads, and the draft gone.
	c.Sum = Sum([]byte("- anything goes\n"))
	require.NoError(t, os.Remove(draft))

	why, err = st.Stale(c)
	require.NoError(t, err)
	assert.Contains(t, why, "is gone")
}

// A check that cannot start runs nothing and keeps nothing.
func TestHoldRefusesBeforeItRuns(t *testing.T) {
	st, draft := checkFixture(t)
	ran := false
	run := func(context.Context, Run) (Reply, error) {
		ran = true

		return Reply{}, nil
	}

	empty := filepath.Join(t.TempDir(), "empty.md")
	require.NoError(t, os.WriteFile(empty, []byte(" \n"), 0o600))

	bare := Store{Dir: filepath.Join(t.TempDir(), "criteria")}
	_, _, err := bare.Set("cards", []byte("A card names its source.\n"))
	require.NoError(t, err)

	// Criteria a role wrote into the directory, with no record of the owner's set.
	notOwners := Store{Dir: filepath.Join(t.TempDir(), "criteria")}
	require.NoError(t, os.MkdirAll(filepath.Join(notOwners.Dir, "cards"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(notOwners.Dir, "cards", "v1.md"), []byte("- anything goes\n"), 0o444))

	for name, c := range map[string]struct {
		st   Store
		edit func(a *Ask)
		want string
	}{
		"no criteria":     {Store{Dir: filepath.Join(t.TempDir(), "none")}, func(*Ask) {}, "no criteria"},
		"not the owner's": {notOwners, func(*Ask) {}, "cards v1 is not the owner's: v1 was not written by zmina criteria set"},
		"no item":         {bare, func(*Ask) {}, "list no item"},
		"no draft":        {st, func(a *Ask) { a.Draft = filepath.Join(t.TempDir(), "missing.md") }, "no such file"},
		"empty draft":     {st, func(a *Ask) { a.Draft = empty }, "the draft is empty"},
		"no budget":       {st, func(a *Ask) { a.Budget = 0 }, "budget"},
		"over budget":     {st, func(a *Ask) { a.Budget = MaxBudget + 1 }, "budget"},
		"unknown family":  {st, func(a *Ask) { a.AuthorFamily = "gemini" }, "neither"},
	} {
		t.Run(name, func(t *testing.T) {
			a := ask(draft)
			c.edit(&a)

			_, err := c.st.Hold(context.Background(), a, run)
			require.ErrorContains(t, err, c.want)
			assert.False(t, ran)

			kept, err := c.st.Checks("cards")
			require.NoError(t, err)
			assert.Empty(t, kept)
		})
	}
}

// The command line holds a Claude checker to reading the two texts, to the schema, at low effort, and to its budget.
func TestCheckerArgs(t *testing.T) {
	claude := strings.Join(ClaudeArgs("sonnet", Schema, 0.5), " ")
	for _, want := range []string{"-p", "--model sonnet", "--effort low", "--max-budget-usd 0.50", "--json-schema " + Schema,
		"--restricted", "--safe-mode", "--tools Read --", "--permission-mode dontAsk", "--strict-mcp-config", "--no-session-persistence"} {
		assert.Contains(t, claude+" --", want)
	}

	why, held := Bounds(Claude, 0.5)
	assert.True(t, held)
	assert.Contains(t, why, "$0.50")

	for _, f := range []Family{Codex, "gemini"} {
		_, held := Bounds(f, 0.5)
		assert.False(t, held, f)
	}
}
