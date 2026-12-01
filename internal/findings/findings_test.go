package findings

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/task"
)

func TestSplitReadsTheFLines(t *testing.T) {
	summary := "Two problems, F1 is the blocker.\n\nF1 — major — internal/a.go:12. The lock is taken twice.\n" +
		"  It deadlocks on the second call.\nF2 – minor – b.go:3. A typo in the comment."
	done := "- **F3**: c.go:40 misses the error.\n* F4) d.go:1 no test.\nF5. e.go:2 dead code\nF6 - f.go:9 wrong name\nF7: g.go:1 nit"

	got, err := Split(summary, done)
	require.NoError(t, err)
	assert.Equal(t, []string{"F1", "F2", "F3", "F4", "F5", "F6", "F7"}, IDs(got))
	assert.Equal(t, "F1 — major — internal/a.go:12. The lock is taken twice.\n  It deadlocks on the second call.", got[0].Text,
		"a finding runs to the next F line; a mention of F1 inside a sentence starts none")
	assert.Equal(t, "- **F3**: c.go:40 misses the error.", got[2].Text, "a finding ends with its part")
}

func TestSplitFailsOpen(t *testing.T) {
	var many strings.Builder
	for i := 1; i <= Max+1; i++ {
		many.WriteString("F" + string(rune('0'+i/10)) + string(rune('0'+i%10)) + " — x.go:1. y\n")
	}

	for name, parts := range map[string][]string{
		"none":      {"The change is wrong: a.go:12 takes the lock twice."},
		"twice":     {"F1 — a.go:1. x", "F1 — b.go:2. y"},
		"too many":  {many.String()},
		"no dash":   {"F1 and F2 are wrong"},
		"empty":     {""},
		"in a word": {"See RFF1 — nothing"},
	} {
		_, err := Split(parts...)
		require.ErrorIs(t, err, ErrSplit, name)
	}
}

func TestSplitCutsALongFinding(t *testing.T) {
	got, err := Split("F1 — " + strings.Repeat("é", TextMax))
	require.NoError(t, err)
	assert.LessOrEqual(t, len(got[0].Text), TextMax+len("…"))
	assert.True(t, strings.HasSuffix(got[0].Text, "…"))
}

var three = []task.Finding{{ID: "F1", Text: "a"}, {ID: "F2", Text: "b"}, {ID: "F3", Text: "c"}}

func TestVerdictsAreOneForEveryFinding(t *testing.T) {
	got, err := Verdicts([]byte(`[{"id":"f3","verdict":"Fixed","why":"guarded at head"},{"id":"F1","verdict":"confirmed"},`+
		`{"id":"F2","verdict":"cosmetic","why":"a comment's wording"}]`), three)
	require.NoError(t, err)
	assert.Equal(t, []task.FindingVerdict{{ID: "F1", Verdict: "confirmed"}, {ID: "F2", Verdict: "cosmetic", Why: "a comment's wording"},
		{ID: "F3", Verdict: "fixed", Why: "guarded at head"}}, got, "in the order of the findings, ids and verdicts cleaned")

	for raw, want := range map[string]string{
		`{"id":"F1"}`: "JSON list",
		`[{"id":"F1","verdict":"confirmed"},{"id":"F2","verdict":"confirmed"}]`:                                   "no verdict on F3",
		`[{"id":"F9","verdict":"confirmed"}]`:                                                                     "no finding",
		`[{"id":"F1","verdict":"maybe"}]`:                                                                         "one of",
		`[{"id":"F1","verdict":"unconfirmed"}]`:                                                                   "say why",
		`[{"id":"F1","verdict":"confirmed"},{"id":"F1","verdict":"confirmed"},{"id":"F2","verdict":"confirmed"}]`: "two verdicts",
	} {
		_, err := Verdicts([]byte(raw), three)
		assert.ErrorContains(t, err, want, raw)
	}
}

func TestOutcomeSendsOnlyTheConfirmed(t *testing.T) {
	sent, held, kept := Outcome(three, []task.FindingVerdict{{ID: "F1", Verdict: "unconfirmed", Why: "no log call at api/a.go:12"},
		{ID: "F2", Verdict: "confirmed"}, {ID: "F3", Verdict: "fixed", Why: "`grep -n nil api/a.go` shows the check"}})
	assert.Equal(t, []string{"F2"}, IDs(sent))
	assert.Equal(t, "unconfirmed 1, fixed 1", Counts(held))
	assert.Empty(t, kept)

	sent, held, kept = Outcome(three, nil)
	assert.Len(t, sent, 3, "what was not verified is not held back")
	assert.Empty(t, held)
	assert.Empty(t, kept)
}

// A finding the reviewer marked security, data loss or a broken build reaches the author whatever the verifier says.
func TestSplitReadsTheClassMark(t *testing.T) {
	got, err := Split("F1 — major [security] — a.go:1. token logged\nF2 — major [Data-Loss] — b.go:2. x\nF3 — minor [build] — c.go:3. y\n" +
		"F4 — minor — d.go:4. see [security] on its F line\n  more")
	require.NoError(t, err)
	assert.Equal(t, []string{"security", "data-loss", "build", "security"}, []string{got[0].Class, got[1].Class, got[2].Class, got[3].Class})

	got, err = Split("F1 — minor — d.go:4. plain\n  [security] on a later line is no mark")
	require.NoError(t, err)
	assert.Empty(t, got[0].Class)
}

func TestTheGuardsKeepAFindingFromBeingHeldBack(t *testing.T) {
	of := []task.Finding{{ID: "F1", Class: "security"}, {ID: "F2"}, {ID: "F3"}, {ID: "F4"}, {ID: "F5"}}
	sent, held, kept := Outcome(of, []task.FindingVerdict{
		{ID: "F1", Verdict: "unconfirmed", Why: "not at api/a.go:12"},
		{ID: "F2", Verdict: "fixed", Why: "handled already"},
		{ID: "F3", Verdict: "unconfirmed", Why: "no such call: `git grep -n Log api`"},
		{ID: "F4", Verdict: "cosmetic", Why: "wording"},
		{ID: "F5", Verdict: "unconfirmed", Why: "api/a.go:40 checks it"},
	})
	assert.Equal(t, []string{"F1", "F2"}, IDs(sent))
	assert.Equal(t, []task.KeptFinding{{ID: "F1", Verdict: "unconfirmed", Why: "not at api/a.go:12", Because: "security"},
		{ID: "F2", Verdict: "fixed", Why: "handled already", Because: task.KeptNoEvidence}}, kept,
		"a marked class goes whatever the verdict; an unconfirmed or fixed with no path:line or command counts as confirmed")
	assert.Equal(t, "unconfirmed 2, cosmetic 1", Counts(held), "cosmetic needs no evidence")

	for why, want := range map[string]bool{"api/a.go:40": true, "see `go test ./api`": true, "line 40": false, "a.go": false} {
		assert.Equal(t, want, Evidence(why), why)
	}
}
