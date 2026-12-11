package plain

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTheDispatchRulesAreKeptForEachLanguageAndFreshForOneVersionOfTheCrewFile(t *testing.T) {
	s := &Store{Dir: filepath.Join(t.TempDir(), "plain")}
	p := Print("1:ru", "sum-of-the-crew-file")

	_, ok := s.GetRules("ru")
	require.False(t, ok, "nothing made yet")

	require.NoError(t, s.PutRules(Rules{Lang: "ru", Print: p, Said: map[string]string{"design work": "работа по дизайну"}}))
	require.NoError(t, s.PutRules(Rules{Lang: "de", Print: Print("1:de", "sum-of-the-crew-file"), Said: map[string]string{"design work": "Designarbeit"}}))

	r, ok := s.FreshRules("ru", p)
	require.True(t, ok)
	require.True(t, r.OK())
	require.Equal(t, "работа по дизайну", r.Said["design work"])

	_, ok = s.FreshRules("ru", Print("1:ru", "another-sum"))
	require.False(t, ok, "the crew file changed: made again")

	r, ok = s.GetRules("de")
	require.True(t, ok, "one file a language")
	require.Equal(t, "Designarbeit", r.Said["design work"])

	require.NoError(t, s.PutRules(Rules{Lang: "ru", Print: p, Failed: "no text passed"}))

	r, ok = s.FreshRules("ru", p)
	require.True(t, ok)
	require.False(t, r.OK(), "a failed version is kept so it is not tried again")

	require.Error(t, s.PutRules(Rules{Lang: "../x"}), "a language is never a path")
	require.Error(t, s.PutRules(Rules{}))

	_, err := os.Stat(filepath.Join(s.Dir, "dispatch-ru.json"))
	require.NoError(t, err)
}
