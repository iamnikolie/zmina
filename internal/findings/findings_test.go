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

func TestMinorsAreTheFindingsMarkedMinor(t *testing.T) {
	text := "Good to go.\n\nF1 — minor — api/login.go:12. The comment says form, not page.\n" +
		"F2 — major — api/login.go:40. The nil user is not checked.\n" +
		"- **F3**: [minor] `api/a.go:7-9` — A major refactor of the helper is overdue,\n  but not for this change.\n" +
		"F4 – Minor [security] – b.go:3:5. The name is logged.\n" +
		"F5 — minor — no place. Names no path:line.\n" +
		"F6 — a.go:1. Marked with no severity; the text says minor.\n" +
		"F7 — blocker — c.go:2. A minor typo that breaks the build."

	found, err := Split(text)
	require.NoError(t, err)

	assert.Equal(t, []Minor{
		{ID: "F1", Where: "api/login.go:12", Text: "The comment says form, not page."},
		{ID: "F3", Where: "api/a.go:7-9", Text: "A major refactor of the helper is overdue, but not for this change."},
		{ID: "F4", Class: "security", Where: "b.go:3:5", Text: "The name is logged."},
		{ID: "F5", Text: "no place. Names no path:line."},
	}, Minors(found), "the severity on the F line decides, not what the text says; a major or none is not taken")
}

func TestMinorLine(t *testing.T) {
	assert.Equal(t, "- T-12 a.go:12 — The lock is taken twice.", Minor{Where: "a.go:12", Text: "The lock is taken twice."}.Line("T-12"))
	assert.Equal(t, "- T-12 a.go:12 [security] — x", Minor{Where: "a.go:12", Class: "security", Text: "x"}.Line("T-12"))
	assert.Equal(t, "- T-12 — x", Minor{Text: "x"}.Line("T-12"))
	assert.Equal(t, "- T-12 a.go:12", Minor{Where: "a.go:12"}.Line("T-12"))
}

func TestMinorsOfAClippedFindingStayWithinTextMax(t *testing.T) {
	found, err := Split("F1 — minor — a.go:1. " + strings.Repeat("é", TextMax))
	require.NoError(t, err)

	got := Minors(found)
	require.Len(t, got, 1)
	assert.LessOrEqual(t, len(got[0].Text), TextMax+len("…"))
}

func TestSplitSaysWhenThereIsNoFindingApart(t *testing.T) {
	_, err := Split("fine, ship it")
	require.ErrorIs(t, err, ErrNone)
	require.ErrorIs(t, err, ErrSplit)

	_, err = Split("F1 — a.go:1. x", "F1 — b.go:2. y")
	require.ErrorIs(t, err, ErrSplit)
	assert.NotErrorIs(t, err, ErrNone, "a malformed result is not an empty one")
}

// The form the packet asks an accept's minors in is the one Minors reads.
func TestMinorFormIsWhatMinorsRead(t *testing.T) {
	line := strings.NewReplacer("<n>", "3", "<file:line>", "api/login.go:12", "<text>", "The comment lags the code.").Replace(MinorForm)

	found, err := Split("Good to go.\n" + line)
	require.NoError(t, err)
	assert.Equal(t, []Minor{{ID: "F3", Where: "api/login.go:12", Text: "The comment lags the code."}}, Minors(found))
}

func TestNamesMinorsHearsADeferral(t *testing.T) {
	for _, text := range []string{
		"1 minor deferred: comment lags the code",
		"good to go; 3 minor findings, none blocks",
		"2 Minor Deferred",
		"approved, minor deferred",
		"minors deferred",
		"minor findings deferred to later",
		"deferred 2 minors",
		"deferred minor nits",
		"Looks fine.\n\n10 minor findings.",
	} {
		assert.True(t, NamesMinors(text), text)
	}

	assert.True(t, NamesMinors("good to go", "result: 1 minor deferred"), "any part of the review")

	for _, text := range []string{
		"",
		"good to go",
		"0 minor findings",
		"no minor findings deferred",
		"without minor deferred ones",
		"minor ones deferred", // not the words zmina listens for
		"the minor version is bumped",
		"1 minority view",
	} {
		assert.False(t, NamesMinors(text), text)
	}
}
