package record

import (
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRoleRecordIdempotencyRevisionAndCorruption(t *testing.T) {
	dir := t.TempDir()
	d := Document{Version: 1, Kind: "result", Task: "T-1", Role: "support", At: time.Now(), Shape: crew.HandoffShape{Sections: []crew.Section{{Name: "draft", Guidance: "Proposed answer"}}}, Values: map[string]string{"draft": "Answer\nwith formatting"}}
	ref, err := Save(dir, d)
	require.NoError(t, err)
	d.At = d.At.Add(time.Hour)
	again, err := Save(dir, d)
	require.NoError(t, err)
	assert.Equal(t, ref, again)
	got, err := Load(dir, "result", "T-1", ref.Revision)
	require.NoError(t, err)
	assert.Equal(t, d.Values, got.Values)
	d.Values["draft"] = "Revised answer"
	next, err := Save(dir, d)
	require.NoError(t, err)
	assert.NotEqual(t, ref.Revision, next.Revision)
	d.Values["commit"] = "not in this role's shape"
	_, err = Save(dir, d)
	require.ErrorContains(t, err, "unknown section")
	delete(d.Values, "commit")
	delete(d.Values, "draft")
	_, err = Save(dir, d)
	require.ErrorContains(t, err, `missing "draft"`)
	p, err := path(dir, "result", "T-1", next.Revision)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(p, []byte("broken"), 0600))
	_, err = Load(dir, "result", "T-1", next.Revision)
	require.Error(t, err)
	_, err = Load(dir, "result", "../x", ref.Revision)
	require.Error(t, err)
}

// A record that does not fit the role's shape is told all of it at once, with the sections to use in their order, so that one
// refusal is enough to put it right.
func TestValidateNamesEveryUnknownAndMissingSectionAndListsTheShape(t *testing.T) {
	var shape crew.HandoffShape
	for _, n := range []string{"summary", "done", "remaining", "open_questions", "artifacts", "next_step"} {
		shape.Sections = append(shape.Sections, crew.Section{Name: n})
	}

	all := map[string]string{"summary": "s", "done": "d", "remaining": "r", "open_questions": "q", "artifacts": "a", "next_step": "n"}
	require.NoError(t, Validate(shape, all))

	const listed = "the sections are: summary, done, remaining, open_questions, artifacts, next_step"

	with := func(edit func(map[string]string)) map[string]string {
		v := map[string]string{}
		for k, x := range all {
			v[k] = x
		}
		edit(v)

		return v
	}

	cases := []struct {
		name   string
		values map[string]string
		want   string
	}{
		{"one unknown", with(func(v map[string]string) { v["criteria"] = "c" }),
			`unknown section "criteria"; ` + listed},
		{"one missing", with(func(v map[string]string) { delete(v, "open_questions") }),
			`missing "open_questions"; ` + listed},
		{"unknown and missing, each named in full",
			with(func(v map[string]string) {
				delete(v, "done")
				delete(v, "artifacts")
				v["criteria"], v["zeta"] = "c", "z"
			}),
			`unknown sections "criteria", "zeta"; missing "done", "artifacts"; ` + listed},
		{"missing in the shape's order, not the alphabet", map[string]string{"remaining": "r", "summary": "s"},
			`missing "done", "open_questions", "artifacts", "next_step"; ` + listed},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.EqualError(t, Validate(shape, tc.values), tc.want)
		})
	}

	require.EqualError(t, Validate(crew.HandoffShape{}, map[string]string{"x": "1"}),
		`unknown section "x"; this role's shape has no sections`)
}

func TestResolveAndShortName(t *testing.T) {
	dir := t.TempDir()
	d := Document{Version: 1, Kind: "result", Task: "T-1", Role: "dev", Shape: crew.HandoffShape{Sections: []crew.Section{{Name: "summary"}}}, Values: map[string]string{"summary": "one"}}
	ref, err := Save(dir, d)
	require.NoError(t, err)

	got, err := Resolve(dir, "result", "T-1", ref.Revision[:8])
	require.NoError(t, err)
	assert.Equal(t, ref.Revision, got)
	got, err = Resolve(dir, "result", "T-1", ref.Revision)
	require.NoError(t, err)
	assert.Equal(t, ref.Revision, got)

	_, err = Resolve(dir, "result", "T-1", ref.Revision[:7])
	require.ErrorContains(t, err, "8 or more")
	_, err = Resolve(dir, "result", "T-1", "../../x")
	require.ErrorContains(t, err, "invalid revision")
	_, err = Resolve(dir, "result", "T-2", ref.Revision[:12])
	require.ErrorContains(t, err, "no result revision")

	// Two files that share a start: the short form grows until it names one, and a short prefix is ambiguous.
	twin := ref.Revision[:20] + "0000000000000000000000000000000000000000000f"
	if twin == ref.Revision {
		twin = twin[:63] + "e"
	}
	require.NoError(t, os.WriteFile(dir+"/results/T-1/"+twin+".json", []byte("{}"), 0o600))
	_, err = Resolve(dir, "result", "T-1", ref.Revision[:12])
	require.ErrorContains(t, err, "names 2 results")

	revs := []string{ref.Revision, twin}
	short := Short(revs, ref.Revision)
	assert.Greater(t, len(short), 20)
	assert.True(t, len(short) < 64 || twin == ref.Revision)
	assert.Equal(t, ref.Revision[:ShortLen], Short([]string{ref.Revision}, ref.Revision))
}

