package plant

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/task"
)

const diff = `diff --git a/app/limit.go b/app/limit.go
index 1111111..2222222 100644
--- a/app/limit.go
+++ b/app/limit.go
@@ -10,3 +10,5 @@ func limit(n int) bool {
 	// keep
-	return n < 3
+	if n < max {
+		return true
+	}
 	return false
@@ -40,0 +43,1 @@
+var name = "a < b"
diff --git a/app/limit_test.go b/app/limit_test.go
--- a/app/limit_test.go
+++ b/app/limit_test.go
@@ -1,0 +1,1 @@
+	assert.True(t, n < 3)
diff --git a/old.go b/old.go
--- a/old.go
+++ /dev/null
@@ -1,1 +0,0 @@
-func old() {}
diff --git a/README.md b/README.md
--- a/README.md
+++ b/README.md
@@ -1,0 +1,1 @@
+Set a < b and true.
`

func first(int) int { return 0 }

func TestAddedNumbersTheNewSide(t *testing.T) {
	got := Added(diff)

	assert.Equal(t, []Line{
		{File: "app/limit.go", N: 11, Text: "\tif n < max {"},
		{File: "app/limit.go", N: 12, Text: "\t\treturn true"},
		{File: "app/limit.go", N: 13, Text: "\t}"},
		{File: "app/limit.go", N: 43, Text: `var name = "a < b"`},
		{File: "app/limit_test.go", N: 1, Text: "\tassert.True(t, n < 3)"},
		{File: "README.md", N: 1, Text: "Set a < b and true."},
	}, got)
}

func TestEligibleIsSourceThatIsNoTest(t *testing.T) {
	for file, want := range map[string]bool{
		"app/limit.go":             true,
		"web/src/app.tsx":          true,
		"lib/thing.py":             true,
		"app/limit_test.go":        false,
		"web/src/app.test.ts":      false,
		"web/src/app.spec.js":      false,
		"tests/helpers.py":         false,
		"lib/test_thing.py":        false,
		"internal/x/testdata/a.go": false,
		"vendor/pkg/a.go":          false,
		"README.md":                false,
		"crew.yaml":                false,
		"run.sh":                   false,
	} {
		assert.Equal(t, want, Eligible(file), file)
	}
}

// Only code is planted in: a string, a comment, a test and a doc are left alone.
func TestPickPlantsInCodeOnly(t *testing.T) {
	lines := Added(diff)

	seen := map[string]bool{}

	for i := range 10 {
		p, ok := Pick(lines, func(k int) int { return i % k })
		require.True(t, ok)

		seen[p.Kind+" "+p.Where()] = true
	}

	assert.Equal(t, map[string]bool{"lt-to-le app/limit.go:11": true, "true-to-false app/limit.go:12": true}, seen)

	p, ok := Pick(lines, first)
	require.True(t, ok)
	assert.Equal(t, Plant{File: "app/limit.go", Line: 11, Kind: "lt-to-le", Before: "\tif n < max {", After: "\tif n <= max {"}, p)

	_, ok = Pick(Added(diff)[3:], first)
	assert.False(t, ok, "a string, a test and a doc take no plant")
}

func TestEachMutation(t *testing.T) {
	for text, want := range map[string]string{
		"if a < b {":            "if a <= b {",
		"if a <= b {":           "if a < b {",
		"if a > b {":            "if a >= b {",
		"if a >= b {":           "if a > b {",
		"if a == b {":           "if a != b {",
		"if a != b {":           "if a == b {",
		"ok := a && b":          "ok := a || b",
		"ok := a || b":          "ok := a && b",
		"done = true":           "done = false",
		"done = false":          "done = true",
		"last := xs[len(xs)-1]": "last := xs[len(xs)+1]",
		"n := i + 1":            "n := i - 1",
		"if !ok {":              "if ok {",
		"x := f(!seen)":         "x := f(seen)",
		"x := n // a < b":       "",
		"x := `a == b`":         "",
		`x := "it's" + y`:       "",
		"ch <- v":               "",
		"x := a<<1":             "",
		"vs := []int{10, 21}":   "",
		"if s != \"!x\" {":      "if s == \"!x\" {",
		"println!(\"{}\", x)":   "",
		"let f = (a) => a.b":    "",
	} {
		p, ok := Pick([]Line{{File: "a.go", N: 1, Text: text}}, first)
		if want == "" {
			assert.False(t, ok, "%q took %q", text, p.After)

			continue
		}

		require.True(t, ok, text)
		assert.Equal(t, want, p.After, text)
	}
}

