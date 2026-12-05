package cmd

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/criteria"
)

const (
	cardsPass = `{"criteria":[{"n":1,"pass":true,"quote":"from the acme wiki"},{"n":2,"pass":true,"quote":"A card about"}]}`
	cardsFail = `{"criteria":[{"n":1,"pass":false,"quote":""},{"n":2,"pass":true,"quote":"A card about"}]}`
)

// cardsCrew is a crew with dev (Codex, so its checker is Claude, the one held to a spend cap and the two texts) and the owner's criteria for card, the kind set to mode by his hand ("" leaves it out).
func cardsCrew(t *testing.T, mode string) string {
	t.Helper()

	file := testCrew(t, "  dev:\n    runtime: codex\n")
	t.Setenv("CODEX_THREAD_ID", "")

	md := filepath.Join(t.TempDir(), "cards.md")
	require.NoError(t, os.WriteFile(md, []byte("# Cards\n\n- names its source\n- one idea a card\n"), 0o600))

	_, _, err := zm(t, file, "criteria", "set", "card", "--file", md)
	require.NoError(t, err)

	if mode != "" {
		_, _, err = zm(t, file, "rules", "set", "criteria:card", mode)
		require.NoError(t, err)
	}

	return file
}

// cardDraft writes a draft named name with text and gives its path.
func cardDraft(t *testing.T, name, text string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, []byte(text), 0o600))

	return path
}

// rulesPassCheck runs a pass of the rules with a fake checker that answers answer and spends nothing; it records each run.
func rulesPassCheck(t *testing.T, file, answer string, runs *[]criteria.Run) {
	t.Helper()

	var out bytes.Buffer

	fake := func(_ context.Context, r criteria.Run) (criteria.Reply, error) {
		if runs != nil {
			*runs = append(*runs, r)
		}

		return criteria.Reply{Answer: []byte(answer)}, nil
	}

	a := &app{out: &out, err: &out, crew: file, checker: fake}

	_, err := a.rulesPass(context.Background())
	require.NoError(t, err, out.String())
}

// On by the owner's hand, a draft whose check passed is accepted: the ask closes by the rule (its mark gone), the first ones go to
// the owner as samples, at once while rules.pings allows that day; his answer in words to a sample demotes the kind.
func TestCriteriaRuleOnAcceptsSamplesAndDemotes(t *testing.T) {
	file := cardsCrew(t, "on")

	_, _, err := zm(t, file, "rules", "set", "pings", "1")
	require.NoError(t, err)

	c := mustCrew(t, file)
	assert.Equal(t, 1, c.Rules.Pings())
	assert.Equal(t, crew.RuleOn, readRule(c, "criteria:card").Mode)

	draft := cardDraft(t, "acme.md", "A card about acme, from the acme wiki.\n")

	out, _, err := zm(t, file, "todo", "add", "--rule", "criteria:card", "--draft", draft, "--from", "dev")
	require.NoError(t, err)
	assert.Equal(t, "A-1\n", out)

	a := ruleAskOf(t, file, "A-1")
	require.NotNil(t, a.Rule)
	assert.Equal(t, asks.RuleOn, a.Rule.Mode)
	assert.Equal(t, draft, a.Rule.Draft)
	assert.Equal(t, criteria.Sum([]byte("A card about acme, from the acme wiki.\n")), a.Rule.DraftSum)
	assert.Equal(t, "accept it", a.Rec)

	out, _, err = zm(t, file, "criteria", "drafts")
	require.NoError(t, err)
	assert.Contains(t, out, "A-1  criteria:card  draft  "+draft)

	var runs []criteria.Run

	rulesPassCheck(t, file, cardsPass, &runs)
	require.Len(t, runs, 1)
	assert.Equal(t, criteria.Claude, runs[0].Family, "dev's draft goes to the other family")

	a = ruleAskOf(t, file, "A-1")
	require.Equal(t, asks.Yes, a.State, "facts: %+v", a.Rule.Facts)
	assert.Equal(t, "rule criteria:card v1", a.ClosedBy)
	assert.Equal(t, 1, a.Rule.Check)

	sample := ruleAskOf(t, file, "A-2")
	assert.Equal(t, asks.Decision, sample.Kind)
	assert.True(t, sample.Rule.Sampled())
	assert.Equal(t, "A-1", sample.Rule.Of)
	assert.Equal(t, asks.Decide, sample.Class, "within rules.pings: at once")
	assert.Equal(t, "fine", sample.Rec)
	assert.Contains(t, sample.Text, "A card about acme, from the acme wiki.")
	assert.Contains(t, sample.Text, "«from the acme wiki»")
	assert.Contains(t, loopEvents(t, file), "rule-taken")

	out, _, err = zm(t, file, "criteria", "drafts", "--all")
	require.NoError(t, err)
	assert.Contains(t, out, "A-1  criteria:card  accepted by rule criteria:card v1  "+draft)

	out, _, err = zm(t, file, "criteria", "checks", "card")
	require.NoError(t, err)
	assert.Contains(t, out, "pass, 2 of 2 met")
	assert.Contains(t, out, "· A-1")

	// The second sample of the day is past rules.pings: a look.
	second := cardDraft(t, "beta.md", "A card about beta, from the acme wiki.\n")

	_, _, err = zm(t, file, "todo", "add", "--rule", "criteria:card", "--draft", second, "--from", "dev")
	require.NoError(t, err)

	rulesPassCheck(t, file, cardsPass, nil)
	assert.Equal(t, asks.Yes, ruleAskOf(t, file, "A-3").State)
	assert.Equal(t, asks.Look, ruleAskOf(t, file, "A-4").Class)

	// His answer in words to a sample demotes the kind.
	_, _, err = zm(t, file, "todo", "answer", "A-4", "this card has two ideas")
	require.NoError(t, err)
	assert.Equal(t, asks.RuleFalseYes, ruleAskOf(t, file, "A-4").Rule.Agreed)
	assert.Contains(t, loopEvents(t, file), "rule-demoted")

	r := readRule(mustCrew(t, file), "criteria:card")
	assert.Equal(t, crew.RuleShadow, r.Mode)
	assert.Contains(t, r.Why, "A-4")

	out, _, err = zm(t, file, "criteria", "drafts", second)
	require.NoError(t, err)
	assert.Contains(t, out, "not accepted (the owner on A-4)")

	// His yes to a sample leaves the kind as it is.
	_, _, err = zm(t, file, "todo", "yes", "A-2")
	require.NoError(t, err)

	_, _, err = zm(t, file, "rules", "resume", "criteria:card")
	require.NoError(t, err)
	assert.Equal(t, crew.RuleOn, readRule(mustCrew(t, file), "criteria:card").Mode)
}

