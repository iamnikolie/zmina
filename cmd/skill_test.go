package cmd

import (
	"bytes"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func skill(t *testing.T, args ...string) (string, string, error) {
	t.Helper()

	var out, errb bytes.Buffer

	root := NewRoot(&out, &errb)
	root.SetArgs(append([]string{"skill"}, args...))
	err := root.Execute()

	return out.String(), errb.String(), err
}

// skillFrontCap is the most characters what zmina skill prints with no topic may have: every Codex seat prints it first
// each session, so it is an index, not a section.
const skillFrontCap = 4000

// A role reads zmina skill first each session: what it prints with no topic is a short introduction and the list of
// the sections, under 4k characters. It says how to read the rest, where the dispatcher's section and the command
// line's are, and carries no section's text.
func TestSkillFrontIsAShortIndexOfEverySection(t *testing.T) {
	out, _, err := skill(t)
	require.NoError(t, err)

	assert.Less(t, utf8.RuneCountInString(out), skillFrontCap)
	assert.NotContains(t, out, "## For the dispatcher\n", "the dispatcher's section is not in the front")
	assert.Contains(t, out, "`zmina skill for-the-dispatcher`")
	assert.Contains(t, out, "`zmina skill basics`")
	assert.Contains(t, out, "zmina skill all | grep")

	ref := parseSkill(skillDoc)
	assert.True(t, strings.HasPrefix(out, ref.Intro), "the front opens with the introduction")

	for _, topic := range ref.Topics {
		if topic.Level == 2 {
			assert.Contains(t, out, "- `"+topic.Key+"` (", topic.Heading)
		}
	}
}

// A part of a section is not in the index, and a word of it still finds it.
func TestSkillPartsAreNotIndexedButFound(t *testing.T) {
	ref := parseSkill(skillDoc)

	out, _, err := skill(t)
	require.NoError(t, err)

	parts := 0

	for _, topic := range ref.Topics {
		if topic.Level != 3 {
			continue
		}

		parts++

		assert.NotContains(t, out, "- `"+topic.Key+"` (", topic.Heading)
	}

	require.NotZero(t, parts)

	kits, _, err := skill(t, "kits")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(kits, "### Kits"))
}

// The command line's paragraphs moved out of the introduction whole: the section holds the help, names and ids text.
func TestSkillBasicsHoldsTheCommandLinePrimer(t *testing.T) {
	out, _, err := skill(t, "basics")
	require.NoError(t, err)

	for _, want := range []string{"**A name first runs the command in that crew**", "**Any id in words**", "**Output is compact by default**"} {
		assert.Contains(t, out, want)
	}
}

// Every topic prints alone within one result, and every section a role needs by name is reachable.
func TestSkillEveryTopicPrintsWithinTheCap(t *testing.T) {
	ref := parseSkill(skillDoc)
	seen := map[string]bool{}

	for _, topic := range ref.Topics {
		assert.False(t, seen[topic.Key], "two topics are named %s", topic.Key)
		seen[topic.Key] = true

		out, _, err := skill(t, topic.Key)
		require.NoError(t, err, topic.Key)
		assert.True(t, strings.HasPrefix(out, strings.Repeat("#", topic.Level)+" "+topic.Heading+"\n"), topic.Key)
		assert.LessOrEqual(t, utf8.RuneCountInString(out), skillCap, topic.Key)
	}

	for _, asked := range []string{"tasks", "todo", "for-the-dispatcher", "gotchas", "later"} {
		assert.True(t, seen[asked], "no topic %s", asked)
	}
}

// The topics cover the reference: the introduction and the sections put together are the whole file.
func TestSkillTopicsCoverTheWholeReference(t *testing.T) {
	ref := parseSkill(skillDoc)

	whole := ref.Intro
	for _, topic := range ref.Topics {
		if topic.Level == 2 {
			whole += topic.Text
		}
	}

	assert.Equal(t, skillDoc, whole)

	out, _, err := skill(t, "all")
	require.NoError(t, err)
	assert.Equal(t, skillDoc, out)
}

func TestSkillFindsATopicByAWordOfIt(t *testing.T) {
	out, _, err := skill(t, "task")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(out, "## Tasks"), "a word naming a section and some parts means the section")

	out, _, err = skill(t, "Dispatcher")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(out, "## For the dispatcher"))

	out, _, err = skill(t, "tasks", "todo")
	require.NoError(t, err)
	assert.Contains(t, out, "## Tasks")
	assert.Contains(t, out, "## Todo")

	_, _, err = skill(t, "nosuchtopic")
	require.ErrorContains(t, err, `no topic "nosuchtopic"`)
}

// A section over the cap prints its start and names its parts, each of which prints.
func TestSkillLongSectionNamesItsParts(t *testing.T) {
	doc := "# ref\n\nintro\n\n## Big one\n\nstart\n\n### Part a\n\n" + strings.Repeat("a", skillCap) +
		"\n\n### Part b\n\nb\n\n## Small — after\n\n```\n## not a heading\n```\n"
	ref := parseSkill(doc)
	require.Len(t, ref.Topics, 4)

	big, err := ref.find("big-one")
	require.NoError(t, err)

	out := ref.print(big)
	assert.Contains(t, out, "start")
	assert.Contains(t, out, "`part-a`")
	assert.Contains(t, out, "`part-b`")
	assert.NotContains(t, out, strings.Repeat("a", 100))

	small, err := ref.find("small")
	require.NoError(t, err)
	assert.Contains(t, ref.print(small), "## not a heading", "a heading inside a code fence stays text")

	_, err = ref.find("part")
	require.ErrorContains(t, err, "part-a, part-b")
}

