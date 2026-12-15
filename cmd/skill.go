package cmd

import (
	"embed"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"
)

// skillFiles are the agent reference, one file a section (skill_<order>_<topic>.md, the intro first): two changes to different
// sections never touch one file, so they never conflict.
//
//go:embed skill_*.md
var skillFiles embed.FS

// skillDoc is the whole reference: the files joined in their names' order.
var skillDoc = joinSkill(skillFiles)

// joinSkill is the files of fsys joined in their names' order (ReadDir sorts them).
func joinSkill(fsys embed.FS) string {
	entries, err := fsys.ReadDir(".")
	if err != nil {
		panic("zmina: the embedded reference: " + err.Error())
	}

	var b strings.Builder

	for _, e := range entries {
		raw, err := fsys.ReadFile(e.Name())
		if err != nil {
			panic("zmina: the embedded reference: " + err.Error())
		}

		b.Write(raw)
	}

	return b.String()
}

// plannerDoc is the planner's role text: crew-neutral, printed whole by zmina skill planner.
//
//go:embed planner.md
var plannerDoc string

// devDoc is the developer's role text: crew-neutral, printed whole by zmina skill dev.
//
//go:embed dev.md
var devDoc string

// reviewerDoc is the reviewer's role text: crew-neutral, printed whole by zmina skill reviewer.
//
//go:embed reviewer.md
var reviewerDoc string

// roleDocs are the role texts zmina ships, by the builtin: name a role runs them by (crew.Builtins).
var roleDocs = map[string]*string{"planner": &plannerDoc, "dev": &devDoc, "reviewer": &reviewerDoc}

// skillCap is the most characters one print of the reference may have: a tool result is cut near 30k characters
// (Claude Code's default), and a role that reads a cut reference does not know what it missed.
const skillCap = 25000

func init() { register(groupSetup, (*app).skillCommand) }

func (a *app) skillCommand() *cobra.Command {
	var page int

	cmd := &cobra.Command{
		Use:   "skill [topic...]",
		Short: "Print the agent reference: its topics, one topic, or all of it; planner, dev or reviewer prints that role's text",
		Long: `Print the agent reference for this CLI. With no topic: a short introduction and the list of topics (the
dispatcher's section is "for-the-dispatcher"). With topics: those sections (a topic is matched by its name or a word
of it, "task" finds "tasks"). A topic longer than one tool result holds (25k characters) prints in pages, cut between
paragraphs: every page but the last ends with the line (continued: zmina skill <topic> --page 2 of 3), and --page N
prints page N (with several topics, page N of each). "all" prints the whole reference, over 800k characters: pipe it
(zmina skill all | grep -n word), a tool result is cut near 30k. "planner", "dev" or "reviewer" alone prints that
built-in role's text that ships with zmina, whole.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.printSkill(parseSkill(skillDoc), args, page, cmd.Flags().Changed("page"))
		},
	}

	cmd.Flags().IntVar(&page, "page", 1, "print this page of a topic that is longer than one tool result (its first page ends with the line naming the next)")

	return cmd
}

// printSkill is zmina skill: the front with no topic, the whole reference or a built-in role's text for those words alone,
// else each topic named, page `page` of it (the first unless asked, paged is true when it was asked).
func (a *app) printSkill(doc skillRef, args []string, page int, paged bool) error {
	if page < 1 {
		return fmt.Errorf("--page counts from 1: zmina skill <topic> --page 2")
	}

	if len(args) == 0 {
		if paged {
			return fmt.Errorf("--page needs a topic: zmina skill <topic> --page %d", page)
		}

		fmt.Fprint(a.out, doc.front())

		return nil
	}

	if len(args) == 1 && strings.EqualFold(args[0], "all") {
		if paged {
			return fmt.Errorf("zmina skill all has no pages: pipe it, zmina skill all | grep -n <word>")
		}

		fmt.Fprint(a.out, skillDoc)

		return nil
	}

	if len(args) == 1 {
		if text, ok := roleDocs[strings.ToLower(args[0])]; ok {
			if paged {
				return fmt.Errorf("zmina skill %s prints whole and has no pages: drop --page", strings.ToLower(args[0]))
			}

			fmt.Fprint(a.out, *text)

			return nil
		}
	}

	var out strings.Builder

	for _, arg := range args {
		t, err := doc.find(arg)
		if err != nil {
			return err
		}

		pages := doc.pages(t)

		switch {
		case page <= len(pages):
			out.WriteString(pages[page-1])
		case len(pages) == 1:
			return fmt.Errorf("topic %s has one page: zmina skill %s prints it", t.Key, t.Key)
		default:
			return fmt.Errorf("topic %s has %d pages, not %d: zmina skill %s --page %d is the last", t.Key, len(pages), page, t.Key, len(pages))
		}
	}

	if n := utf8.RuneCountInString(out.String()); n > skillCap {
		fmt.Fprintf(a.err, "zmina: %dk characters; a tool result is cut near 30k: ask for fewer topics at once\n", n/1000)
	}

	_, err := io.WriteString(a.out, out.String())

	return err
}

// skillTopic is one `##` or `###` section of the reference.
type skillTopic struct {
	Key, Heading string
	Level        int
	// Text is the heading line through the line before the next heading of the same or a higher level.
	Text string
	// Own is the heading line through the line before its first subsection (all of Text when it has none).
	Own  string
	Subs []int
}

type skillRef struct {
	Intro  string
	Topics []skillTopic
}

var skillKeyCut = regexp.MustCompile(`[^a-z0-9]+`)

// skillKey names a heading: the words before " — " or ":", lower case, without a leading "the", joined by dashes.
func skillKey(heading string) string {
	h := heading
	if i := strings.Index(h, " — "); i >= 0 {
		h = h[:i]
	}

	if i := strings.Index(h, ":"); i >= 0 {
		h = h[:i]
	}

	h = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(h)), "the ")

	return strings.Trim(skillKeyCut.ReplaceAllString(h, "-"), "-")
}

