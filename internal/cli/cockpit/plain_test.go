package cockpit

import (
	"context"
	"encoding/json"
	"github.com/iamnikolie/zmina/internal/cli"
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

	oldSettings, oldLedger := cli.UISettingsPath, plainLedger
	cli.UISettingsPath = func() string { return filepath.Join(home, "ui-settings.json") }
	plainLedger = func() plain.Ledger { return plain.Ledger{Path: filepath.Join(home, "plain-spend.json")} }

	t.Cleanup(func() { cli.UISettingsPath, plainLedger = oldSettings, oldLedger })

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
