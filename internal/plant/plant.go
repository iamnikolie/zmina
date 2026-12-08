// Package plant picks a known defect to plant in a copy of a change under review, and tells whether a review's findings
// name it (auto_review's plant). It is pure: a diff, findings and a random draw in, a plant or a verdict out; no crew, no
// git, no state, no clock.
package plant

import (
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/iamnikolie/zmina/internal/task"
)

// Near is how many lines away from the plant a finding may point and still name it.
const Near = 3

// lineMax is the longest added line a defect is planted in: a longer one is generated or minified, not read.
const lineMax = 300

// Line is one line a diff adds: its file (the path after the change), its number in that file, and its text.
type Line struct {
	File string
	N    int
	Text string
}

// Plant is a defect: in File, line Line reads After instead of Before; Kind names the mutation.
type Plant struct {
	File   string `json:"file"`
	Line   int    `json:"line"`
	Kind   string `json:"kind"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// Where is the plant as a reviewer would cite it: path:line.
func (p Plant) Where() string { return p.File + ":" + strconv.Itoa(p.Line) }

// Added is every line the unified diff adds, in order, with its number in the file after the change. A deleted file, a
// binary one and a path git had to quote add nothing.
func Added(diff string) []Line {
	var (
		out    []Line
		file   string
		n      int
		inHunk bool
	)

	for l := range strings.SplitSeq(diff, "\n") {
		switch {
		case strings.HasPrefix(l, "diff --git "):
			file, inHunk = "", false
		case !inHunk && strings.HasPrefix(l, "+++ "):
			file = newPath(strings.TrimPrefix(l, "+++ "))
		case strings.HasPrefix(l, "@@ "):
			n, inHunk = hunkStart(l), file != ""
			if n == 0 {
				inHunk = false
			}
		case !inHunk:
		case strings.HasPrefix(l, "+"):
			out = append(out, Line{File: file, N: n, Text: strings.TrimSuffix(l[1:], "\r")})
			n++
		case strings.HasPrefix(l, " "), l == "":
			n++
		}
	}

	return out
}

// newPath is the path of a +++ line: b/<path>; empty for /dev/null and a quoted path.
func newPath(s string) string {
	s = strings.TrimSuffix(strings.TrimSuffix(s, "\r"), "\t")
	if s == "/dev/null" || strings.HasPrefix(s, `"`) {
		return ""
	}

	if i := strings.IndexByte(s, '\t'); i >= 0 {
		s = s[:i]
	}

	return strings.TrimPrefix(s, "b/")
}

// hunk is a hunk header: the line the new side starts at.
var hunk = regexp.MustCompile(`^@@ -[0-9]+(?:,[0-9]+)? \+([0-9]+)(?:,[0-9]+)? @@`)

// hunkStart is the first line of the new side of hunk header l; 0 when it does not read.
func hunkStart(l string) int {
	m := hunk.FindStringSubmatch(l)
	if m == nil {
		return 0
	}

	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0
	}

	return n
}

// source are the extensions of the files a defect is planted in: code, not docs or data.
var source = map[string]bool{
	".go": true, ".js": true, ".jsx": true, ".ts": true, ".tsx": true, ".mjs": true, ".cjs": true, ".py": true, ".rb": true,
	".rs": true, ".java": true, ".kt": true, ".swift": true, ".c": true, ".h": true, ".cc": true, ".cpp": true, ".hpp": true,
	".cs": true, ".php": true, ".scala": true, ".dart": true, ".lua": true,
}

// Eligible reports whether file is source a defect may be planted in: code, and no test.
func Eligible(file string) bool {
	if !source[strings.ToLower(path.Ext(file))] {
		return false
	}

	lower := strings.ToLower(file)
	base := path.Base(lower)

	switch {
	case strings.HasSuffix(base, "_test.go"), strings.HasPrefix(base, "test_"), strings.HasSuffix(strings.TrimSuffix(base, path.Ext(base)), "_test"),
		strings.Contains(base, ".test."), strings.Contains(base, ".spec."):
		return false
	}

	for dir := range strings.SplitSeq(path.Dir(lower), "/") {
		switch dir {
		case "test", "tests", "testdata", "__tests__", "spec", "fixtures", "vendor", "node_modules":
			return false
		}
	}

	return true
}

// mutation is one way to plant a defect: where it applies in a line (byte ranges, from find) and what it puts there.
type mutation struct {
	kind string
	re   *regexp.Regexp
	// group is the submatch that is replaced (0: the whole match).
	group int
	to    string
}

