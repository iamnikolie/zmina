package cmd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/plain"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
)

// plainCrew is a crew for the plain text's tests, with the cockpit's settings and the day's ledger of its own.
func plainCrew(t *testing.T) (string, *crew.Crew) {
	t.Helper()

	home := t.TempDir()
	path := filepath.Join(home, "crew.yaml")
	require.NoError(t, os.WriteFile(path, []byte("namespace: "+filepath.Join(home, "ns")+"\ndir: "+
		filepath.Join(home, "work")+"\nowner_lang: ru\nroles:\n  dispatcher:\n  dev:\n"), 0o600))

	oldSettings, oldLedger := uiSettingsPath, plainLedger
	uiSettingsPath = func() string { return filepath.Join(home, "ui-settings.json") }
	plainLedger = func() plain.Ledger { return plain.Ledger{Path: filepath.Join(home, "plain-spend.json")} }

	t.Cleanup(func() { uiSettingsPath, plainLedger = oldSettings, oldLedger })

	c, err := crew.Load(path)
	require.NoError(t, err)

	return path, c
}

// fakePlainSeat answers by the kind of record the prompt is about; bad answers each kind once with jargon first.
func fakePlainSeat(t *testing.T, prompts *[]string, bad bool) {
	t.Helper()

	old := plainSeat
	refused := map[string]bool{}

	plainSeat = func(string) lesson.Seat {
		return func(_ context.Context, _, prompt, schema string, budget float64) ([]byte, error) {
			*prompts = append(*prompts, prompt)
			assert.InDelta(t, plainBudget, budget, 1e-9)

			var out any

			switch {
			case strings.Contains(schema, `"gets"`):
				gets := "Старые ветки убираются сами"
				if bad && !refused["work"] {
					refused["work"], gets = true, "Ветки убираются в T-12"
				}

				out = map[string]any{"gets": gets, "unclear": "",
					"checks": []map[string]string{{"ears": "When a work closes, zmina shall remove its branches.", "how": "a test", "plain": "Закрыл работу — веток нет"}}}
			case strings.Contains(schema, `"question"`):
				out = map[string]any{"question": "Сливать сейчас?", "options": []string{"да"}, "rec": ""}
			case strings.Contains(schema, `"did"`):
				out = map[string]any{"did": "Готово", "met": []int{0, 7}}
			default:
				out = map[string]any{"now": "Пишет уборку веток"}
			}

			raw, _ := json.Marshal(map[string]any{"total_cost_usd": 0.01, "structured_output": out})

			return raw, nil
		}
	}

	t.Cleanup(func() { plainSeat = old })
}

func TestTheOwnersTextIsMadeOnceForEachVersionOfARecord(t *testing.T) {
	path, c := plainCrew(t)

	_, _, err := zm(t, path, "work", "new", "--title", "Old branches go away", "--why", "the owner asked",
		"--done-when", "a closed work leaves no branch")
	require.NoError(t, err)

	var prompts []string
	fakePlainSeat(t, &prompts, true)

	out, _, err := zm(t, path, "plain", "index", "--dry-run")
	require.NoError(t, err)
	assert.Contains(t, out, "work W-1")
	assert.Empty(t, prompts, "a dry run runs no model")

	out, _, err = zm(t, path, "plain", "index")
	require.NoError(t, err)
	assert.Contains(t, out, "work W-1: made")

	e, ok := plainStore(c).Get(plain.Work, "W-1")
	require.True(t, ok)
	assert.Equal(t, "Старые ветки убираются сами", e.Gets, "the answer with an id was refused and asked again")
	assert.Equal(t, "ru", e.Lang, "the crew's owner_lang")
	require.Len(t, e.Checks, 1)
	assert.Contains(t, e.Checks[0].EARS, "shall")
	require.GreaterOrEqual(t, len(prompts), 2)
	assert.Contains(t, prompts[1], "Your last answer was refused: gets: it names an id (T-12)")
	assert.Contains(t, prompts[0], `"ru"`)
	assert.Contains(t, prompts[0], "are teams, not servers")
	assert.NotContains(t, prompts[0], "%!", "the head is filled")

	n := len(prompts)
	out, _, err = zm(t, path, "plain", "index")
	require.NoError(t, err)
	assert.Contains(t, out, "nothing to say")
	assert.Len(t, prompts, n, "made once")

	_, _, err = zm(t, path, "work", "set", "W-1", "--done-when", "every branch has a work")
	require.NoError(t, err)

	out, _, err = zm(t, path, "plain", "index")
	require.NoError(t, err)
	assert.Contains(t, out, "work W-1: made", "the record changed: made again")

	require.NoError(t, writeUISettings(uiSettings{Lang: "en"}))
	out, _, err = zm(t, path, "plain", "index", "--dry-run")
	require.NoError(t, err)
	assert.Contains(t, out, "work W-1", "another language: made again")
	assert.Contains(t, out, "to make in en")

	out, _, err = zm(t, path, "plain", "index", "--dry-run", "W-9")
	require.NoError(t, err)
	assert.Contains(t, out, "nothing to say", "only the records named")

	show, _, err := zm(t, path, "plain", "show", "w-1")
	require.NoError(t, err)
	assert.Contains(t, show, `"gets"`)
}