// The first ten accepted since the kind's start or its last resume are samples, then one of each five, drawn as they come: the
// count alone tells no role which draft goes to the owner.
func TestCriteriaRuleSamples(t *testing.T) {
	// The draw picks the given place in each five (1 to 5); the samples follow it, one a five.
	for _, at := range []int{1, 3, 5} {
		var got []int

		samples := 0

		for n := 1; n <= 25; n++ {
			place := (n-sampleFirst-1)%sampleEvery + 1
			draw := func(k int) int {
				assert.Equal(t, sampleEvery-place+1, k, "n %d: one chance in the drafts left in its five", n)

				if place == at {
					return 0
				}

				return 1 % k
			}

			if sampled(n, sampleTaken(n, samples), draw) {
				got = append(got, n)
				samples++
			}
		}

		want := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
		for first := sampleFirst + 1; first <= 25; first += sampleEvery {
			want = append(want, first+at-1)
		}

		assert.Equal(t, want, got, "drawn at place %d", at)
	}

	// The last of a five with none drawn yet is sure; a five that had its sample takes no other.
	never := func(k int) int { return k - 1 }
	assert.True(t, sampled(15, sampleTaken(15, 10), never))
	assert.False(t, sampled(15, sampleTaken(15, 11), func(int) int { return 0 }))
	assert.False(t, sampleTaken(16, 11), "a new five")
	assert.True(t, sampleTaken(16, 12))

	now := time.Now()
	item := func(kind string, k asks.Kind, sample bool, at time.Time) asks.Ask {
		return asks.Ask{Kind: k, Created: at, Rule: &asks.Rule{Kind: kind, Mode: asks.RuleOn, Of: "A-1", Sample: sample}}
	}

	items := []asks.Ask{
		item("criteria:card", asks.Decided, false, now.Add(-3*time.Hour)),
		item("criteria:card", asks.Decision, true, now.Add(-2*time.Hour)),
		item("criteria:card", asks.Decision, false, now.Add(-time.Hour)), // a shadow look on a disagreement: no accepted draft
		item("criteria:spec", asks.Decided, false, now.Add(-time.Hour)),
		item("criteria:card", asks.Decided, false, now),
	}

	n, samples := acceptedSince(items, "criteria:card", time.Time{})
	assert.Equal(t, 3, n)
	assert.Equal(t, 1, samples)

	n, samples = acceptedSince(items, "criteria:card", now.Add(-90*time.Minute))
	assert.Equal(t, 1, n, "counted again from the resume")
	assert.Zero(t, samples)

	items[1].Class = asks.Decide
	assert.Equal(t, 1, samplesAtOnce(items, now))
	assert.Equal(t, 0, samplesAtOnce(items, now.Add(25*time.Hour)), "a day later the cap starts again")
}

