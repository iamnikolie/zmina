// Package findings reads the findings out of a review that rejected, and the verdicts a verifier gives them
// (auto_review's verify). It is pure: text and JSON in, findings and verdicts out; no crew, no state, no clock.
package findings

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/iamnikolie/zmina/internal/task"
)

// Max is the most findings a review may have and be verified; TextMax how much of one finding is kept; WhyMax how much
// of a verifier's why.
const (
	Max     = 20
	TextMax = 1000
	WhyMax  = 300
)

// header is the line a finding starts on: F1 at the start of a line (after a list mark, in bold or not), then a dash, a
// colon, a dot or a bracket: `F1 — major — a.go:12. text`, `- **F2**: text`, `F3) text`.
var header = regexp.MustCompile(`(?m)^[ \t]*(?:[-*][ \t]+)?(?:\*\*)?F([0-9]{1,2})(?:\*\*)?[ \t]*(?:—|–|-|:|\.|\))`)

// class is the mark a reviewer puts after a finding's severity on its F line: [security], [data-loss], [build].
var class = regexp.MustCompile(`(?i)\[(security|data[- ]?loss|build)\]`)

// evidence is what a verdict of unconfirmed or fixed names at the head: a path:line, or a command in backticks.
var evidence = regexp.MustCompile("[A-Za-z0-9_][A-Za-z0-9_./-]*:[0-9]+|`[^`]+`")

// Evidence reports whether a verifier's why names what at the head shows its verdict: a path:line or a command in backticks.
func Evidence(why string) bool { return evidence.MatchString(why) }

// classOf is the class a finding's F line marks it with, empty when none.
func classOf(text string) string {
	line, _, _ := strings.Cut(text, "\n")

	m := class.FindStringSubmatch(line)
	if m == nil {
		return ""
	}

	switch c := strings.ToLower(m[1]); {
	case strings.HasPrefix(c, "data"):
		return task.ClassDataLoss
	default:
		return c
	}
}

// severity is the word a reviewer gives a finding right after its F mark: `F1 — major — a.go:12. …`, `F2 — [minor] a.go:3. …`.
var severity = regexp.MustCompile(`(?i)^[ \t*_\[(]*(blocker|major|minor)\b`)

// where is the place a finding names: a path:line, a line range (a.go:12-20) or a column (a.go:12:5).
var where = regexp.MustCompile(`[A-Za-z0-9_][A-Za-z0-9_./-]*:[0-9]+(?:[-–:][0-9]+)?`)

// ErrSplit is the error that says the findings could not be split: they go to the author as the reviewer wrote them.
var ErrSplit = errors.New("findings not split")

// ErrNone is ErrSplit when the text has no F line at all: a review with no findings, not a malformed one.
var ErrNone = fmt.Errorf("%w: no F1 line", ErrSplit)

// Split is the findings of a review in the parts of its text (its result's sections in order, or its note), in the order
// they come: each runs from its F line to the next one or the end of its part. It is ErrSplit when there is none, an id
// comes twice, or there are more than Max.
func Split(parts ...string) ([]task.Finding, error) {
	var out []task.Finding

	seen := map[string]bool{}

	for _, text := range parts {
		locs := header.FindAllStringSubmatchIndex(text, -1)

		for i, loc := range locs {
			n, _ := strconv.Atoi(text[loc[2]:loc[3]])
			id := "F" + strconv.Itoa(n)

			if seen[id] {
				return nil, fmt.Errorf("%w: %s comes twice", ErrSplit, id)
			}

			seen[id] = true

			end := len(text)
			if i+1 < len(locs) {
				end = locs[i+1][0]
			}

			body := strings.TrimSpace(text[loc[0]:end])
			out = append(out, task.Finding{ID: id, Class: classOf(body), Text: cut(body, TextMax)})
		}
	}

	switch {
	case len(out) == 0:
		return nil, ErrNone
	case len(out) > Max:
		return nil, fmt.Errorf("%w: %d findings, more than %d", ErrSplit, len(out), Max)
	}

	return out, nil
}

