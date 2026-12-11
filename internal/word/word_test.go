package word

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
)

// A record takes the next id and is never written over; one that does not read is named, the others still read.
func TestStoreAddScan(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "words")}

	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	w, err := s.Add(Word{Quote: "not before Monday", About: "deploy window", Role: "alex", Session: "s-1", At: at})
	require.NoError(t, err)
	assert.Equal(t, "S-1", w.ID)

	w, err = s.Add(Word{Quote: "blue", About: "colour", At: at})
	require.NoError(t, err)
	assert.Equal(t, "S-2", w.ID)

	require.NoError(t, os.WriteFile(filepath.Join(s.Dir, "S-9.json"), []byte("{"), 0o600))

	w, err = s.Add(Word{Quote: "later", About: "x", At: at})
	require.NoError(t, err)
	assert.Equal(t, "S-10", w.ID, "an id above every file, read or not")

	all, problems, err := s.Scan()
	require.NoError(t, err)
	require.Len(t, all, 3)
	assert.Equal(t, []string{"S-1", "S-2", "S-10"}, []string{all[0].ID, all[1].ID, all[2].ID})
	assert.Equal(t, "alex", all[0].Role)
	assert.Equal(t, "s-1", all[0].Session)
	require.Len(t, problems, 1)
	assert.Contains(t, problems[0], "word S-9")

	none, problems, err := Store{Dir: filepath.Join(t.TempDir(), "none")}.Scan()
	require.NoError(t, err)
	assert.Empty(t, none)
	assert.Empty(t, problems)
}

// Only the owner's own answer to his own question is his word: not one open, a lead's, a role's decided item, a typed
// or acted ask, one parked or set aside, or one zmina closed unanswered.
func TestFromAsk(t *testing.T) {
	at := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	base := asks.Ask{ID: "A-3", Kind: asks.Decision, Text: "Which region?", Rec: "us-east", About: "region", Role: "dev",
		State: asks.Yes, ClosedBy: "owner", Updated: at}

	s, ok := FromAsk(base, "acme")
	require.True(t, ok)
	assert.Equal(t, Said{Ref: "A-3", Kind: KindAnswer, About: "region", Question: "Which region?", Words: "yes: us-east",
		Role: "dev", At: at, Crew: "acme"}, s)

	ans := base
	ans.State, ans.Answer = asks.Answered, "eu-west, for the law"
	s, ok = FromAsk(ans, "acme")
	require.True(t, ok)
	assert.Equal(t, "eu-west, for the law", s.Words)

	done := base
	done.Kind, done.State = asks.Check, asks.Done
	s, ok = FromAsk(done, "acme")
	require.True(t, ok)
	assert.Equal(t, "done", s.Words)

	for name, change := range map[string]func(*asks.Ask){
		"open":    func(a *asks.Ask) { a.State = asks.Open },
		"lead's":  func(a *asks.Ask) { a.To = "lead" },
		"decided": func(a *asks.Ask) { a.Kind = asks.Decided },
		"typed":   func(a *asks.Ask) { a.Rule = &asks.Rule{} },
		"action":  func(a *asks.Ask) { a.Action = &asks.Action{} },
		"parked":  func(a *asks.Ask) { a.State = asks.Parked },
		"ignored": func(a *asks.Ask) { a.State = asks.Ignored },
		"lapsed": func(a *asks.Ask) {
			a.ClosedBy, a.Answer = "", "lapsed after 7d unanswered: the recommendation is taken"
		},
		"passed":   func(a *asks.Ask) { a.ClosedBy, a.Passed = "", at },
		"no state": func(a *asks.Ask) { a.State = "" },
	} {
		a := base
		change(&a)

		_, ok := FromAsk(a, "acme")
		assert.False(t, ok, name)
	}
}

func TestKey(t *testing.T) {
	assert.Equal(t, "ship on friday", Key("  Ship on   Friday?! "))
	assert.Equal(t, "окно деплоя", Key("Окно деплоя:"))
	assert.Empty(t, Key(" ?! "))
}

// A question repeats the owner's word by the same topic, or by nearly the same words as a question he answered: case,
// punctuation and spacing aside. Words that only look alike, a record's quote, or a short text never match; the newest
// match wins.
func TestRepeat(t *testing.T) {
	old := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	said := []Said{
		{Ref: "S-1", Kind: KindWord, About: "Deploy window", Words: "not before Monday", At: old},
		{Ref: "A-4", Kind: KindAnswer, Question: "Which region should the lab use?", Words: "us-east", At: old},
		{Ref: "A-5", Kind: KindAnswer, Question: "ok?", Words: "yes", At: old},
		{Ref: "S-2", Kind: KindWord, About: "deploy window!", Words: "Tuesday is fine now", At: old.Add(time.Hour)},
	}

	got, ok := Repeat("deploy  WINDOW", "when may we deploy", said)
	require.True(t, ok)
	assert.Equal(t, "S-2", got.Ref, "the newest word on the topic")

	got, ok = Repeat("", "which region should the lab use", said)
	require.True(t, ok)
	assert.Equal(t, "A-4", got.Ref)

	for _, q := range []struct{ about, text string }{
		{"", "which region should the office use"},
		{"region", "where do we host"},
		{"", "not before Monday"},
		{"", "OK?"},
		{"", ""},
	} {
		_, ok := Repeat(q.about, q.text, said)
		assert.False(t, ok, "%q %q", q.about, q.text)
	}
}