// A sample keeps the draft whole as the checker read it, however long (within what a checker reads), the answer said before it; a
// draft changed since the check is not shown as though it were the one checked.
func TestCriteriaRuleSampleKeepsTheWholeDraft(t *testing.T) {
	file := cardsCrew(t, "on")

	text := "A card about acme, from the acme wiki.\n" + strings.Repeat("More about acme, one idea. ", 400) + "The end of the acme card.\n"
	require.Greater(t, len(text), 10000)

	draft := cardDraft(t, "acme.md", text)

	_, _, err := zm(t, file, "todo", "add", "--rule", "criteria:card", "--draft", draft, "--from", "dev")
	require.NoError(t, err)

	rulesPassCheck(t, file, cardsPass, nil)
	require.Equal(t, asks.Yes, ruleAskOf(t, file, "A-1").State)

	sample := ruleAskOf(t, file, "A-2")
	require.True(t, sample.Rule.Sampled())
	assert.Contains(t, sample.Text, text, "the whole draft")
	assert.Less(t, strings.Index(sample.Text, "Yes: it is fine"), strings.Index(sample.Text, "The draft, whole"))

	// The file changed after the check: the sample says so and shows none of it.
	ch := criteria.Check{Kind: "card", Draft: draft, DraftSum: criteria.Sum([]byte(text))}
	require.NoError(t, os.WriteFile(draft, []byte("Another text.\n"), 0o600))

	got := sampleText(ch, asks.Ask{ID: "A-1"}, 1, "rule criteria:card v1")
	assert.Contains(t, got, "The draft changed since the check")
	assert.NotContains(t, got, "Another text.")
}

// In shadow the check runs and the verdict is kept from every view until the ask is answered, the check's outcome too; then it
// is compared with the answer. A check that failed is no yes.
func TestCriteriaRuleShadowHidesTheCheck(t *testing.T) {
	file := cardsCrew(t, "shadow")
	draft := cardDraft(t, "acme.md", "A card about acme and beta.\n")

	_, _, err := zm(t, file, "todo", "add", "--rule", "criteria:card", "--draft", draft, "--from", "dev")
	require.NoError(t, err)

	rulesPassCheck(t, file, cardsFail, nil)

	a := ruleAskOf(t, file, "A-1")
	require.True(t, a.Rule.Gathered())
	assert.True(t, a.Open())
	assert.True(t, a.RuleHidden())
	assert.Equal(t, asks.AnswerOwner, a.Rule.Answer)

	out, _, err := zm(t, file, "criteria", "checks", "card")
	require.NoError(t, err)
	assert.Contains(t, out, "outcome kept until A-1 is answered")
	assert.NotContains(t, out, "fail")

	_, _, err = zm(t, file, "todo", "yes", "A-1")
	require.NoError(t, err)
	assert.Equal(t, asks.RuleMissed, ruleAskOf(t, file, "A-1").Rule.Agreed)

	out, _, err = zm(t, file, "criteria", "checks", "card")
	require.NoError(t, err)
	assert.Contains(t, out, "fail, 1 of 2 met")

	out, _, err = zm(t, file, "rules", "report", "--kind", "criteria:card")
	require.NoError(t, err)
	assert.Contains(t, out, "criteria:card (shadow): 1 ask, 1 answered")
}

// On, a draft changed after the ask is no yes: the ask waits for its answer, its verdict shown; a second check of the same text
// after a fail is no yes either.
func TestCriteriaRuleOnTakesNothingItCannotStandBy(t *testing.T) {
	file := cardsCrew(t, "on")
	draft := cardDraft(t, "acme.md", "A card about acme, from the acme wiki.\n")

	_, _, err := zm(t, file, "todo", "add", "--rule", "criteria:card", "--draft", draft, "--from", "dev")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(draft, []byte("A card about acme, from somewhere else.\n"), 0o600))

	rulesPassCheck(t, file, cardsPass, nil)

	a := ruleAskOf(t, file, "A-1")
	assert.True(t, a.Open())
	assert.False(t, a.RuleHidden())
	assert.Equal(t, asks.AnswerOwner, a.Rule.Answer)
	assert.Contains(t, ruleWords(a), "draft")
	assert.Equal(t, 1, askCount(t, file), "no sample, no decided item")

	out, _, err := zm(t, file, "criteria", "drafts")
	require.NoError(t, err)
	assert.Contains(t, out, "A-1  criteria:card  draft · changed since")

	// The same text failed once: a pass now is no first try.
	_, _, err = zm(t, file, "todo", "add", "--rule", "criteria:card", "--draft", draft, "--from", "dev")
	require.NoError(t, err)
	rulesPassCheck(t, file, cardsFail, nil)

	_, _, err = zm(t, file, "todo", "add", "--rule", "criteria:card", "--draft", draft, "--from", "dev")
	require.NoError(t, err)
	rulesPassCheck(t, file, `{"criteria":[{"n":1,"pass":true,"quote":"from somewhere else"},{"n":2,"pass":true,"quote":"A card about"}]}`, nil)

	a = ruleAskOf(t, file, "A-3")
	assert.True(t, a.Open())
	assert.Contains(t, ruleWords(a), "first try")
}