// Markdown boundaries as CommonMark draws them: a fence opens with three or more backticks or tildes indented at
// most three spaces (a backtick fence's info string has no backtick) and closes with a run of the same character at
// least as long and nothing after it; an ATX heading is indented at most three spaces, its hashes followed by a space
// or a tab, an optional closing run of hashes dropped.
var (
	skillFenceOpen  = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})(.*)$")
	skillFenceClose = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})[ \t]*$")
	skillHeading    = regexp.MustCompile(`^ {0,3}(#{2,3})[ \t]+(.*?)(?:[ \t]+#+)?[ \t]*$`)
)

// parseSkill splits the reference at its `##` and `###` headings. Lines inside code fences are never headings.
func parseSkill(doc string) skillRef {
	type mark struct {
		at, level int
		heading   string
	}

	var marks []mark

	fence, at := "", 0

	for _, line := range strings.SplitAfter(doc, "\n") {
		trimmed := strings.TrimRight(line, "\r\n")

		switch {
		case fence != "":
			if m := skillFenceClose.FindStringSubmatch(trimmed); m != nil && m[1][0] == fence[0] && len(m[1]) >= len(fence) {
				fence = ""
			}
		case skillFenceOpen.MatchString(trimmed):
			m := skillFenceOpen.FindStringSubmatch(trimmed)
			if m[1][0] != '`' || !strings.Contains(m[2], "`") {
				fence = m[1]
			}
		default:
			if m := skillHeading.FindStringSubmatch(trimmed); m != nil && m[2] != "" {
				marks = append(marks, mark{at, len(m[1]), m[2]})
			}
		}

		at += len(line)
	}

	ref := skillRef{Intro: doc}
	if len(marks) > 0 {
		ref.Intro = doc[:marks[0].at]
	}

	parent := -1

	for i, m := range marks {
		end, own := len(doc), len(doc)

		for _, n := range marks[i+1:] {
			if own == len(doc) {
				own = n.at
			}

			if n.level <= m.level {
				end = n.at

				break
			}
		}

		own = min(own, end)
		t := skillTopic{Key: skillKey(m.heading), Heading: m.heading, Level: m.level, Text: doc[m.at:end], Own: doc[m.at:own]}

		if m.level == 2 {
			parent = len(ref.Topics)
		} else if parent >= 0 {
			ref.Topics[parent].Subs = append(ref.Topics[parent].Subs, len(ref.Topics))
		}

		ref.Topics = append(ref.Topics, t)
	}

	return ref
}

// find matches a topic by its key, else by a word of its key that starts with what was asked.
func (r skillRef) find(asked string) (skillTopic, error) {
	want := skillKey(asked)

	var hits []skillTopic

	for _, t := range r.Topics {
		if t.Key == want {
			return t, nil
		}

		for _, w := range strings.Split(t.Key, "-") {
			if want != "" && !strings.Contains(want, "-") && strings.HasPrefix(w, want) {
				hits = append(hits, t)

				break
			}
		}
	}

	if prefix := r.keyPrefix(want); len(hits) == 0 && prefix != nil {
		hits = prefix
	}

	// A word that names one whole section and some of its parts means the section: "task" is tasks.
	if len(hits) > 1 {
		var top []skillTopic

		for _, t := range hits {
			if t.Level == 2 {
				top = append(top, t)
			}
		}

		if len(top) == 1 {
			hits = top
		}
	}

	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		return skillTopic{}, fmt.Errorf("no topic %q in the reference: zmina skill lists them", asked)
	default:
		keys := make([]string, len(hits))
		for i, t := range hits {
			keys[i] = t.Key
		}

		return skillTopic{}, fmt.Errorf("topic %q matches %s: name one", asked, strings.Join(keys, ", "))
	}
}

// keyPrefix is every topic whose key starts with want, for a multi-word ask such as "crew-f".
func (r skillRef) keyPrefix(want string) []skillTopic {
	if want == "" {
		return nil
	}

	var hits []skillTopic

	for _, t := range r.Topics {
		if strings.HasPrefix(t.Key, want) {
			hits = append(hits, t)
		}
	}

	return hits
}