// Minor is a finding whose F line gives the severity minor, as a parked list keeps it: where it is, the class the reviewer
// marked it with, and what it says in one line.
type Minor struct {
	ID    string
	Class string
	// Where is the path:line the finding names, empty when it names none.
	Where string
	// Text is what the finding says, one line, without its F mark, severity, class and place; at most TextMax bytes.
	Text string
}

// lead is what stands between the marks of an F line: dashes, colons, dots, brackets, the stars of a bold word.
const lead = " \t\r\n—–-:.,;)]*_"

// Minors are the findings of found marked minor on their F line, in their order: a finding of another severity, or with
// none, is not one, whatever its text says.
func Minors(found []task.Finding) []Minor {
	var out []Minor

	for _, f := range found {
		loc := header.FindStringIndex(f.Text)
		if loc == nil {
			continue
		}

		rest := f.Text[loc[1]:]

		m := severity.FindStringSubmatchIndex(rest)
		if m == nil || !strings.EqualFold(rest[m[2]:m[3]], "minor") {
			continue
		}

		rest = strings.TrimLeft(rest[m[1]:], lead)
		if c := class.FindStringIndex(rest); c != nil && c[0] == 0 {
			rest = strings.TrimLeft(rest[c[1]:], lead)
		}

		line, _, _ := strings.Cut(rest, "\n")
		at := where.FindString(line)

		for _, quoted := range []string{"`" + at + "`", at} {
			if at != "" && strings.HasPrefix(rest, quoted) {
				rest = strings.TrimLeft(rest[len(quoted):], lead)

				break
			}
		}

		out = append(out, Minor{ID: f.ID, Class: f.Class, Where: at, Text: strings.Join(strings.Fields(rest), " ")})
	}

	return out
}

// MinorForm is the line a reviewer writes for each minor finding of an accept, so that zmina parks it: Minors reads it.
const MinorForm = "F<n> — minor — <file:line> — <text>"

// countedMinors is a count of minor findings the text gives, `1 minor deferred`, `3 minor findings`; wordedMinors is the words with
// none: `minor deferred`, `minor findings deferred`, `deferred minors`.
var (
	countedMinors = regexp.MustCompile(`(?i)\b([0-9]+)\s+minors?\s+(?:deferred|findings?)\b`)
	wordedMinors  = regexp.MustCompile(`(?i)\bminors?\s+(?:findings?\s+)?deferred\b|\bdeferred\s+(?:[0-9]+\s+)?minors?\b`)
	negated       = regexp.MustCompile(`(?i)\b(?:no|zero|without|not)\s+$`)
)

// NamesMinors reports whether the text of a review (its result's sections, its note) says that minor findings were deferred, as
// `1 minor deferred: the comment lags the code` or `minor deferred`, with no way to tell which: a count of 0 and a phrase after
// "no" or "without" say there are none. It is for a review whose Minors are empty, to tell the reviewer the form (MinorForm).
func NamesMinors(texts ...string) bool {
	for _, text := range texts {
		for _, m := range countedMinors.FindAllStringSubmatch(text, -1) {
			if n, err := strconv.Atoi(m[1]); err != nil || n > 0 {
				return true
			}
		}

		for _, loc := range wordedMinors.FindAllStringIndex(text, -1) {
			if !negated.MatchString(text[:loc[0]]) {
				return true
			}
		}
	}

	return false
}

// Line is the minor as one line of a list, bulleted, about task id: `- T-12 a.go:12 [security] — The lock is taken twice.`
func (m Minor) Line(id string) string {
	line := "- " + id

	if m.Where != "" {
		line += " " + m.Where
	}

	if m.Class != "" {
		line += " [" + m.Class + "]"
	}

	if m.Text != "" {
		line += " — " + m.Text
	}

	return line
}

