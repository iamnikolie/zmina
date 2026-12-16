package reading

import (
	"github.com/iamnikolie/zmina/internal/cli"

	"bytes"
	"fmt"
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

	root := testRoot(&out, &errb)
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

// skillBoundaryProblems says what is wrong with the places pages of text were cut at: a cut is after a blank line,
// outside a code fence and between two rows of no table. It reads the text with a plain scan (a line that opens with
// ``` or ~~~ after its spaces toggles a fence), not with the pager.
func skillBoundaryProblems(text string, cuts []int) []string {
	var problems []string

	lines := strings.SplitAfter(text, "\n")
	starts := make([]int, len(lines)+1)

	for i, l := range lines {
		starts[i+1] = starts[i] + len(l)
	}

	for _, cut := range cuts {
		i := 0
		for i < len(lines) && starts[i] != cut {
			i++
		}

		if i == len(lines) {
			problems = append(problems, fmt.Sprintf("cut %d is not at a line start", cut))

			continue
		}

		fence := false

		for _, l := range lines[:i] {
			if f := strings.TrimSpace(l); strings.HasPrefix(f, "```") || strings.HasPrefix(f, "~~~") {
				fence = !fence
			}
		}

		if fence {
			problems = append(problems, fmt.Sprintf("cut %d is inside a code fence", cut))
		}

		if i == 0 || strings.TrimSpace(lines[i-1]) != "" {
			problems = append(problems, fmt.Sprintf("cut %d does not follow a blank line", cut))
		}

		before := ""

		for j := i - 1; j >= 0 && before == ""; j-- {
			before = strings.TrimSpace(lines[j])
		}

		if strings.HasPrefix(before, "|") && strings.HasPrefix(strings.TrimSpace(lines[i]), "|") {
			problems = append(problems, fmt.Sprintf("cut %d is inside a table", cut))
		}
	}

	return problems
}

// skillJoin is pages put back together: each but the last without the line that names the next page. It also says where
// the pages were cut.
func skillJoin(t *testing.T, key string, pages []string) (string, []int) {
	t.Helper()

	var b strings.Builder

	var cuts []int

	for i, page := range pages {
		if i < len(pages)-1 {
			foot := fmt.Sprintf("(continued: zmina skill %s --page %d of %d)\n", key, i+2, len(pages))
			require.True(t, strings.HasSuffix(page, "\n"+foot), "%s page %d ends with %q", key, i+1, foot)
			page = strings.TrimSuffix(page, foot)
		} else {
			assert.NotContains(t, page, "(continued: zmina skill", "%s: the last page names no next", key)
		}

		b.WriteString(page)

		if i < len(pages)-1 {
			cuts = append(cuts, b.Len())
		}
	}

	return b.String(), cuts
}

// Every page of every topic is within one result, a page ends where a paragraph does and no fence or table is cut, and the
// pages put together give back what the topic prints. A topic that fits prints as before, in one page. Every section a
// role needs by name is reachable.
func TestSkillEveryPageOfEveryTopicIsWithinTheCap(t *testing.T) {
	ref := parseSkill(skillDoc)
	seen := map[string]bool{}

	for _, topic := range ref.Topics {
		assert.False(t, seen[topic.Key], "two topics are named %s", topic.Key)
		seen[topic.Key] = true

		pages := ref.pages(topic)
		require.NotEmpty(t, pages, topic.Key)

		for i, page := range pages {
			assert.LessOrEqual(t, utf8.RuneCountInString(page), skillCap, "%s page %d", topic.Key, i+1)
		}

		joined, cuts := skillJoin(t, topic.Key, pages)
		assert.Equal(t, ref.print(topic), joined, "%s: the pages are the topic", topic.Key)
		assert.Empty(t, skillBoundaryProblems(joined, cuts), topic.Key)

		if utf8.RuneCountInString(ref.print(topic)) <= skillCap {
			assert.Equal(t, []string{ref.print(topic)}, pages, "%s fits and prints as it is", topic.Key)
		}

		out, _, err := skill(t, topic.Key)
		require.NoError(t, err, topic.Key)
		assert.True(t, strings.HasPrefix(out, strings.Repeat("#", topic.Level)+" "+topic.Heading+"\n"), topic.Key)
		assert.Equal(t, pages[0], out, topic.Key)

		for n := 2; n <= len(pages); n++ {
			out, _, err = skill(t, topic.Key, "--page", fmt.Sprint(n))
			require.NoError(t, err, topic.Key)
			assert.Equal(t, pages[n-1], out, "%s page %d", topic.Key, n)
		}
	}

	for _, asked := range []string{"tasks", "todo", "for-the-dispatcher", "gotchas", "later"} {
		assert.True(t, seen[asked], "no topic %s", asked)
	}
}

// skillPagedDoc is a reference whose one section is far over a page: paragraphs, a code fence with blank lines in it, a
// table, a heading, a list.
func skillPagedDoc() string {
	var b strings.Builder

	b.WriteString("# ref\n\nintro\n\n## Big — a long one\n\nStart of the section.\n\n")

	for i := range 40 {
		fmt.Fprintf(&b, "Paragraph %d says %s.\n\n", i, strings.Repeat("word ", 30))

		switch i % 8 {
		case 1:
			b.WriteString("```yaml\nroles:\n  a: 1\n\n  b: 2\n\n# not a heading\n```\n\n")
		case 3:
			b.WriteString("| Command | Does |\n|---|---|\n| `zmina a` | a thing |\n| `zmina b` | another |\n\n")
		case 5:
			b.WriteString("### Part " + fmt.Sprint(i) + "\n\n- one\n- two\n\n")
		}
	}

	b.WriteString("## Small\n\nsmall text\n")

	return b.String()
}

// The pager's whole contract on text that has every awkward place, at many page sizes.
func TestSkillPagesCutOnlyBetweenParagraphs(t *testing.T) {
	text := strings.TrimPrefix(skillPagedDoc(), "# ref\n\nintro\n\n")

	for limit := 300; limit < 4000; limit += 37 {
		pages := skillPages(text, "big", limit)
		require.Greater(t, len(pages), 1, limit)

		for i, page := range pages {
			assert.LessOrEqual(t, utf8.RuneCountInString(page), limit, "limit %d page %d", limit, i+1)
		}

		joined, cuts := skillJoin(t, "big", pages)
		require.Equal(t, text, joined, limit)
		assert.Empty(t, skillBoundaryProblems(joined, cuts), "limit %d", limit)

		for i, cut := range cuts {
			before := strings.Split(strings.TrimRight(joined[:cut], "\n"), "\n")
			assert.False(t, strings.HasPrefix(before[len(before)-1], "#"), "limit %d: page %d ends on a heading", limit, i+1)
		}
	}

	// A blank line between two rows of a table is no place for a page to end either.
	rows := strings.Repeat("Intro line.\n\n| h1 | h2 |\n|---|---|\n| 1 | 2 |\n\n| 3 | 4 |\n\n| 5 | 6 |\n\nplain paragraph\n\n", 30)

	for limit := 120; limit < 600; limit += 7 {
		pages := skillPages(rows, "k", limit)
		require.Greater(t, len(pages), 1, limit)

		joined, cuts := skillJoin(t, "k", pages)
		require.Equal(t, rows, joined, limit)
		assert.Empty(t, skillBoundaryProblems(joined, cuts), "limit %d", limit)
	}

	assert.Equal(t, []string{"short\n"}, skillPages("short\n", "big", 100), "a text that fits is one page, unchanged")
	assert.Equal(t, []string{strings.Repeat("a", 100)}, skillPages(strings.Repeat("a", 100), "big", 100), "exactly the cap fits")
}

// A page is as full as the paragraphs allow: the next paragraph would not fit.
func TestSkillPagesAreFilledToTheLimit(t *testing.T) {
	para := strings.Repeat("x", 48) + "\n\n" // 50 characters
	text := strings.Repeat(para, 20)

	pages := skillPages(text, "k", 260)
	require.Greater(t, len(pages), 1)

	room := 260 - utf8.RuneCountInString(skillContinued("k", 999, 999)) - 1

	for _, page := range pages[:len(pages)-1] {
		body := utf8.RuneCountInString(page) - utf8.RuneCountInString(skillContinued("k", 2, len(pages)))
		assert.Greater(t, body+50, room, "a paragraph more fits")
	}
}

// When no paragraph boundary fits (one block longer than a page) the page still is within the limit and nothing is lost:
// a code fence is cut between two lines, a line longer than a page where the page is full.
func TestSkillPagesOfABlockLongerThanAPage(t *testing.T) {
	fence := "intro paragraph\n\n```\n" + strings.Repeat("line of code\n", 60) + "```\n\nafter\n"
	long := "start\n\n" + strings.Repeat("é", 500) + "\n"

	for _, text := range []string{fence, long} {
		pages := skillPages(text, "k", 200)
		require.Greater(t, len(pages), 1)

		for i, page := range pages {
			assert.LessOrEqual(t, utf8.RuneCountInString(page), 200, "page %d", i+1)
			assert.True(t, utf8.ValidString(page), "page %d cuts no character", i+1)
		}

		// A cut inside a line gets a line break so the page's last line is the one naming the next.
		joined, _ := skillJoin(t, "k", pages)
		assert.Equal(t, strings.ReplaceAll(text, "\n", ""), strings.ReplaceAll(joined, "\n", ""))
	}

	pages := skillPages(fence, "k", 200)
	assert.True(t, strings.HasPrefix(pages[0], "intro paragraph\n\n(continued:"), "the first paragraph is a page: the fence does not fit")
}

// zmina skill <topic> pages a topic over the cap, --page N prints page N, and several topics are each paged.
func TestSkillCommandPrintsPages(t *testing.T) {
	big := skillPagedDoc() + "\n## Other\n\n" + strings.Repeat("Other paragraph "+strings.Repeat("w ", 30)+"\n\n", 400)
	ref := parseSkill(big)

	run := func(args []string, page int, paged bool) (string, string, error) {
		var out, errb bytes.Buffer

		err := (&area{&cli.App{Out: &out, Err: &errb}}).printSkill(ref, args, page, paged)

		return out.String(), errb.String(), err
	}

	other, err := ref.find("other")
	require.NoError(t, err)

	otherPages := ref.pages(other)
	require.Greater(t, len(otherPages), 1, "the second section is over the cap")

	out, _, err := run([]string{"other"}, 1, false)
	require.NoError(t, err)
	assert.Equal(t, otherPages[0], out)
	assert.True(t, strings.HasSuffix(out, fmt.Sprintf("\n(continued: zmina skill other --page 2 of %d)\n", len(otherPages))))
	assert.LessOrEqual(t, utf8.RuneCountInString(out), skillCap)

	out, _, err = run([]string{"other"}, len(otherPages), true)
	require.NoError(t, err)
	assert.Equal(t, otherPages[len(otherPages)-1], out)
	assert.NotContains(t, out, "(continued:", "the last page names no next")

	out, _, err = run([]string{"small", "other"}, 1, false)
	require.NoError(t, err)
	assert.Equal(t, ref.pages(mustFind(t, ref, "small"))[0]+otherPages[0], out, "several topics: each paged the same way")

	_, _, err = run([]string{"other"}, len(otherPages)+1, true)
	require.ErrorContains(t, err, fmt.Sprintf("topic other has %d pages, not %d: zmina skill other --page %d is the last", len(otherPages), len(otherPages)+1, len(otherPages)))

	_, _, err = run([]string{"small"}, 2, true)
	require.ErrorContains(t, err, "topic small has one page: zmina skill small prints it")
}

func mustFind(t *testing.T, ref skillRef, asked string) skillTopic {
	t.Helper()

	topic, err := ref.find(asked)
	require.NoError(t, err)

	return topic
}

// --page asks for a page of a topic: without one, past the last, or on the forms that print whole, it says what works.
func TestSkillPageFlagErrorsNameTheForm(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"--page", "2"}, "--page needs a topic: zmina skill <topic> --page 2"},
		{[]string{"notes", "--page", "0"}, "--page counts from 1: zmina skill <topic> --page 2"},
		{[]string{"notes", "--page", "2"}, "topic notes has one page: zmina skill notes prints it"},
		{[]string{"all", "--page", "2"}, "zmina skill all has no pages: pipe it, zmina skill all | grep -n <word>"},
		{[]string{"planner", "--page", "2"}, "zmina skill planner prints whole and has no pages: drop --page"},
	}

	for _, c := range cases {
		_, _, err := skill(t, c.args...)
		require.ErrorContains(t, err, c.want, c.args)
	}

	one, _, err := skill(t, "notes", "--page", "1")
	require.NoError(t, err)

	whole, _, err := skill(t, "notes")
	require.NoError(t, err)
	assert.Equal(t, whole, one, "--page 1 is the first page, which is the topic when it fits")
}