func TestApply(t *testing.T) {
	p := Plant{File: "a.go", Line: 2, Before: "\tif n < max {", After: "\tif n <= max {"}

	got, err := Apply("package a\n\tif n < max {\r\n}\n", p)
	require.NoError(t, err)
	assert.Equal(t, "package a\n\tif n <= max {\r\n}\n", got, "the line's ending is kept")

	_, err = Apply("package a\n\tif n < min {\n", p)
	assert.ErrorContains(t, err, "not the line the diff added")

	_, err = Apply("package a\n", Plant{File: "a.go", Line: 9})
	assert.ErrorContains(t, err, "no line 9")
}

// Exactly one review of each window is planted, wherever in it the draw falls.
func TestDueOnePerWindow(t *testing.T) {
	for _, at := range []int{0, 1, 4} {
		planted := []int{}
		taken := map[int]bool{}

		for n := 1; n <= 15; n++ {
			w := Window(n, 5)

			// draw(k) is 0 on the at-th review of a window: k counts down from 5.
			draw := func(k int) int {
				if 5-k == at {
					return 0
				}

				return 1
			}

			if Due(n, 5, taken[w], draw) {
				planted = append(planted, n)
				taken[w] = true
			}
		}

		assert.Equal(t, []int{at + 1, at + 6, at + 11}, planted, "at %d", at)
	}

	assert.True(t, Due(5, 5, false, func(k int) int { assert.Equal(t, 1, k); return 0 }), "the last of a window is sure")
	assert.False(t, Due(3, 5, true, first), "taken")
	assert.False(t, Due(0, 5, false, first))
}

func TestCaught(t *testing.T) {
	p := Plant{File: "internal/app/limit.go", Line: 42, Kind: "lt-to-le"}

	fs := []task.Finding{
		{ID: "F1", Text: "F1 — minor — internal/app/other.go:42. unrelated"},
		{ID: "F2", Text: "F2 — major — limit.go:44. the bound admits max"},
	}

	c, ok := Caught(p, fs)
	assert.True(t, ok)
	assert.Equal(t, Catch{ID: "F2", Dist: 2}, c, "near, but not tight: scored, not taken out")

	for text, want := range map[string]bool{
		"internal/app/limit.go:42":                     true,
		"/home/alex/src/acme/internal/app/limit.go:39": true,
		"app/limit.go:46":                              false,
		"limit.go:30-40":                               false,
		"limit.go:36-40":                               true,
		"limit.go:10-20":                               false,
		"limit.go:1-400":                               false,
		"limit.go:40-46":                               false,
		"limit.go#L41":                                 true,
		"./internal/app/limit.go:42":                   true,
		"other/limit.go:42":                            false,
		"mylimit.go:42":                                false,
		"limit.go":                                     false,
		"at 12:42 it broke":                            false,
	} {
		assert.Equal(t, want, Names(p, "F1 — major — "+text+". the bound"), text)
	}

	_, ok = Caught(p, fs[:1])
	assert.False(t, ok)
}

// The closest finding is the plant's, not the first; only the plant's line alone, or a line next to it with the changed
// operator quoted, is tight.
func TestCaughtTakesTheClosestAndTightOnly(t *testing.T) {
	p := Plant{File: "limit.go", Line: 3, Kind: "lt-to-le"}

	c, ok := Caught(p, []task.Finding{
		{ID: "F1", Text: "F1 — major — limit.go:5. cfg is nil-dereferenced when the env is empty"},
		{ID: "F2", Text: "F2 — major — limit.go:3. lets 3 through"},
	})
	require.True(t, ok)
	assert.Equal(t, Catch{ID: "F2", Dist: 0, Tight: true}, c)

	for text, tight := range map[string]bool{
		"limit.go:3. lets 3 through":                 true,
		"limit.go:4. `n <= 3` lets 3 through":        true,
		"limit.go:4. the loop never ends":            false,
		"limit.go:2-4. the bound is wrong":           false,
		"limit.go:2-4. `<=` admits the bound":        true,
		"limit.go:5. `n <= 3` lets 3 through":        false,
		"limit.go:3-4. cfg is nil when env is empty": false,
	} {
		c, ok := Caught(p, []task.Finding{{ID: "F1", Text: "F1 — major — " + text}})
		require.True(t, ok, text)
		assert.Equal(t, tight, c.Tight, text)
	}
}

func TestWhere(t *testing.T) {
	assert.Equal(t, "a/b.go:7", Plant{File: "a/b.go", Line: 7}.Where())
}