// Verdicts reads a verifier's JSON, [{"id":"F1","verdict":"confirmed","why":"…"}, …], against the findings it was given:
// one verdict for each, no other id, a verdict of task.FindingVerdicts, and a why for every one that is not confirmed.
// They come back in the order of the findings.
func Verdicts(raw []byte, of []task.Finding) ([]task.FindingVerdict, error) {
	var in []task.FindingVerdict
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, fmt.Errorf(`--findings is a JSON list, [{"id":"F1","verdict":"confirmed","why":"…"}]: %w`, err)
	}

	byID := map[string]task.FindingVerdict{}

	for _, v := range in {
		v.ID, v.Verdict, v.Why = strings.ToUpper(strings.TrimSpace(v.ID)), strings.ToLower(strings.TrimSpace(v.Verdict)), cut(strings.TrimSpace(v.Why), WhyMax)

		switch {
		case !slices.ContainsFunc(of, func(f task.Finding) bool { return f.ID == v.ID }):
			return nil, fmt.Errorf("--findings: %q is no finding of this verify (%s)", v.ID, strings.Join(IDs(of), ", "))
		case byID[v.ID].ID != "":
			return nil, fmt.Errorf("--findings: %s has two verdicts", v.ID)
		case !slices.Contains(task.FindingVerdicts, v.Verdict):
			return nil, fmt.Errorf("--findings: %s: the verdict is one of %s, not %q", v.ID, strings.Join(task.FindingVerdicts, ", "), v.Verdict)
		case v.Verdict != task.FindingConfirmed && v.Why == "":
			return nil, fmt.Errorf("--findings: %s is %s: say why", v.ID, v.Verdict)
		}

		byID[v.ID] = v
	}

	out := make([]task.FindingVerdict, 0, len(of))

	var missing []string

	for _, f := range of {
		v, ok := byID[f.ID]
		if !ok {
			missing = append(missing, f.ID)

			continue
		}

		out = append(out, v)
	}

	if len(missing) > 0 {
		return nil, fmt.Errorf("--findings: no verdict on %s: one for every finding", strings.Join(missing, ", "))
	}

	return out, nil
}

// Outcome splits the findings by their verdicts: the ones that reach the author and the verdicts of the rest, which are held
// back. Sent are the confirmed ones, a finding with no verdict (what is not verified is not held back), and two the verifier did
// not confirm, which kept says why: one the reviewer marked with a class (security, data loss, a broken build: it reaches the
// author whatever the verdict), and one whose unconfirmed or fixed names nothing at the head that shows it (Evidence): it counts
// as confirmed. The guard is here, not at the close: the verdict is kept as the verifier gave it, and what it weighs is decided
// with the outcome.
func Outcome(of []task.Finding, verdicts []task.FindingVerdict) (sent []task.Finding, held []task.FindingVerdict, kept []task.KeptFinding) {
	byID := map[string]task.FindingVerdict{}
	for _, v := range verdicts {
		byID[v.ID] = v
	}

	for _, f := range of {
		v, ok := byID[f.ID]

		switch {
		case !ok || v.Verdict == task.FindingConfirmed:
			sent = append(sent, f)
		case f.Class != "":
			sent = append(sent, f)
			kept = append(kept, task.KeptFinding{ID: v.ID, Verdict: v.Verdict, Why: v.Why, Because: f.Class})
		case (v.Verdict == task.FindingUnconfirmed || v.Verdict == task.FindingFixed) && !Evidence(v.Why):
			sent = append(sent, f)
			kept = append(kept, task.KeptFinding{ID: v.ID, Verdict: v.Verdict, Why: v.Why, Because: task.KeptNoEvidence})
		default:
			held = append(held, v)
		}
	}

	return sent, held, kept
}

// Counts is the held-back verdicts counted by kind, in the order of task.FindingVerdicts: "unconfirmed 2, fixed 1".
func Counts(held []task.FindingVerdict) string {
	var parts []string

	for _, kind := range task.FindingVerdicts {
		n := 0

		for _, v := range held {
			if v.Verdict == kind {
				n++
			}
		}

		if n > 0 {
			parts = append(parts, kind+" "+strconv.Itoa(n))
		}
	}

	return strings.Join(parts, ", ")
}

// IDs is the ids of the findings, in order.
func IDs(of []task.Finding) []string {
	out := make([]string, 0, len(of))
	for _, f := range of {
		out = append(out, f.ID)
	}

	return out
}

// cut keeps the first n bytes of s on a rune boundary, with … when it cut.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}

	s = s[:n]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}

	return s + "…"
}
