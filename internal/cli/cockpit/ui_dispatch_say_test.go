package cockpit

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/iamnikolie/zmina/internal/cli"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/plain"
	"github.com/iamnikolie/zmina/internal/usage"
)

// saySpace is a crew with dispatch rules, the cockpit's settings and the day's ledger of its own, and what a look at its
// dispatcher needs.
type saySpace struct {
	path  string
	crews []usage.Crew
}

func newSaySpace(t *testing.T) *saySpace {
	t.Helper()

	home := t.TempDir()
	t.Setenv("HOME", home)

	oldSettings, oldLedger := cli.UISettingsPath, plainLedger
	cli.UISettingsPath = func() string { return filepath.Join(home, "ui-settings.json") }
	plainLedger = func() plain.Ledger { return plain.Ledger{Path: filepath.Join(home, "plain-spend.json")} }

	t.Cleanup(func() { cli.UISettingsPath, plainLedger = oldSettings, oldLedger })

	sp := &saySpace{path: filepath.Join(home, "crew.yaml")}
	sp.crews = []usage.Crew{{Key: "default", Path: sp.path}}
	sp.write(t, "Work that fits no seat goes to the owner's list.")

	return sp
}

// write is the crew file with one note, which is how a test makes a new version of it.
func (sp *saySpace) write(t *testing.T, note string) {
	t.Helper()

	dir := filepath.Dir(sp.path)
	require.NoError(t, os.WriteFile(sp.path, []byte(`namespace: `+filepath.Join(dir, "ns")+`
dir: `+filepath.Join(dir, "work")+`
roles:
  dispatcher: {runtime: pass}
  dev:
  designer:
routes:
  - kind: {design: designer}
  - pool: {seats: [dev], by: limits}
dispatch:
  orders:
    - id: nudge
      when: {notice: idle-holding}
      do: {tell: "go on with {task}"}
      why: owner, 1 Dec
  notes: ["`+note+`"]
`), 0o600))
}

func (sp *saySpace) look(t *testing.T, y *dispatchSayer) uiDispatch {
	t.Helper()

	out := uiDispatchAll(sp.crews, time.Now(), y)
	require.Len(t, out, 1)
	require.Empty(t, out[0].Err)

	return out[0]
}

func (sp *saySpace) crew(t *testing.T) *crew.Crew {
	t.Helper()

	c, err := crew.Load(sp.path)
	require.NoError(t, err)

	return c
}

// sayHow is how a fake model says a text: the words of each side of its arrow behind a mark.
func sayHow(s string) string {
	parts := strings.Split(s, dispatchArrow)
	for i := range parts {
		parts[i] = "по-русски: " + parts[i]
	}

	return strings.Join(parts, dispatchArrow)
}

// fakeSaySeat replaces the plain text's model with one that says every text sayHow; reply may change what it answers
// (the call's number, from 1, and the texts it was given). It counts its calls and keeps the prompts.
type fakeSay struct {
	mu      sync.Mutex
	prompts []string
	reply   func(call int, texts []string) ([]string, error)
	// raw, when it answers a call with bytes, is the model's whole output for it.
	raw func(call int) []byte
}

func (f *fakeSay) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return len(f.prompts)
}

func fakeSaySeat(t *testing.T) *fakeSay {
	t.Helper()

	f := &fakeSay{}
	old := plainSeat

	plainSeat = func(string) lesson.Seat {
		return func(_ context.Context, _, prompt, schema string, budget float64) ([]byte, error) {
			assert.InDelta(t, plainBudget, budget, 1e-9)
			assert.Contains(t, schema, `"texts"`)

			f.mu.Lock()
			f.prompts = append(f.prompts, prompt)
			n := len(f.prompts)
			f.mu.Unlock()

			_, list, _ := strings.Cut(prompt, "The texts:\n")
			list, _, _ = strings.Cut(list, "\n")

			var texts []string
			require.NoError(t, json.Unmarshal([]byte(list), &texts))

			out := make([]string, len(texts))
			for i, s := range texts {
				out[i] = sayHow(s)
			}

			if f.reply != nil {
				var err error
				if out, err = f.reply(n, texts); err != nil {
					return nil, err
				}
			}

			if f.raw != nil {
				if b := f.raw(n); b != nil {
					return b, nil
				}
			}

			raw, _ := json.Marshal(map[string]any{"total_cost_usd": 0.01, "structured_output": map[string]any{"texts": out}})

			return raw, nil
		}
	}

	t.Cleanup(func() { plainSeat = old })

	return f
}