// The boundaries are CommonMark's: a longer or tilde fence holds a shorter fence line and a heading-like line; an
// indented or tab-separated heading is a heading; an indented code line is not. Expected keys are written out here,
// not taken from the parser.
func TestSkillParsesMarkdownBoundaries(t *testing.T) {
	cases := map[string]struct {
		doc  string
		keys []string
	}{
		"four-backtick fence holding three": {"## Alpha\n````md\n```\n## Fake\n````\n## Beta\n", []string{"alpha", "beta"}},
		"tilde fence":                       {"## Alpha\n~~~\n## Fake\n~~~\n## Beta\n", []string{"alpha", "beta"}},
		"indented fence":                    {"## Alpha\n  ```\n## Fake\n  ```\n## Beta\n", []string{"alpha", "beta"}},
		"a tilde line does not close backticks": {"## Alpha\n```\n~~~\n## Fake\n```\n## Beta\n",
			[]string{"alpha", "beta"}},
		"a closer with text after it does not close": {"## Alpha\n```\n``` x\n## Fake\n```\n## Beta\n",
			[]string{"alpha", "beta"}},
		"indented and tab headings":   {"## Alpha\n  ## Beta\n##\tGamma\n   ### Delta ###\n", []string{"alpha", "beta", "gamma", "delta"}},
		"indented code is no heading": {"## Alpha\n    ## Fake\n", []string{"alpha"}},
		"no space after hashes":       {"## Alpha\n##Fake\n", []string{"alpha"}},
		"CRLF":                        {"## Alpha\r\n```\r\n## Fake\r\n```\r\n## Beta\r\n", []string{"alpha", "beta"}},
		"backtick in a backtick info": {"## Alpha\n``` a`b\n## Beta\n", []string{"alpha", "beta"}},
	}

	for name, c := range cases {
		var keys []string
		for _, topic := range parseSkill("# ref\n\n" + c.doc).Topics {
			keys = append(keys, topic.Key)
		}

		assert.Equal(t, c.keys, keys, name)
	}
}

// Every heading line of the real reference is a topic: counted with a plain scan of unindented `## ` / `### ` lines
// outside ``` fences (the only forms the file uses), not with the parser.
func TestSkillEveryHeadingOfTheReferenceIsATopic(t *testing.T) {
	want, fenced := 0, false

	for _, line := range strings.Split(skillDoc, "\n") {
		switch {
		case strings.HasPrefix(line, "```"):
			fenced = !fenced
		case !fenced && (strings.HasPrefix(line, "## ") || strings.HasPrefix(line, "### ")):
			want++
		}
	}

	assert.Len(t, parseSkill(skillDoc).Topics, want)
}

// zmina skill planner prints the planner's role text that ships in the binary, whole. The text is crew-neutral: no home
// or user path, and no seat named but the dispatcher and the planner (the seats of the reference's example crew, a copy's
// number and the usual seat words). It reads the embedded text, so a later edit of planner.md is held to it too.
func TestSkillPlannerPrintsTheShippedNeutralText(t *testing.T) {
	out, errOut, err := skill(t, "planner")
	require.NoError(t, err)
	assert.Empty(t, errOut)
	assert.Equal(t, plannerDoc, out)
	assert.True(t, strings.HasPrefix(out, "# Planner\n"), "the planner's text, not the reference")

	upper, _, err := skill(t, "PLANNER")
	require.NoError(t, err)
	assert.Equal(t, plannerDoc, upper)

	for _, path := range []string{"~/", "/Users/", "/home/"} {
		assert.NotContains(t, plannerDoc, path)
	}

	assert.NotRegexp(t, `\w#\d`, plannerDoc, "a seat's copy")

	seats := []string{"dev", "devops", "reviewer", "designer", "director", "harvester", "scribe", "codex", "fable",
		"zmina-dev", "codex-dev", "codex-reviewer", "lead"}

	inRoles := false

	for _, line := range strings.Split(skillDoc, "\n") {
		switch {
		case line == "roles:":
			inRoles = true
		case inRoles && strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "   ") && strings.HasSuffix(strings.TrimSpace(line), ":"):
			// The text may name these two seats and no other: the spec's first done-when line allows exactly them.
			if seat := strings.TrimSuffix(strings.TrimSpace(line), ":"); seat != "dispatcher" && seat != "planner" {
				seats = append(seats, seat)
			}
		case inRoles && line != "" && !strings.HasPrefix(line, " "):
			inRoles = false
		}
	}

	require.Contains(t, seats, "designer", "the example crew's seats are read")

	for _, seat := range seats {
		assert.NotRegexp(t, `(?i)(^|[^\w-])`+regexp.QuoteMeta(seat)+`([^\w-]|$)`, plannerDoc, "seat %s named", seat)
	}
}

// Every form zmina skill took before prints what it printed: no argument is the reference's front, all is the whole
// reference, a topic is its section, and planner beside another word is looked up as a topic, as before.
func TestSkillOtherFormsAreAsBefore(t *testing.T) {
	ref := parseSkill(skillDoc)

	out, _, err := skill(t)
	require.NoError(t, err)
	assert.Equal(t, ref.front(), out)
	assert.NotContains(t, out, plannerDoc)

	out, _, err = skill(t, "all")
	require.NoError(t, err)
	assert.Equal(t, skillDoc, out)

	tasks, err := ref.find("tasks")
	require.NoError(t, err)

	out, _, err = skill(t, "tasks")
	require.NoError(t, err)
	assert.Equal(t, ref.print(tasks), out)

	_, _, err = skill(t, "planner", "tasks")
	require.ErrorContains(t, err, `no topic "planner"`)

	_, _, err = skill(t, "plan")
	require.ErrorContains(t, err, `no topic "plan"`)
}