// Criteria a role wrote by hand (a version file the owner's zmina criteria set did not write) hold no draft: no checker is paid to
// read them, the ask goes to the owner, and doctor names the kind; the owner's set of the text he means makes it his.
func TestCriteriaRuleHoldsOnlyTheOwnersCriteria(t *testing.T) {
	file := cardsCrew(t, "on")
	dir := filepath.Join(mustCrew(t, file).Layout().Criteria(), "card")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "v2.md"), []byte("# Cards\n\n- anything goes\n"), 0o444))

	draft := cardDraft(t, "acme.md", "A card about acme, from the acme wiki.\n")

	_, _, err := zm(t, file, "todo", "add", "--rule", "criteria:card", "--draft", draft, "--from", "dev")
	require.NoError(t, err)

	var runs []criteria.Run

	rulesPassCheck(t, file, cardsPass, &runs)
	assert.Empty(t, runs, "no checker reads criteria that are not the owner's")

	a := ruleAskOf(t, file, "A-1")
	assert.True(t, a.Open())
	assert.Equal(t, asks.AnswerOwner, a.Rule.Answer)
	assert.Contains(t, ruleWords(a), "criteria by")
	assert.Equal(t, 1, askCount(t, file), "no sample, no decided item")

	out, _, _ := zm(t, file, "doctor")
	assert.Contains(t, out, "criteria: card v2 was not written by zmina criteria set")

	// The owner sets that text: it is his now, and doctor is quiet about it.
	md := cardDraft(t, "cards.md", "# Cards\n\n- anything goes\n")
	_, _, err = zm(t, file, "criteria", "set", "card", "--file", md)
	require.NoError(t, err)

	out, _, _ = zm(t, file, "doctor")
	assert.NotContains(t, out, "criteria: card")
}

// A draft by a role on Claude would go to a Codex checker, which nothing holds to a spend cap or to the two texts: it is never run
// and the ask goes to the owner.
func TestCriteriaRuleNeverRunsAnUnboundedChecker(t *testing.T) {
	file := cardsCrew(t, "on")
	_, _, err := zm(t, file, "seat", "add", "writer")
	require.NoError(t, err)

	draft := cardDraft(t, "acme.md", "A card about acme, from the acme wiki.\n")

	_, _, err = zm(t, file, "todo", "add", "--rule", "criteria:card", "--draft", draft, "--from", "writer")
	require.NoError(t, err)

	var runs []criteria.Run

	rulesPassCheck(t, file, cardsPass, &runs)
	assert.Empty(t, runs, "a codex checker is never started")

	a := ruleAskOf(t, file, "A-1")
	assert.True(t, a.Open())
	assert.Equal(t, asks.AnswerOwner, a.Rule.Answer)
	assert.Contains(t, ruleWords(a), "checker bounds")
}

