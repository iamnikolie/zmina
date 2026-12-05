package rule

import (
	"reflect"
	"testing"
)

const skillOld = `# zmina — agent reference

Intro.

## Routes

A route line.

## Rules — decisions by rules

` + "```" + `
# not a heading
` + "```" + `

### Shadow

Shadow line.
`

const skillNew = `# zmina — agent reference

Intro.

## Routes

A route line.
A new route line.

## Rules — decisions by rules

` + "```" + `
# not a heading
` + "```" + `

### Shadow

Shadow line, changed.
`

const unified = `diff --git a/cmd/skill.md b/cmd/skill.md
index 1111111..2222222 100644
--- a/cmd/skill.md
+++ b/cmd/skill.md
@@ -7,0 +8 @@ A route line.
+A new route line.
@@ -17 +18 @@ Shadow
-Shadow line.
+Shadow line, changed.
diff --git a/internal/old.go b/internal/new.go
similarity index 90%
rename from internal/old.go
rename to internal/new.go
index 3333333..4444444 100644
--- a/internal/old.go
+++ b/internal/new.go
@@ -3 +3 @@ package x
-	return a
+	return b
diff --git a/gone.txt b/gone.txt
deleted file mode 100644
index 5555555..0000000
--- a/gone.txt
+++ /dev/null
@@ -1 +0,0 @@
---- a line that starts with dashes
diff --git a/notes.md b/notes.md
new file mode 100644
index 0000000..6666666
--- /dev/null
+++ b/notes.md
@@ -0,0 +1,2 @@
+# Notes
+One.
`

func TestChanges(t *testing.T) {
	texts := map[string]string{"old cmd/skill.md": skillOld, "new cmd/skill.md": skillNew, "new notes.md": "# Notes\nOne.\n"}
	text := func(side Side, p string) (string, bool) {
		k := map[Side]string{Old: "old ", New: "new "}[side] + p
		s, ok := texts[k]

		return s, ok
	}

	got := Changes(unified, text)
	want := []Change{
		{Path: "cmd/skill.md", Lines: []string{"A new route line.", "Shadow line.", "Shadow line, changed."},
			Headings: []string{"zmina — agent reference", "Rules — decisions by rules", "Shadow", "Routes"}},
		{Path: "internal/new.go", OldPath: "internal/old.go", Lines: []string{"\treturn a", "\treturn b"}},
		{Path: "gone.txt", Lines: []string{"--- a line that starts with dashes"}},
		{Path: "notes.md", Lines: []string{"# Notes", "One."}, Headings: []string{"Notes"}},
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("changes:\n got %#v\nwant %#v", got, want)
	}

	// The skill.md hunk under Rules fails the accept rule's rules fact; the Routes one alone would not.
	if why := rulesPart(got[0]); why != "cmd/skill.md (Rules section)" {
		t.Errorf("rulesPart = %q", why)
	}
}

// A Markdown file whose text cannot be read keeps no headings: its sections are not known, and the rule fails it.
func TestChangesMarkdownUnread(t *testing.T) {
	got := Changes(unified, func(Side, string) (string, bool) { return "", false })
	if got[0].Headings != nil {
		t.Fatalf("headings %v, want none", got[0].Headings)
	}

	if why := rulesPart(got[0]); why != "cmd/skill.md (sections unknown)" {
		t.Errorf("rulesPart = %q", why)
	}
}

func TestHeadingChains(t *testing.T) {
	chains := headingChains("# A\n## B\nx\n### C\ny\n## D\n    # code\n```\n# fenced\n```\nz\n#notheading\n")
	want := map[int][]string{
		2:  {"A", "B"},
		4:  {"A", "B", "C"},
		6:  {"A", "D"},
		8:  {"A", "D"},
		10: {"A", "D"},
		11: {"A", "D"},
	}

	for i, w := range want {
		if !reflect.DeepEqual(chains[i], w) {
			t.Errorf("line %d: %v, want %v", i+1, chains[i], w)
		}
	}
}
