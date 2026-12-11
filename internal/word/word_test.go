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

// Only the owner's own answer to his own question is his word: closed by him at the keyboard or on the page, or through
// a plugin; closed with no closer only before closers were kept. Not one open, a lead's, one a role closed (a lead's
// answer, or his words a role recorded), one zmina closed itself, a role's decided item, a typed or acted ask, one parked
// or set aside, or one closed unanswered.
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
		"owner, entered":       func(a *asks.Ask) { a.ClosedBy = "owner, entered by dispatcher of crew default" },
		"plugin":               func(a *asks.Ask) { a.ClosedBy = "plugin pager" },
		"no closer, kept none": func(a *asks.Ask) { a.ClosedBy, a.Updated = "", closedByKept.Add(-time.Hour) },
	} {
		a := base
		change(&a)

		_, ok := FromAsk(a, "acme")
		assert.True(t, ok, name)
	}

	for name, change := range map[string]func(*asks.Ask){
		"open":           func(a *asks.Ask) { a.State = asks.Open },
		"lead's":         func(a *asks.Ask) { a.To = "lead" },
		"closed by role": func(a *asks.Ask) { a.ClosedBy = "role lead" },
		"recorded":       func(a *asks.Ask) { a.ClosedBy = "role dev, entered by dispatcher of crew default" },
		"by zmina":       func(a *asks.Ask) { a.ClosedBy = "" },
		"ownerless":      func(a *asks.Ask) { a.ClosedBy = "ownerx" },
		"decided":        func(a *asks.Ask) { a.Kind = asks.Decided },
		"typed":          func(a *asks.Ask) { a.Rule = &asks.Rule{} },
		"action":         func(a *asks.Ask) { a.Action = &asks.Action{} },
		"parked":         func(a *asks.Ask) { a.State = asks.Parked },
		"ignored":        func(a *asks.Ask) { a.State = asks.Ignored },
		"lapsed": func(a *asks.Ask) {
			a.ClosedBy, a.Answer, a.Updated = "", "lapsed after 7d unanswered: the recommendation is taken", closedByKept.Add(-time.Hour)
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

// A question repeats the owner's word only by its topic, case and punctuation aside, and only while the word is at most
// MaxAge old; the newest wins. Its words alone never refuse it: Like finds the answer to a question in nearly the same
// words, a short text never.
func TestRepeatAndLike(t *testing.T) {
	now := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	said := []Said{
		{Ref: "S-1", Kind: KindWord, About: "Deploy window", Words: "not before Monday", At: now.Add(-48 * time.Hour)},
		{Ref: "A-4", Kind: KindAnswer, Question: "Which region should the lab use?", Words: "us-east", About: "region", At: now.Add(-MaxAge - time.Hour)},
		{Ref: "A-5", Kind: KindAnswer, Question: "ok?", Words: "yes", At: now},
		{Ref: "S-2", Kind: KindWord, About: "deploy window!", Words: "Tuesday is fine now", At: now.Add(-time.Hour)},
		{Ref: "A-6", Kind: KindAnswer, Question: "Which region should the lab use", Words: "eu-west", At: now.Add(-MaxAge + time.Hour)},
	}

	got, ok := Repeat("deploy  WINDOW", said, now)
	require.True(t, ok)
	assert.Equal(t, "S-2", got.Ref, "the newest word on the topic")

	_, ok = Repeat("region", said, now)
	assert.False(t, ok, "a word older than MaxAge refuses nothing")

	for _, about := range []string{"", " ?! ", "deploy", "release window"} {
		_, ok := Repeat(about, said, now)
		assert.False(t, ok, "%q", about)
	}

	got, ok = Like("which region should the lab use?!", said)
	require.True(t, ok)
	assert.Equal(t, "A-6", got.Ref, "the newest answer in nearly the same words, whatever its age")

	for _, text := range []string{"which region should the office use", "not before Monday", "OK?", ""} {
		_, ok := Like(text, said)
		assert.False(t, ok, "%q", text)
	}
}