// A kind set off after its ask was made gathers nothing: no checker runs and no verdict is kept, while another kind stays shadow
// and a pass is started; the ask waits for the owner. A pass that listed it before does the same.
func TestCriteriaRuleOffGathersNothing(t *testing.T) {
	file := cardsCrew(t, "shadow")
	draft := cardDraft(t, "acme.md", "A card about acme, from the acme wiki.\n")

	_, _, err := zm(t, file, "todo", "add", "--rule", "criteria:card", "--draft", draft, "--from", "dev")
	require.NoError(t, err)
	require.NotNil(t, ruleAskOf(t, file, "A-1").Rule)

	for _, set := range [][]string{{"accept", "shadow"}, {"criteria:card", "off"}} {
		_, _, err = zm(t, file, append([]string{"rules", "set"}, set...)...)
		require.NoError(t, err)
	}

	assert.Empty(t, rulePending(mustCrew(t, file)), "nothing waits for its facts")

	var runs []criteria.Run

	rulesPassCheck(t, file, cardsPass, &runs)
	assert.Empty(t, runs, "no checker runs for a kind set off")

	a := ruleAskOf(t, file, "A-1")
	assert.True(t, a.Open())
	assert.False(t, a.Rule.Gathered(), "no verdict kept")

	checks, err := criteriaStoreOf(mustCrew(t, file)).Checks("card")
	require.NoError(t, err)
	assert.Empty(t, checks)

	// A pass that listed the ask before the kind was set off reads the crew file again before it gathers.
	var out bytes.Buffer

	pass := &app{out: &out, err: &out, crew: file, checker: func(_ context.Context, r criteria.Run) (criteria.Reply, error) {
		runs = append(runs, r)

		return criteria.Reply{Answer: []byte(cardsPass)}, nil
	}}

	c := mustCrew(t, file)
	line, err := pass.gatherRule(context.Background(), c, pass.ruleEnv(c), "A-1")
	require.NoError(t, err)
	assert.Empty(t, line)
	assert.Empty(t, runs)
	assert.False(t, ruleAskOf(t, file, "A-1").Rule.Gathered())
}

// Off, the ask is an ordinary one; --draft goes with --rule criteria:<kind> only, and a draft must read.
func TestCriteriaRuleOffAndRefusals(t *testing.T) {
	file := cardsCrew(t, "")
	draft := cardDraft(t, "acme.md", "A card.\n")

	_, errOut, err := zm(t, file, "todo", "add", "--rule", "criteria:card", "--draft", draft, "--from", "dev")
	require.NoError(t, err)
	assert.Contains(t, errOut, "criteria:card is off")
	assert.Nil(t, ruleAskOf(t, file, "A-1").Rule)

	_, _, err = zm(t, file, "todo", "add", "a question", "--draft", draft)
	require.ErrorContains(t, err, "--draft goes with --rule criteria:<kind>")

	_, _, err = zm(t, file, "todo", "add", "--rule", "criteria:card", "--from", "dev")
	require.ErrorContains(t, err, "--draft <path>")

	_, _, err = zm(t, file, "todo", "add", "--rule", "criteria:card", "--draft", filepath.Join(t.TempDir(), "none.md"))
	require.ErrorContains(t, err, "--draft")

	_, _, err = zm(t, file, "todo", "add", "--rule", "criteria:Card", "--draft", draft)
	require.ErrorContains(t, err, "no such kind")

	_, _, err = zm(t, file, "todo", "decided", "took it", "--reason", "fine", "--draft", draft)
	require.ErrorContains(t, err, "--draft goes with --rule criteria:<kind>")

	// pings is the owner's, as every rules: key.
	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err = zm(t, file, "rules", "set", "pings", "3")
	require.ErrorContains(t, err, "the owner's")
}

// An unreadable rules.json demotes the kinds read by meaning the crew file names too.
func TestRulesJournalUnreadDemotesMeaningKinds(t *testing.T) {
	file := cardsCrew(t, "on")

	require.NoError(t, os.WriteFile(mustCrew(t, file).Layout().RulesJournal(), []byte("{"), 0o600))

	_, ok := readRulesJournal(mustCrew(t, file)).demoted("criteria:card")
	assert.True(t, ok)
	assert.Equal(t, crew.RuleShadow, readRule(mustCrew(t, file), "criteria:card").Mode)
}

// A kind the owner sets off while its checker runs keeps no verdict: the ask is an ordinary one by the time the verdict would land.
func TestCriteriaRuleOffDuringTheCheckKeepsNoVerdict(t *testing.T) {
	file := cardsCrew(t, "shadow")
	draft := cardDraft(t, "acme.md", "A card about acme, from the acme wiki.\n")

	_, _, err := zm(t, file, "todo", "add", "--rule", "criteria:card", "--draft", draft, "--from", "dev")
	require.NoError(t, err)

	var out bytes.Buffer

	pass := &app{out: &out, err: &out, crew: file, checker: func(context.Context, criteria.Run) (criteria.Reply, error) {
		_, _, err := zm(t, file, "rules", "set", "criteria:card", "off")
		require.NoError(t, err)

		return criteria.Reply{Answer: []byte(cardsPass)}, nil
	}}

	c := mustCrew(t, file)
	_, err = pass.gatherRule(context.Background(), c, pass.ruleEnv(c), "A-1")
	require.NoError(t, err)

	a := ruleAskOf(t, file, "A-1")
	assert.True(t, a.Open())
	assert.False(t, a.Rule.Gathered(), "no verdict kept")
	assert.Contains(t, loopEvents(t, file), "criteria:card is off now")
}