// print is a topic whole, or, when that is over skillCap, its own text and the list of its subsections.
func (r skillRef) print(t skillTopic) string {
	if utf8.RuneCountInString(t.Text) <= skillCap || len(t.Subs) == 0 {
		return t.Text
	}

	var b strings.Builder

	b.WriteString(t.Own)
	fmt.Fprintf(&b, "This section goes on in %d parts, each printed with zmina skill <part>:\n\n", len(t.Subs))

	for _, i := range t.Subs {
		fmt.Fprintf(&b, "- `%s`: %s\n", r.Topics[i].Key, r.Topics[i].Heading)
	}

	b.WriteString("\n")

	return b.String()
}

// pages is what print gives for t, in pages of at most skillCap characters: one page, the text as it is, when it fits.
func (r skillRef) pages(t skillTopic) []string {
	return skillPages(r.print(t), t.Key, skillCap)
}

// skillContinued is the line that ends a page another follows: it names the topic and the next page.
func skillContinued(key string, next, of int) string {
	return fmt.Sprintf("(continued: zmina skill %s --page %d of %d)\n", key, next, of)
}

// skillPages cuts text into pages of at most limit characters, each but the last ending with its skillContinued line.
// A page ends at a paragraph boundary: after a blank line outside a code fence, and not between two rows of a table or
// right after a heading. Leaving off each page's last line gives the text back whole (a text with a block longer than a page
// gets a line break at a cut inside a line).
func skillPages(text, key string, limit int) []string {
	if utf8.RuneCountInString(text) <= limit {
		return []string{text}
	}

	// A page another follows keeps room for the longest line that ends it, and for the line break before it when the
	// page was cut inside a line.
	room := limit - utf8.RuneCountInString(skillContinued(key, 999, 999)) - 1

	var pages []string

	for utf8.RuneCountInString(text) > limit {
		cut := skillCut(text, room)
		pages = append(pages, text[:cut])
		text = text[cut:]
	}

	pages = append(pages, text)

	for i := range len(pages) - 1 {
		if !strings.HasSuffix(pages[i], "\n") {
			pages[i] += "\n"
		}

		pages[i] += skillContinued(key, i+2, len(pages))
	}

	return pages
}

// Fences as skillPages sees them: indented any depth, since a list item holds one. A fence line the reference does not
// draw (an indented code block that shows one) only keeps a page from ending there.
var (
	skillPageFenceOpen  = regexp.MustCompile("^\\s*(`{3,}|~{3,})(.*)$")
	skillPageFenceClose = regexp.MustCompile("^\\s*(`{3,}|~{3,})\\s*$")
)

// skillCut is the byte offset at which text is cut for a page of at most room characters: the start of the last
// paragraph that begins within them. A text with no paragraph boundary that fits is cut at its last line start that does,
// and one line longer than a page where the page is full.
func skillCut(text string, room int) int {
	var (
		fence     string
		prev      string
		prevBlank bool
		line      int
		at, runes int
	)

	best := 0

	for _, l := range strings.SplitAfter(text, "\n") {
		if runes > room {
			break
		}

		trimmed := strings.TrimRight(l, "\r\n")
		blank := strings.TrimSpace(trimmed) == ""

		if at > 0 {
			line = at

			rows := strings.HasPrefix(strings.TrimSpace(prev), "|") && strings.HasPrefix(strings.TrimSpace(trimmed), "|")
			if fence == "" && prevBlank && !blank && !rows && !strings.HasPrefix(strings.TrimSpace(prev), "#") {
				best = at
			}
		}

		switch {
		case fence != "":
			if m := skillPageFenceClose.FindStringSubmatch(trimmed); m != nil && m[1][0] == fence[0] && len(m[1]) >= len(fence) {
				fence = ""
			}
		default:
			if m := skillPageFenceOpen.FindStringSubmatch(trimmed); m != nil && (m[1][0] != '`' || !strings.Contains(m[2], "`")) {
				fence = m[1]
			}
		}

		prevBlank = blank
		if !blank {
			prev = trimmed
		}

		at += len(l)
		runes += utf8.RuneCountInString(l)
	}

	switch {
	case best > 0:
		return best
	case line > 0:
		return line
	}

	// One line longer than the room: cut it.
	n := 0
	for i := range text {
		if n == max(room, 1) {
			return i
		}

		n++
	}

	return len(text)
}

// skillSize is a topic's length as the index shows it, in thousands of characters.
func skillSize(text string) string {
	n := utf8.RuneCountInString(text)
	if n < 1000 {
		return "<1k"
	}

	return fmt.Sprintf("%dk", (n+500)/1000)
}

// front is what zmina skill prints with no topic: the introduction and the index of the sections, about 3.5k
// characters (every Codex seat prints it first each session, so it is an index and not a section). A part of a section
// is not listed: its section names it, and a word of it finds it.
func (r skillRef) front() string {
	var b strings.Builder

	b.WriteString(r.Intro)
	b.WriteString("## Topics\n\n")

	for _, t := range r.Topics {
		if t.Level == 2 {
			fmt.Fprintf(&b, "- `%s` (%s): %s\n", t.Key, skillSize(t.Text), t.Heading)
		}
	}

	return b.String()
}