func TestFindRefusesAmbiguityInAnySource(t *testing.T) {
	dir := t.TempDir()
	put := func(id, rev string) {
		require.NoError(t, os.MkdirAll(dir+"/checkpoints/"+id, 0o700))
		require.NoError(t, os.WriteFile(dir+"/checkpoints/"+id+"/"+rev+".json", []byte("{}"), 0o600))
	}
	a := "12345678" + strings.Repeat("a", 56)
	b := "12345678" + strings.Repeat("b", 56)
	c := "12345678" + strings.Repeat("c", 56)
	put("T-1", a)
	put("T-1", b)
	put("T-2", c)

	_, _, err := Find(dir, "checkpoint", []string{"T-2", "T-1"}, "12345678")
	require.ErrorContains(t, err, "names 3 checkpoints")
	_, _, err = Find(dir, "checkpoint", []string{"T-1", "T-2"}, "12345678")
	require.ErrorContains(t, err, "names 3 checkpoints", "the order of the sources changes nothing")

	id, rev, err := Find(dir, "checkpoint", []string{"T-2", "T-1"}, "12345678c")
	require.NoError(t, err)
	assert.Equal(t, "T-2", id)
	assert.Equal(t, c, rev)
	id, rev, err = Find(dir, "checkpoint", []string{"T-2", "T-1"}, b)
	require.NoError(t, err, "a source with no match is no error")
	assert.Equal(t, "T-1", id)
	assert.Equal(t, b, rev)

	all := Revisions(dir, "checkpoint", []string{"T-2", "T-1", "T-2"})
	assert.ElementsMatch(t, []string{a, b, c}, all)
	assert.Equal(t, "12345678c", Short([]string{a, b, c}, c)[:9])
	assert.Len(t, Short(all, c), ShortLen)
}

// A record is read back only as what was saved under its name: one edited in place is refused for its content, one copied
// under another task's name for its identity, and a name that is no task's never reaches the file system.
func TestLoadRefusesAnEditedOrMovedRecord(t *testing.T) {
	dir := t.TempDir()
	doc := func(id, summary string) Document {
		return Document{Version: 1, Kind: "result", Task: id, Role: "dev",
			Shape: crew.HandoffShape{Sections: []crew.Section{{Name: "summary"}}}, Values: map[string]string{"summary": summary}}
	}

	one, err := Save(dir, doc("T-1", "the tests pass"))
	require.NoError(t, err)
	two, err := Save(dir, doc("T-2", "the tests pass"))
	require.NoError(t, err)

	got, err := Load(dir, "result", "T-1", one.Revision)
	require.NoError(t, err)
	assert.Equal(t, "the tests pass", got.Values["summary"])

	p1, err := path(dir, "result", "T-1", one.Revision)
	require.NoError(t, err)
	raw, err := os.ReadFile(p1)
	require.NoError(t, err)
	edited := strings.Replace(string(raw), "the tests pass", "the tests fail", 1)
	require.NotEqual(t, string(raw), edited)
	require.NoError(t, os.WriteFile(p1, []byte(edited), 0o600))

	_, err = Load(dir, "result", "T-1", one.Revision)
	require.ErrorContains(t, err, "content hash mismatch")

	p2, err := path(dir, "result", "T-2", two.Revision)
	require.NoError(t, err)
	moved, err := os.ReadFile(p2)
	require.NoError(t, err)
	there := filepath.Join(filepath.Dir(p1), two.Revision+".json")
	require.NoError(t, os.WriteFile(there, moved, 0o600))

	_, err = Load(dir, "result", "T-1", two.Revision)
	require.ErrorContains(t, err, "identity mismatch")

	_, err = Load(dir, "checkpoint", "T-2", two.Revision)
	require.Error(t, err)

	for _, id := range []string{"../x", "..", "T-1/../T-2"} {
		_, err = Load(dir, "result", id, one.Revision)
		require.ErrorContains(t, err, "invalid record identity", id)
	}
}

// Resolve is the whole revision of task id's record that prefix names: the hash itself, or a start of it (at least
// eight hex digits) that only one of the task's revisions has.
func Resolve(dir, kind, id, prefix string) (string, error) {
	_, rev, err := Find(dir, kind, []string{id}, prefix)
	return rev, err
}
