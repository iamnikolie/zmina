package space

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckPathTakesPortableShelfPaths(t *testing.T) {
	for _, p := range []string{"web/a.csv", "common/notes/x y-z_1.md", "web/" + strings.Repeat("a", MaxSegment), "web/" + strings.Repeat("d/", MaxDepth-2) + "f"} {
		assert.NoError(t, CheckPath(p), p)
	}
}

func TestCheckPathRefuses(t *testing.T) {
	for p, why := range map[string]string{
		"":                            "empty",
		"/web/a":                      "absolute",
		"web/../office/a":             "'..'",
		"web/./a":                     "'.'",
		"..":                          "a file sits on a shelf",
		"web":                         "a file sits on a shelf",
		"web//a":                      "empty segment",
		"web/a/":                      "empty segment",
		`web\a`:                       "separator",
		"web/.git/config":             ".git",
		"web/x/.GIT":                  ".git",
		"web/café.txt":                "NFC or NFD",
		"web/café.txt":               "NFC or NFD",
		"web/a:b":                     "':'",
		"web/a*":                      "'*'",
		"web/ a":                      "space",
		"web/a ":                      "space",
		"web/" + string([]byte{0xff}): "UTF-8",
		"web/" + strings.Repeat("a", MaxSegment+1):      "bytes",
		"web/" + strings.Repeat("d/", MaxDepth-1) + "f": "segments",
	} {
		err := CheckPath(p)
		require.Error(t, err, p)
		assert.Contains(t, err.Error(), why, p)

		var pe *PathError
		assert.ErrorAs(t, err, &pe)
	}
}

func TestCheckWriteKeepsShelvesAndTheTaskExport(t *testing.T) {
	assert.NoError(t, CheckWrite("web", "web/a.csv"))
	assert.NoError(t, CheckWrite("web", "common/a.csv"))
	assert.NoError(t, CheckWrite("web", "web/notes/tasks/a.md"), "only the second segment is reserved")

	for _, p := range []string{"office/a.csv", "web/tasks/alpha/T-1.md", "web/Tasks/x", "web/tasks", "common/tasks/x", "office/tasks/beta/T-1.md"} {
		assert.Error(t, CheckWrite("web", p), p)
	}

	err := CheckWrite("web", "office/a.csv")
	assert.Contains(t, err.Error(), "a role of web writes web/ or common/")

	err = CheckWrite("web", "common/tasks/x")
	assert.Contains(t, err.Error(), "task export")
}

func TestTreeCheckCollisions(t *testing.T) {
	tr := NewTree(map[string]int64{"web/Report.csv": 1, "web/data/a.csv": 2})

	assert.NoError(t, tr.Check("web/Report.csv"), "the same path is a replace")
	assert.NoError(t, tr.Check("web/data/b.csv"))

	for p, why := range map[string]string{
		"web/report.csv":       "another case",
		"web/REPORT.CSV":       "another case",
		"web/Data/b.csv":       "another case",
		"web/data":             "a folder",
		"web/Report.csv/inner": "is a file",
		"WEB/x.csv":            "another case",
	} {
		err := tr.Check(p)
		require.Error(t, err, p)
		assert.Contains(t, err.Error(), why, p)
	}
}

func TestTreeApplyIsAllOrNothing(t *testing.T) {
	tr := NewTree(map[string]int64{"web/a": 1})

	op := Operation{V: 1, OpID: NewOpID(), Org: "acme", Items: []Item{
		{Action: ActionPut, Path: "web/b", SHA256: Sum([]byte("b")), Size: 1},
		{Action: ActionRm, Path: "web/missing"},
	}}

	require.Error(t, tr.Apply(op))
	assert.Equal(t, []string{"web/a"}, tr.Paths(), "a failed apply changes nothing")

	op.Items[1] = Item{Action: ActionMv, From: "web/a", Path: "web/c"}
	require.NoError(t, tr.Apply(op))
	assert.Equal(t, []string{"web/b", "web/c"}, tr.Paths())

	err := tr.Apply(Operation{Items: []Item{{Action: ActionMv, From: "web/b", Path: "web/c"}}})
	assert.ErrorContains(t, err, "a file is there already")

	err = tr.Apply(Operation{Items: []Item{{Action: ActionMv, From: "web/b", Path: "web/C"}}})
	assert.ErrorContains(t, err, "another case")
}
