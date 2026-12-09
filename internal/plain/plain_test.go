package plain

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAnEntryIsKeptByTheVersionOfItsRecord(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	p := Print("ru", "Old branches go away", "the owner asked", "a closed work leaves no branch")

	_, ok := s.Get(Work, "W-3")
	require.False(t, ok, "nothing made yet")

	require.NoError(t, s.Put(Entry{Kind: Work, ID: "W-3", Lang: "ru", Print: p, Gets: "Старые ветки убираются сами"}))

	e, ok := s.Fresh(Work, "W-3", p)
	require.True(t, ok)
	require.Equal(t, "Старые ветки убираются сами", e.Gets)

	_, ok = s.Fresh(Work, "W-3", Print("ru", "Old branches go away", "the owner asked", "every branch has a work"))
	require.False(t, ok, "the record changed: the entry is stale")

	_, ok = s.Fresh(Work, "W-3", Print("en", "Old branches go away", "the owner asked", "a closed work leaves no branch"))
	require.False(t, ok, "another language: made again")

	require.Error(t, s.Put(Entry{Kind: Work, ID: "../x"}), "an id is never a path")
	require.Error(t, s.Put(Entry{Kind: "task", ID: "T-1"}))
}

func TestTheDaysSpendAddsUpAndStartsAgainNextDay(t *testing.T) {
	s := Ledger{Path: filepath.Join(t.TempDir(), "zmina", "plain-spend.json")}

	require.NoError(t, s.Spend("2026-12-09", 0.02))
	require.NoError(t, s.Spend("2026-12-09", 0.03))
	require.InDelta(t, 0.05, s.Spent("2026-12-09"), 1e-9)
	require.Zero(t, s.Spent("2026-12-10"))

	require.NoError(t, s.Spend("2026-12-10", 0.01))
	require.InDelta(t, 0.01, s.Spent("2026-12-10"), 1e-9)
}

func TestTheOwnersLinesCarryNoJargon(t *testing.T) {
	for _, bad := range []string{
		"Готово в T-1, ждёт ревью",
		"Слито коммитом 9b724de6",
		"Правка в cmd/ui_work.go",
		"Поправил ui_work.go",
		"Запустите `make test`",
		"Нужен флаг --vite",
		"Файлы в ~/.zmina/works/",
	} {
		require.NotEmpty(t, Lint(bad, MaxLine), bad)
	}

	for _, good := range []string{
		"Старые ветки и рабочие копии убираются сами, когда работа закрыта",
		"Готово: zmina помнит, как задача попала в main",
		"Ждёт твоего ответа до 15 декабря",
		"Version 2.4 is out",
	} {
		require.Empty(t, Lint(good, MaxLine), good)
	}

	require.NotEmpty(t, Lint("", MaxLine))
	require.NotEmpty(t, Lint(string(make([]rune, 161)), MaxLine))
}

func TestAnEntryIsLintedByItsKind(t *testing.T) {
	require.Empty(t, LintEntry(Entry{Kind: Step, Now: "Пишу страницу работы"}))
	require.NotEmpty(t, LintEntry(Entry{Kind: Step, Did: "Слито в main коммитом 9b724de6"}))
	require.NotEmpty(t, LintEntry(Entry{Kind: Work, Gets: "Ветки убираются", Checks: []Check{{EARS: "When W-3 closes, zmina shall …", Plain: "после T-5"}}}),
		"the plain line of a check is the owner's")
	require.Empty(t, LintEntry(Entry{Kind: Work, Gets: "Ветки убираются", Checks: []Check{{EARS: "When W-3 closes, zmina shall remove zmina/w-3", Plain: "Закрыл работу — веток нет"}}}),
		"the EARS line is the roles' and may name anything")
	require.NotEmpty(t, LintEntry(Entry{Kind: Ask, Question: "Сливать?", Options: []string{"да, через --force"}}))
}
