package plugin

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
)

func TestParsePull(t *testing.T) {
	r, err := ParsePull(`{"items":[
		{"id":"REC-1","rev":"1","kind":"code","project":"acme","title":"Fix it","text":"a\nb","url":"https://t.example/1","by":"alex","criteria":["it runs"],"due":"2027-01-10"},
		{"id":"REC-1","kind":"code","title":"The same again"},
		{"id":"REC-2","kind":"code","title":"Whole","role":"dev","repo":"api","worktree":true,"check":"make test","class":"urgent","budget":2.5,"Kind":"call","seat":"x"}],
		"changes":[{"id":"REC-7","change":"edited","rev":"5","text":"new"},{"id":"REC-7","change":"lost"},{"id":"REC-8","change":"stolen"}]}`)
	require.NoError(t, err)
	require.Len(t, r.Items, 2, "an id is offered once")
	assert.Equal(t, SourceItem{ID: "REC-1", Rev: "1", Kind: "code", Project: "acme", Title: "Fix it", Text: "a\nb", URL: "https://t.example/1",
		By: "alex", Criteria: []string{"it runs"}, Due: "2027-01-10"}, r.Items[0])

	assert.Equal(t, SourceItem{ID: "REC-2", Kind: "code", Title: "Whole", Role: "dev", Repo: "api", Worktree: true, Check: "make test", Class: "urgent",
		Budget: 2.5, Ignored: []string{"Kind", "seat"}}, r.Items[1], "a key in another case is another key")

	require.Len(t, r.Changes, 3)
	assert.Empty(t, r.Changes[0].Problem)
	assert.Empty(t, r.Changes[1].Problem)
	assert.Contains(t, r.Changes[2].Problem, "one of edited, message, cancelled, lost")

	for _, none := range []string{"", "\n", "{}", `{"items":[],"changes":null}`} {
		r, err = ParsePull(none)
		require.NoError(t, err, none)
		assert.Empty(t, r.Items)
	}
}

// A reply that does not read is taken not at all.
func TestParsePullRefusesTheWhole(t *testing.T) {
	for name, tc := range map[string]struct{ out, want string }{
		"words":          {"no news", "not one JSON object"},
		"cut":            {`{"items":[{"id":"REC-1"`, "not one JSON object"},
		"two objects":    {`{} {}`, "something after"},
		"not UTF-8":      {"{\"items\":[{\"id\":\"\xff\"}]}", "not UTF-8"},
		"no id":          {`{"items":[{"id":"REC-1","kind":"a","title":"b"},{"kind":"code"}]}`, "items[1]: no id"},
		"a null item":    {`{"items":[null]}`, "items[0]: not a JSON object"},
		"id of two rows": {`{"items":[{"id":"REC\n1"}]}`, "not one printable word"},
		"a long id":      {`{"changes":[{"id":"` + strings.Repeat("x", ItemIDMax+1) + `","change":"lost"}]}`, "changes[0]: the id is over"},
		"too many":       {`{"items":[` + strings.Repeat(`{"id":"a"},`, pullItemsMax) + `{"id":"a"}]}`, "at most 200"},
	} {
		t.Run(name, func(t *testing.T) {
			r, err := ParsePull(tc.out)
			require.ErrorContains(t, err, tc.want)
			assert.Empty(t, r)
		})
	}
}

// An item that cannot be taken is refused alone and whole: nothing of it is cut to fit.
func TestItemProblems(t *testing.T) {
	long := strings.Repeat("я", ItemTextMax)

	for name, tc := range map[string]struct{ fields, problem string }{
		"fits":            {`"kind":"code","title":"x","text":"` + long + `"`, ""},
		"only a title":    {`"title":"x"`, ""},
		"no title":        {`"title":" "`, "no title"},
		"wrong type":      {`"title":["x"]`, "wrong type"},
		"long text":       {`"title":"x","text":"` + long + `!"`, "text is over 20000"},
		"long together":   {`"title":"x","text":"` + long + `","criteria":["!"]`, "text and criteria are over"},
		"a script link":   {`"title":"x","url":"javascript:alert(1)"`, "no http(s) link"},
		"nowhere to cut":  {`"title":"x","worktree":true`, "worktree needs a repo"},
		"nowhere to run":  {`"title":"x","repo":"api","check":"make"`, "check needs a repo and worktree"},
		"a script":        {`"title":"x","repo":"api","worktree":true,"check":"a\nb"`, "one line"},
		"a class":         {`"title":"x","class":"fast"`, "fast"},
		"a budget":        {`"title":"x","budget":-1`, "below 0"},
		"empty criterion": {`"title":"x","criteria":[" "]`, "not empty"},
	} {
		t.Run(name, func(t *testing.T) {
			r, err := ParsePull(`{"items":[{"id":"REC-1",` + tc.fields + `}]}`)
			require.NoError(t, err)
			require.Len(t, r.Items, 1)

			if tc.problem == "" {
				assert.Empty(t, r.Items[0].Problem)
			} else {
				assert.Contains(t, r.Items[0].Problem, tc.problem)
			}
		})
	}
}

func TestSampleSource(t *testing.T) {
	three := 3
	src := &crew.PluginSource{MaxOpen: &three}

	for _, kind := range []string{Pull, Work, SourceResult} {
		line, ok := SampleSource(kind, src, []string{"dev"}, time.Unix(0, 0))
		require.True(t, ok, kind)
		assert.Equal(t, 1, strings.Count(string(line), "\n"), kind)

		var ev map[string]any
		require.NoError(t, json.Unmarshal(line, &ev))
		assert.Equal(t, kind, ev["event"])
		assert.Equal(t, true, ev["test"])

		if kind == Pull {
			assert.Equal(t, float64(3), ev["free"])
			assert.Equal(t, []any{}, ev["held"], "a list, never null")
			assert.Equal(t, []any{"dev"}, ev["roles"])
		}
	}

	_, ok := SampleSource(Ask, src, nil, time.Now())
	assert.False(t, ok)
}

// What was cut is said, for a reply cut short must not be read as a whole one.
func TestCappedSaysWhatWasCut(t *testing.T) {
	c := &capped{max: 4}
	_, _ = c.Write([]byte("four"))
	assert.False(t, c.cut)
	_, _ = c.Write([]byte("!"))
	assert.True(t, c.cut)
	assert.Equal(t, "four", c.buf.String())
}