// The dispatcher's rule texts are said in the owner's language once for each version of the crew file and each language:
// found again at the next look, made again when the file changes or the language does, and the English kept beside each.
func TestTheDispatchRulesAreSaidOnceForEachVersionOfTheCrewFileAndLanguage(t *testing.T) {
	sp := newSaySpace(t)
	require.NoError(t, writeUISettings(uiSettings{Lang: "ru"}))

	seat := fakeSaySeat(t)
	y := &dispatchSayer{}

	d := sp.look(t, y)
	assert.Equal(t, "notice idle-holding → tell the role", d.Orders[0].Says, "the first look finds none: English")
	assert.Empty(t, d.Orders[0].Said)
	assert.Empty(t, d.Lang)

	y.wg.Wait()
	require.Equal(t, 1, seat.calls())
	assert.InDelta(t, 0.01, plainLedger().Spent(time.Now().Format("2006-01-02")), 1e-9, "counted in the plain text's day")

	d = sp.look(t, y)
	assert.Equal(t, "ru", d.Lang)
	assert.Equal(t, "по-русски: notice idle-holding → по-русски: tell the role", d.Orders[0].Says, "the arrow stays")
	assert.Equal(t, "notice idle-holding → tell the role", d.Orders[0].Said)
	assert.Equal(t, "nudge", d.Orders[0].ID, "the chip is the order's own id")
	assert.Equal(t, "по-русски: owner, 1 Dec", d.Orders[0].Why)
	assert.Equal(t, "owner, 1 Dec", d.Orders[0].WhySaid)
	assert.Equal(t, []string{"по-русски: Work that fits no seat goes to the owner's list."}, d.Notes)
	assert.Equal(t, []string{"Work that fits no seat goes to the owner's list."}, d.NotesSaid)
	require.Len(t, d.Routes, 2)
	assert.Equal(t, "по-русски: design work", d.Routes[0].What)
	assert.Equal(t, "design work", d.Routes[0].WhatSaid)
	assert.Equal(t, []string{"designer"}, d.Routes[0].Roles, "seats are names, not said")

	raw, err := json.Marshal(d)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"said":"notice idle-holding → tell the role"`)
	assert.Contains(t, string(raw), `"what_said":"design work"`)
	assert.Contains(t, string(raw), `"lang":"ru"`)

	sp.look(t, y)
	y.wg.Wait()
	assert.Equal(t, 1, seat.calls(), "a version of the file is said once, not on each look")

	sp.write(t, "Ask the owner about money first.")

	d = sp.look(t, y)
	assert.Equal(t, "notice idle-holding → tell the role", d.Orders[0].Says, "the file changed: English until it is said again")

	y.wg.Wait()
	require.Equal(t, 2, seat.calls())

	d = sp.look(t, y)
	assert.Equal(t, []string{"по-русски: Ask the owner about money first."}, d.Notes)

	require.NoError(t, writeUISettings(uiSettings{Lang: "de"}))

	d = sp.look(t, y)
	assert.Empty(t, d.Lang, "another language: none yet")

	y.wg.Wait()
	require.Equal(t, 3, seat.calls())
	assert.Equal(t, "de", sp.look(t, y).Lang)

	require.NoError(t, writeUISettings(uiSettings{Lang: "ru"}))
	assert.Equal(t, "ru", sp.look(t, y).Lang, "the first language is kept for this version")
	y.wg.Wait()
	assert.Equal(t, 3, seat.calls())

	c := sp.crew(t)
	english := dispatchOf("default", c, time.Now())
	texts := dispatchTexts(&english)

	for _, l := range []string{"ru", "de"} {
		r, ok := plainStore(c).GetRules(l)
		require.True(t, ok, l)
		assert.Equal(t, dispatchSayPrint(l, c.Sum(), texts), r.Print, "kept with the version of the file, the language and the texts")
	}
}

// The crew's owner_lang is the language when the cockpit chose none.
func TestTheDispatchRulesAreSaidInTheCrewsOwnerLangWhenTheCockpitChoseNone(t *testing.T) {
	sp := newSaySpace(t)
	raw, err := os.ReadFile(sp.path)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(sp.path, append(raw, []byte("owner_lang: ru\n")...), 0o600))

	seat := fakeSaySeat(t)
	y := &dispatchSayer{}

	sp.look(t, y)
	y.wg.Wait()
	require.Equal(t, 1, seat.calls())
	assert.Contains(t, seat.prompts[0], `"ru"`)
	assert.Equal(t, "ru", sp.look(t, y).Lang)
}

// A look never waits on the model: it answers in English while the run is going, starts none beside it, and the next
// look after it finished has the owner's language.
func TestAPendingTranslationShowsEnglishAndNeverBlocksALook(t *testing.T) {
	sp := newSaySpace(t)
	require.NoError(t, writeUISettings(uiSettings{Lang: "ru"}))

	seat := fakeSaySeat(t)
	started, release := make(chan struct{}), make(chan struct{})
	seat.reply = func(call int, texts []string) ([]string, error) {
		if call == 1 {
			close(started)
			<-release
		}

		out := make([]string, len(texts))
		for i, s := range texts {
			out[i] = sayHow(s)
		}

		return out, nil
	}

	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})

	y := &dispatchSayer{}

	look := func() uiDispatch {
		done := make(chan uiDispatch, 1)
		go func() { done <- uiDispatchAll(sp.crews, time.Now(), y)[0] }()

		select {
		case d := <-done:
			return d
		case <-time.After(5 * time.Second):
			t.Fatal("a look waited on the model")

			return uiDispatch{}
		}
	}

	d := look()
	<-started
	assert.Equal(t, "notice idle-holding → tell the role", d.Orders[0].Says)
	assert.Equal(t, "design work", look().Routes[0].What, "still going: English, and no second run")

	close(release)
	y.wg.Wait()

	assert.Equal(t, 1, seat.calls())
	assert.Equal(t, "по-русски: design work", look().Routes[0].What)
}

// No run while the language is English, the cap is 0 or the day's cap is spent: nothing is spent either.
func TestNoTranslationRunsInEnglishOrAtACapOfZeroOrPastTheDaysCap(t *testing.T) {
	sp := newSaySpace(t)
	seat := fakeSaySeat(t)
	y := &dispatchSayer{}
	ps := plainStore(sp.crew(t))

	for _, lang := range []string{"en", "en-GB", ""} {
		require.NoError(t, writeUISettings(uiSettings{Lang: lang}))

		d := sp.look(t, y)
		assert.Empty(t, d.Lang, lang)
		assert.Equal(t, "design work", d.Routes[0].What)
	}

	y.wg.Wait()
	assert.Zero(t, seat.calls(), "English: nothing to say")

	zero := 0.0
	require.NoError(t, writeUISettings(uiSettings{Lang: "ru", PlainCap: &zero}))
	assert.Empty(t, sp.look(t, y).Lang)
	y.wg.Wait()
	assert.Zero(t, seat.calls(), "a cap of 0 is none")

	_, ok := ps.GetRules("ru")
	assert.False(t, ok)

	three := 3.0
	require.NoError(t, writeUISettings(uiSettings{Lang: "ru", PlainCap: &three}))
	require.NoError(t, plainLedger().Spend(time.Now().Format("2006-01-02"), 3))
	assert.Empty(t, sp.look(t, y).Lang)
	y.wg.Wait()
	assert.Zero(t, seat.calls(), "the day's cap is spent")
	assert.InDelta(t, 3.0, plainLedger().Spent(time.Now().Format("2006-01-02")), 1e-9, "nothing more was spent")

	require.NoError(t, writeUISettings(uiSettings{Lang: "ru"}))
	sp.look(t, y)
	y.wg.Wait()
	assert.Zero(t, seat.calls(), "the default cap is the same $3, spent")

	five := 5.0
	require.NoError(t, writeUISettings(uiSettings{Lang: "ru", PlainCap: &five}))
	sp.look(t, y)
	y.wg.Wait()
	assert.Equal(t, 1, seat.calls(), "the owner raised it: the look that follows starts the run")
}

// A text that lost its arrow is refused and asked for once more; one that still has none stays English while the rest
// are said; when no text passes the version is kept as failed and not tried again until the crew file changes.
func TestATranslationWithoutItsArrowIsAskedAgainAndAFailedOneIsNotTriedAgain(t *testing.T) {
	sp := newSaySpace(t)
	require.NoError(t, writeUISettings(uiSettings{Lang: "ru"}))

	seat := fakeSaySeat(t)
	loseArrow := func(always bool) func(int, []string) ([]string, error) {
		return func(call int, texts []string) ([]string, error) {
			out := make([]string, len(texts))
			for i, s := range texts {
				out[i] = sayHow(s)
				if (always || call == 1) && strings.Contains(s, dispatchArrow) {
					out[i] = "уведомление о простое, скажи роли"
				}
			}

			return out, nil
		}
	}

	seat.reply = loseArrow(false)
	y := &dispatchSayer{}

	sp.look(t, y)
	y.wg.Wait()
	require.Equal(t, 2, seat.calls())
	assert.Contains(t, seat.prompts[1], `Your last answer was refused: "notice idle-holding → tell the role": it has 0 of`)
	assert.NotContains(t, seat.prompts[1], "design work", "the second try is asked only for the texts still missing")
	assert.InDelta(t, 0.02, plainLedger().Spent(time.Now().Format("2006-01-02")), 1e-9, "both runs are counted")
	assert.Equal(t, "по-русски: notice idle-holding → по-русски: tell the role", sp.look(t, y).Orders[0].Says)

	sp.write(t, "Another note.")

	seat.reply = loseArrow(true)
	before := seat.calls()

	sp.look(t, y)
	y.wg.Wait()
	assert.Equal(t, before+2, seat.calls())

	d := sp.look(t, y)
	assert.Equal(t, "notice idle-holding → tell the role", d.Orders[0].Says, "the line that lost its arrow stays English")
	assert.Empty(t, d.Orders[0].Said)
	assert.Equal(t, "по-русски: design work", d.Routes[0].What, "the rest are said")

	sp.write(t, "A third note.")

	seat.reply = func(int, []string) ([]string, error) { return []string{"только один"}, nil }
	before = seat.calls()

	sp.look(t, y)
	y.wg.Wait()
	assert.Equal(t, before+2, seat.calls())

	r, ok := plainStore(sp.crew(t)).GetRules("ru")
	require.True(t, ok)
	assert.False(t, r.OK())
	assert.Contains(t, r.Failed, "1 texts, not 5")

	d = sp.look(t, y)
	assert.Empty(t, d.Lang)
	assert.Equal(t, "design work", d.Routes[0].What, "a failed version shows English whole")

	y.wg.Wait()
	assert.Equal(t, before+2, seat.calls(), "not tried again until the file changes")
}

// A run that gave no answer is kept nowhere and waits a while before it is tried again.
func TestARunWithNoAnswerIsNotKeptAndWaitsBeforeItIsTriedAgain(t *testing.T) {
	sp := newSaySpace(t)
	require.NoError(t, writeUISettings(uiSettings{Lang: "ru"}))

	seat := fakeSaySeat(t)
	seat.reply = func(int, []string) ([]string, error) { return nil, errors.New("the plan is held") }

	y := &dispatchSayer{}

	sp.look(t, y)
	y.wg.Wait()
	require.Equal(t, 1, seat.calls())

	_, ok := plainStore(sp.crew(t)).GetRules("ru")
	assert.False(t, ok)

	sp.look(t, y)
	y.wg.Wait()
	assert.Equal(t, 1, seat.calls(), "not again at once")

	y = &dispatchSayer{}
	seat.reply = nil

	sp.look(t, y)
	y.wg.Wait()
	assert.Equal(t, 2, seat.calls(), "a fresh start of the cockpit tries again")
	assert.Equal(t, "ru", sp.look(t, y).Lang)
}

// A view with no sayer is the crew file's own words.
func TestTheDispatchViewWithNoSayerStaysInTheCrewFilesWords(t *testing.T) {
	sp := newSaySpace(t)
	require.NoError(t, writeUISettings(uiSettings{Lang: "ru"}))

	seat := fakeSaySeat(t)

	d := sp.look(t, nil)
	assert.Equal(t, "notice idle-holding → tell the role", d.Orders[0].Says)
	assert.Zero(t, seat.calls())
}

// The texts that passed in the first try are kept when the second one gives too few or too many: the missing text stays
// English and the rest are said.
func TestATryThatAnswersShortKeepsWhatTheFirstOneSaid(t *testing.T) {
	sp := newSaySpace(t)
	require.NoError(t, writeUISettings(uiSettings{Lang: "ru"}))

	seat := fakeSaySeat(t)
	seat.reply = func(call int, texts []string) ([]string, error) {
		if call == 2 {
			return []string{"раз", "два", "три"}, nil
		}

		out := make([]string, len(texts))
		for i, s := range texts {
			out[i] = sayHow(s)
			if strings.Contains(s, dispatchArrow) {
				out[i] = "без стрелки"
			}
		}

		return out, nil
	}

	y := &dispatchSayer{}

	sp.look(t, y)
	y.wg.Wait()
	require.Equal(t, 2, seat.calls())

	d := sp.look(t, y)
	assert.Equal(t, "ru", d.Lang, "not failed: what passed is shown")
	assert.Equal(t, "notice idle-holding → tell the role", d.Orders[0].Says, "the line that never passed stays English")
	assert.Equal(t, "по-русски: design work", d.Routes[0].What)
	assert.Equal(t, "по-русски: owner, 1 Dec", d.Orders[0].Why)

	y.wg.Wait()
	assert.Equal(t, 2, seat.calls())
}

// A run that cost money and ended in an error is kept as failed for this version of the file, so it is not paid for again
// at every try; one that cost nothing is tried again.
func TestARunThatCostMoneyAndEndedInAnErrorIsKeptAsFailed(t *testing.T) {
	for name, raw := range map[string]string{
		"an error answer": `{"is_error":true,"subtype":"error_max_turns","total_cost_usd":0.02}`,
		"no texts":        `{"total_cost_usd":0.02,"structured_output":{"texts":"x"}}`,
		"an empty answer": `{"total_cost_usd":0.02}`,
	} {
		t.Run(name, func(t *testing.T) {
			sp := newSaySpace(t)
			require.NoError(t, writeUISettings(uiSettings{Lang: "ru"}))

			seat := fakeSaySeat(t)
			seat.raw = func(int) []byte { return []byte(raw) }

			y := &dispatchSayer{}

			sp.look(t, y)
			y.wg.Wait()
			require.Equal(t, 1, seat.calls(), "no second try of an answer that cost money and gave nothing")
			assert.InDelta(t, 0.02, plainLedger().Spent(time.Now().Format("2006-01-02")), 1e-9)

			r, ok := plainStore(sp.crew(t)).GetRules("ru")
			require.True(t, ok)
			assert.False(t, r.OK())
			assert.InDelta(t, 0.02, r.Cost, 1e-9)

			y = &dispatchSayer{}

			assert.Empty(t, sp.look(t, y).Lang)
			y.wg.Wait()
			assert.Equal(t, 1, seat.calls(), "not again, not even after the cockpit's restart, until the file changes")

			sp.write(t, "A new note.")
			sp.look(t, y)
			y.wg.Wait()
			assert.Equal(t, 2, seat.calls(), "a new version of the file is tried")
		})
	}
}

// A look whose read of the rules came before a run kept them does not start the run again: start looks once more under
// its lock.
func TestARunIsNotStartedForRulesAlreadyKept(t *testing.T) {
	sp := newSaySpace(t)
	require.NoError(t, writeUISettings(uiSettings{Lang: "ru"}))

	seat := fakeSaySeat(t)
	y := &dispatchSayer{}
	c := sp.crew(t)
	ps := plainStore(c)
	texts := []string{"design work"}
	print := dispatchSayPrint("ru", c.Sum(), texts)

	require.NoError(t, ps.PutRules(plain.Rules{Lang: "ru", Print: print, Said: map[string]string{"design work": "работа по дизайну"}}))

	y.start(ps, "", "ru", print, texts)
	y.wg.Wait()
	assert.Zero(t, seat.calls())

	require.NoError(t, ps.PutRules(plain.Rules{Lang: "ru", Print: print, Failed: "no text passed"}))

	y.start(ps, "", "ru", print, texts)
	y.wg.Wait()
	assert.Zero(t, seat.calls(), "a failed version is kept too")
}

// Some texts are worded by the code, not the crew file: when the code words one differently the version is another and it
// is said again, with the crew file as it was.
func TestARewordedTextIsSaidAgainWithTheCrewFileUnchanged(t *testing.T) {
	sp := newSaySpace(t)
	require.NoError(t, writeUISettings(uiSettings{Lang: "ru"}))

	seat := fakeSaySeat(t)
	y := &dispatchSayer{}
	c := sp.crew(t)

	d := dispatchOf("default", c, time.Now())
	y.say(c, &d)
	y.wg.Wait()
	require.Equal(t, 1, seat.calls())

	d = dispatchOf("default", c, time.Now())
	y.say(c, &d)
	y.wg.Wait()
	assert.Equal(t, 1, seat.calls(), "the same wording: kept")
	assert.Equal(t, "по-русски: design work", d.Routes[0].What)

	d = dispatchOf("default", c, time.Now())
	d.Routes[0].What = "design tasks"
	y.say(c, &d)
	y.wg.Wait()
	require.Equal(t, 2, seat.calls(), "a new wording of a text with the same crew file")

	d = dispatchOf("default", c, time.Now())
	d.Routes[0].What = "design tasks"
	y.say(c, &d)
	assert.Equal(t, "по-русски: design tasks", d.Routes[0].What)
	assert.Equal(t, "design tasks", d.Routes[0].WhatSaid)
}