func TestThePlainTextStopsAtTheDaysCap(t *testing.T) {
	path, _ := plainCrew(t)

	for _, title := range []string{"One", "Two", "Three"} {
		_, _, err := zm(t, path, "work", "new", "--title", title, "--why", "asked", "--done-when", "it is there")
		require.NoError(t, err)
	}

	limit := 0.015
	require.NoError(t, writeUISettings(uiSettings{PlainCap: &limit}))

	var prompts []string
	fakePlainSeat(t, &prompts, false)

	out, _, err := zm(t, path, "plain", "index")
	require.NoError(t, err)
	assert.Contains(t, out, "the day's cap is reached")
	assert.Len(t, prompts, 2, "two calls of a cent each reach a cap of a cent and a half")
}

func TestAClosedStepKeepsOnlyTheChecksItsWorkHas(t *testing.T) {
	j := plainJob{kind: plain.Step, id: "T-1", closed: true, checks: 1, prompt: "p", schema: plainStepDidSchema}

	var prompts []string
	fakePlainSeat(t, &prompts, false)

	e, cost, err := plainMake("", j)
	require.NoError(t, err)
	assert.True(t, e.OK())
	assert.Equal(t, "Готово", e.Did)
	assert.Equal(t, []int{0}, e.Met, "a line the work does not have is dropped")
	assert.Empty(t, e.Now)
	assert.InDelta(t, 0.01, cost, 1e-9)
}

// A work's page gathers the done-check lines its closed steps showed met, and the addresses they handed over, once each.
func TestTheWorkPageGathersWhatTheStepsMetAndHandedOver(t *testing.T) {
	w := &plain.Entry{Kind: plain.Work, ID: "W-1", Print: "v1", Checks: []plain.Check{{EARS: "a"}, {EARS: "b"}, {EARS: "c"}}}
	p := board.WorkPage{Met: []int{}, Links: []string{},
		Work: work.Work{ID: w.ID}, Plain: w,
		Steps: []board.WorkStep{
			{Keys: []string{"artifacts"}, Handoff: map[string]string{"artifacts": "MR https://gitlab.com/x/y/-/merge_requests/7, then (https://example.org/page)."},
				State: task.Done, Plain: &plain.Entry{WorkID: w.ID, Checklist: w.CheckRevision(), Met: []int{2, 9}}},
			{Keys: []string{"summary", "artifacts"}, Handoff: map[string]string{"summary": "see https://gitlab.com/x/y/-/merge_requests/7.", "artifacts": "none"},
				State: task.Done, Plain: &plain.Entry{WorkID: w.ID, Checklist: w.CheckRevision(), Met: []int{0, 2}}},
			{State: task.Done, Plain: &plain.Entry{Met: []int{1}}},
			{State: task.Done, Plain: &plain.Entry{WorkID: "W-2", Checklist: w.CheckRevision(), Met: []int{1}}},
			{State: task.Done, Plain: &plain.Entry{WorkID: w.ID, Checklist: "old", Met: []int{1}}},
		}}

	p.MetAndLinks()

	assert.Equal(t, []int{0, 2}, p.Met, "a line the work does not have is left out; each once")
	assert.Equal(t, []string{"https://gitlab.com/x/y/-/merge_requests/7", "https://example.org/page"}, p.Links)
}