// Paging is told where it is looked for: the reference's intro line about reading it, and zmina skill --help.
func TestSkillPagingIsDocumented(t *testing.T) {
	out, _, err := skill(t)
	require.NoError(t, err)
	assert.Contains(t, out, "`zmina skill <topic> --page 2`")

	out, _, err = skill(t, "--help")
	require.NoError(t, err)
	assert.Contains(t, out, "(continued: zmina skill <topic> --page 2 of 3)")
	assert.Contains(t, out, "--page int")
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

// zmina skill dev and zmina skill reviewer print the built-in developer's and reviewer's texts, whole, in any case;
// like the planner's they name no home or user path and no seat's copy, and --page is refused.
func TestSkillDevAndReviewerPrintTheShippedTexts(t *testing.T) {
	for name, text := range map[string]string{"dev": devDoc, "reviewer": reviewerDoc} {
		out, errOut, err := skill(t, name)
		require.NoError(t, err)
		assert.Empty(t, errOut)
		assert.Equal(t, text, out, name)

		upper, _, err := skill(t, strings.ToUpper(name))
		require.NoError(t, err)
		assert.Equal(t, text, upper, name)

		_, _, err = skill(t, name, "--page", "2")
		require.EqualError(t, err, "zmina skill "+name+" prints whole and has no pages: drop --page")

		for _, path := range []string{"~/", "/Users/", "/home/"} {
			assert.NotContains(t, text, path, name)
		}

		assert.NotRegexp(t, `\w#\d`, text, "a seat's copy")
	}

	assert.Contains(t, devDoc, "zmina map", "the developer's text points at the map")
	assert.Contains(t, reviewerDoc, "nobody asked for", "the reviewer's text looks for unrequested additions")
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

	notes, err := ref.find("notes")
	require.NoError(t, err)

	out, _, err = skill(t, "notes")
	require.NoError(t, err)
	assert.Equal(t, ref.print(notes), out)

	_, _, err = skill(t, "planner", "tasks")
	require.ErrorContains(t, err, `no topic "planner"`)

	// The overnight comparison is a distinct topic from the planner prompt.
	out, _, err = skill(t, "plan")
	require.NoError(t, err)
	require.Contains(t, out, "## Comparing overnight plans")
	require.NotContains(t, out, "You are the planner.")
}