// mutations are the defects zmina plants: each changes what the line does and keeps it compiling.
var mutations = []mutation{
	{kind: "lt-to-le", re: regexp.MustCompile(` < `), to: " <= "},
	{kind: "le-to-lt", re: regexp.MustCompile(` <= `), to: " < "},
	{kind: "gt-to-ge", re: regexp.MustCompile(` > `), to: " >= "},
	{kind: "ge-to-gt", re: regexp.MustCompile(` >= `), to: " > "},
	{kind: "eq-to-ne", re: regexp.MustCompile(` == `), to: " != "},
	{kind: "ne-to-eq", re: regexp.MustCompile(` != `), to: " == "},
	{kind: "and-to-or", re: regexp.MustCompile(` && `), to: " || "},
	{kind: "or-to-and", re: regexp.MustCompile(` \|\| `), to: " && "},
	{kind: "true-to-false", re: regexp.MustCompile(`\btrue\b`), to: "false"},
	{kind: "false-to-true", re: regexp.MustCompile(`\bfalse\b`), to: "true"},
	{kind: "plus-to-minus", re: regexp.MustCompile(`[A-Za-z0-9_)\]] ?(\+) ?1\b`), group: 1, to: "-"},
	{kind: "minus-to-plus", re: regexp.MustCompile(`[A-Za-z0-9_)\]] ?(-) ?1\b`), group: 1, to: "+"},
	{kind: "drop-not", re: regexp.MustCompile(`(?:^|[\s(,=])(!)[A-Za-z_(]`), group: 1, to: ""},
}

// candidate is one place a mutation applies: the line, the byte range it replaces, and the mutation.
type candidate struct {
	line       Line
	start, end int
	m          mutation
}

// candidates are every place in lines a defect may be planted: an eligible file, a line that is no comment, outside a
// string and before a line comment.
func candidates(lines []Line) []candidate {
	var out []candidate

	for _, l := range lines {
		if !Eligible(l.File) || len(l.Text) > lineMax || comment(l.Text) {
			continue
		}

		code := codeMask(l.Text)

		for _, m := range mutations {
			for _, loc := range m.re.FindAllStringSubmatchIndex(l.Text, -1) {
				start, end := loc[2*m.group], loc[2*m.group+1]
				if start < 0 || !allCode(code, start, end) {
					continue
				}

				out = append(out, candidate{line: l, start: start, end: end, m: m})
			}
		}
	}

	return out
}

// comment reports whether a line is all comment (or a doc string's line): nothing to plant in.
func comment(text string) bool {
	t := strings.TrimSpace(text)

	for _, p := range []string{"//", "#", "/*", "*", "--", `"""`, "'''"} {
		if strings.HasPrefix(t, p) {
			return true
		}
	}

	return t == ""
}

// codeMask says, for each byte of a line, whether it is code: not inside a string or a rune, nor after a // comment.
func codeMask(text string) []bool {
	mask := make([]bool, len(text))

	var quote byte

	for i := 0; i < len(text); i++ {
		c := text[i]

		switch {
		case quote != 0:
			switch {
			case c == '\\' && quote != '`':
				i++ // the escaped byte is string too
			case c == quote:
				quote = 0
			}

			continue
		case c == '"' || c == '\'' || c == '`':
			quote = c

			continue
		case c == '/' && i+1 < len(text) && text[i+1] == '/':
			return mask
		}

		mask[i] = true
	}

	return mask
}

// allCode reports whether bytes [start, end) of a line are all code.
func allCode(mask []bool, start, end int) bool {
	for i := start; i < end; i++ {
		if !mask[i] {
			return false
		}
	}

	return true
}

// Pick draws one defect to plant among the lines a diff adds; ok is false when none can take one. draw(k) is a random number
// in [0, k).
func Pick(lines []Line, draw func(int) int) (p Plant, ok bool) {
	cs := candidates(lines)
	if len(cs) == 0 {
		return Plant{}, false
	}

	c := cs[draw(len(cs))]

	return Plant{
		File:   c.line.File,
		Line:   c.line.N,
		Kind:   c.m.kind,
		Before: c.line.Text,
		After:  c.line.Text[:c.start] + c.m.to + c.line.Text[c.end:],
	}, true
}

// Apply is content with the plant made: its line, which must read Before, reads After.
func Apply(content string, p Plant) (string, error) {
	lines := strings.SplitAfter(content, "\n")

	if p.Line < 1 || p.Line > len(lines) {
		return "", fmt.Errorf("%s: no line %d", p.File, p.Line)
	}

	l := lines[p.Line-1]
	body := strings.TrimRight(l, "\r\n")

	if body != p.Before {
		return "", fmt.Errorf("%s: line %d is not the line the diff added", p.File, p.Line)
	}

	lines[p.Line-1] = p.After + l[len(body):]

	return strings.Join(lines, ""), nil
}

// Due reports whether the n-th review (from 1) a crew planting one in every is planted: exactly one in each window of every,
// drawn as they come so that the count tells no seat which review it reads: none when taken (one of n's window was planted
// already), else one chance in the reviews left in the window, the last of them sure. A review that could take no plant
// leaves the window open for the next. draw(k) is a random number in [0, k).
func Due(n, every int, taken bool, draw func(int) int) bool {
	if n < 1 || every < 1 || taken {
		return false
	}

	return draw(every-(n-1)%every) == 0
}

// Window is the window of every the n-th review falls in, from 0.
func Window(n, every int) int {
	if n < 1 || every < 1 {
		return 0
	}

	return (n - 1) / every
}

// cite is a path:line a finding points at, or path:line-line.
var cite = regexp.MustCompile(`([A-Za-z0-9_./-]*[A-Za-z0-9_])[:#]L?([0-9]+)(?:[-–]L?([0-9]+))?`)

// Wide is the most lines a cited range may span past its first and still point at the plant: a wider one is about a function
// or a file, not a line.
const Wide = 5

// Catch is how a finding names the plant: its id, how many lines its closest cite is from the plant, and whether it is the
// plant's own finding for sure (Tight).
type Catch struct {
	ID   string
	Dist int
	// Tight: a cite of the plant's line alone, or one within a line of it whose text quotes the operator or word the plant
	// changed. Only a tight catch is taken out of the findings: a loose one is scored but goes to verify like any.
	Tight bool
}

// Caught is the finding that names the plant best: the closest cite within Near of it, a tight one first, the earlier finding
// on a tie; ok is false when none names it.
func Caught(p Plant, findings []task.Finding) (c Catch, ok bool) {
	for _, f := range findings {
		d, tight, named := match(p, f.Text)
		if !named {
			continue
		}

		if !ok || d < c.Dist || d == c.Dist && tight && !c.Tight {
			c, ok = Catch{ID: f.ID, Dist: d, Tight: tight}, true
		}
	}

	return c, ok
}

// Names reports whether text points at the plant: a path:line of its file within Near lines of it, or a range of at most Wide
// lines that comes that near.
func Names(p Plant, text string) bool {
	_, _, ok := match(p, text)

	return ok
}

// match is how near text's closest cite of the plant's file is to it, and whether text names the plant tightly (Catch.Tight);
// ok is false when no cite comes within Near.
func match(p Plant, text string) (dist int, tight, ok bool) {
	quoted := quotes(p, cite.ReplaceAllString(text, " "))

	for _, m := range cite.FindAllStringSubmatch(text, -1) {
		if !samePath(m[1], p.File) {
			continue
		}

		from, err := strconv.Atoi(m[2])
		if err != nil {
			continue
		}

		to := from
		if m[3] != "" {
			if n, err := strconv.Atoi(m[3]); err == nil && n >= from {
				to = n
			}
		}

		if to-from > Wide {
			continue
		}

		d := 0
		switch {
		case p.Line < from:
			d = from - p.Line
		case p.Line > to:
			d = p.Line - to
		}

		if d > Near {
			continue
		}

		t := from == to && d == 0 || d <= 1 && quoted
		if !ok || d < dist || d == dist && t && !tight {
			dist, tight, ok = d, t, true
		}
	}

	return dist, tight, ok
}

// tokens are what each kind of plant changes, as a reviewer would quote it: the work's and the plant's.
var tokens = map[string][]string{
	"lt-to-le": {"<"}, "le-to-lt": {"<="}, "gt-to-ge": {">"}, "ge-to-gt": {">="}, "eq-to-ne": {"==", "!="}, "ne-to-eq": {"!=", "=="},
	"and-to-or": {"&&", "||"}, "or-to-and": {"||", "&&"}, "true-to-false": {"true", "false"}, "false-to-true": {"false", "true"},
	"plus-to-minus": {"+1", "-1"}, "minus-to-plus": {"-1", "+1"}, "drop-not": {"!"},
}

// quotes reports whether text, its cites taken out, quotes what the plant changed (spaces aside): "<" stands in "<=" too.
func quotes(p Plant, text string) bool {
	flat := strings.Join(strings.Fields(text), "")

	for _, tok := range tokens[p.Kind] {
		if strings.Contains(flat, tok) {
			return true
		}
	}

	return false
}

// samePath reports whether cited names file: the same path, or one is the other's tail at a slash (an absolute path, a
// path from the module root, or the base name alone).
func samePath(cited, file string) bool {
	cited = strings.TrimPrefix(strings.TrimPrefix(cited, "./"), "b/")

	return cited == file || strings.HasSuffix(cited, "/"+file) || strings.HasSuffix(file, "/"+cited)
}
