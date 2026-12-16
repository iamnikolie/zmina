package screenview

import (
	"strconv"
	"strings"

	"github.com/iamnikolie/zmina/internal/screenrules"
)

// ActiveDialog reads the question dialog at the bottom of the screen: the last place the question starts, its whole
// text from there, and the numbered rows under it in order. ok is false when that question is not the active one.
func (r Reader) ActiveDialog(screen, question string) ([]DialogOption, bool) {
	flat := func(t string) string { return strings.Join(strings.Fields(t), " ") }
	q := flat(question)
	head := []rune(q)
	if len(head) > 20 {
		head = head[:20]
	}
	// The question's text is read without the dialog's frame; its rows are read as drawn: a row inside a box (another
	// dialog's) is not one of this dialog's.
	raw, lines := strings.Split(screen, "\n"), r.DialogLines(screen)
	at := -1
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.Contains(flat(lines[i]), string(head)) {
			at = i
			break
		}
	}
	if q == "" || at < 0 || !strings.Contains(flat(strings.Join(lines[at:], " ")), q) {
		return nil, false
	}
	var out []DialogOption
	current := 0
	for _, l := range raw[at:] {
		hit, ok := r.Table().Test(screenrules.Claude, screenrules.ChatRow, l)
		if !ok {
			continue
		}

		m := hit.Sub
		n, _ := strconv.Atoi(m[2])
		if n == 1 && len(out) > 0 {
			return nil, false // numbering starts again: another dialog below this text, the active one is not it
		}
		if n != len(out)+1 {
			continue // a number in the question's own text, not a row
		}
		out = append(out, DialogOption{N: n, Label: flat(m[4]), Ticked: m[3] == "✔", Current: m[1] != ""})
		if m[1] != "" {
			current++
		}
	}
	// The active dialog has its cursor on exactly one of its rows; text that only looks like one has none.
	return out, len(out) > 0 && current == 1
}

// DialogLines are the screen's lines without the dialog's frame, so a question wrapped inside it reads as its words;
// one line for each of the screen's, in order.
func (r Reader) DialogLines(screen string) []string {
	lines := strings.Split(screen, "\n")
	for i, l := range lines {
		lines[i] = r.Table().Strip(screenrules.Claude, screenrules.ChatFrame, l)
	}
	return lines
}

// OnScreen reports whether the screen shows the whole question and every one of its options, line breaks and runs
// of spaces aside: another question that starts alike is not this one.
func (r Reader) OnScreen(screen, want string, options ...string) bool {
	flat := func(t string) string { return strings.Join(strings.Fields(t), " ") }
	s, w := flat(strings.Join(r.DialogLines(screen), "\n")), flat(want)
	if w == "" || !strings.Contains(s, w) {
		return false
	}
	for _, o := range options {
		if !strings.Contains(s, flat(o)) {
			return false
		}
	}
	return true
}

// CompactScreen is a captured screen without what carries no words: trailing spaces, blank lines, rules, and the
// footer under the input line (path, model, mode). The input line itself stays, with a draft when there is one.
// The last n lines are kept. The footer is cut only when it is recognised as such (footerAt); anything else under
// the input box — a dialog, boxed or not, an option list, any text — keeps the whole screen: a few lines too many
// cost a few tokens, a lost dialog costs the reader the question it has to answer.
func (r Reader) CompactScreen(text string, n int) string {
	lines := strings.Split(text, "\n")
	if end := r.FooterAt(lines); end >= 0 {
		lines = lines[:end]
	}

	var out []string

	for _, l := range lines {
		l = strings.TrimRight(l, " \t")
		if strings.TrimSpace(l) == "" || IsRule(l) {
			continue
		}

		out = append(out, l)
	}

	if len(out) > n {
		out = out[len(out)-n:]
	}

	return strings.Join(out, "\n")
}

// FooterAt is the index of the rule under Claude Code's input box when that box is the last block on the screen and
// only its own footer follows; -1 otherwise, and then nothing is cut. Read from the bottom up: blank lines, then
// footer lines (isFooterLine; the first under the rule may be the status line), then the closing rule, then the
// input line with its draft, then the opening rule. Any line that does not fit, or an input line that reads as a
// dialog's option, and it is not the input box.
func (r Reader) FooterAt(lines []string) int {
	i := len(lines) - 1
	for i >= 0 && strings.TrimSpace(lines[i]) == "" {
		i--
	}

	footer := i
	for i >= 0 && !IsRule(lines[i]) {
		i--
	}

	if i < 0 {
		return -1
	}

	closing := i
	for k := closing + 1; k <= footer; k++ {
		if !r.IsFooterLine(lines[k], k == closing+1) {
			return -1
		}
	}

	// The box: from the opening rule down to the closing one, the ❯ line first, then a draft's further lines.
	i = closing - 1
	for i >= 0 && !IsRule(lines[i]) {
		i--
	}

	if i < 0 {
		return -1
	}

	body := lines[i+1 : closing]
	for len(body) > 0 && strings.TrimSpace(body[0]) == "" {
		body = body[1:]
	}

	if len(body) == 0 || !strings.HasPrefix(body[0], "❯") || r.IsOptionLine(body[0]) {
		return -1
	}

	for _, l := range body[1:] {
		if r.IsOptionLine(l) || strings.ContainsAny(l, "❯│┃") {
			return -1
		}
	}

	return closing
}

// IsOptionLine is a line that reads as a dialog's option: a number and a dot or bracket, maybe behind a cursor or a box
// (claude.peek.option-line).
func (r Reader) IsOptionLine(l string) bool {
	_, ok := r.Table().Test(screenrules.Claude, screenrules.FooterOption, l)

	return ok
}

// IsFooterLine is a line Claude Code draws under its input box: indented, no box or cursor in it, and either one of
// its hint lines (claude.peek.hint-*) or — right under the rule — a status line (a path or a [model] in it).
func (r Reader) IsFooterLine(l string, first bool) bool {
	if strings.TrimSpace(l) == "" {
		return true
	}

	if !strings.HasPrefix(l, "  ") || strings.ContainsAny(l, "❯│┃╭╰") || r.IsOptionLine(l) {
		return false
	}

	rules := r.Table()

	if _, ok := rules.Test(screenrules.Claude, screenrules.FooterHint, l); ok {
		return true
	}

	if !first {
		return false
	}

	t := strings.TrimSpace(l)

	if _, ok := rules.Test(screenrules.Claude, screenrules.FooterPath, t); ok {
		return true
	}

	_, ok := rules.Test(screenrules.Claude, screenrules.FooterModel, t)

	return ok
}

// Reader reads peek's footer and the browser chat's dialogs by one table of screen rules: the crew's own, which its
// shift carries (shift.ScreenRules). It is built where a shift is at hand, never from a table kept for the process, so that
// one process serving several crews reads each crew's panes by that crew's rules.
type Reader struct{ Rules *screenrules.Table }

// Table is the rules read by; the embedded ones for a reader with none (what the golden tests build).
func (r Reader) Table() *screenrules.Table {
	if r.Rules != nil {
		return r.Rules
	}

	return screenrules.Default()
}

// DialogOption is a numbered row of the active question dialog: its number, label and, for ticks, whether ticked.
type DialogOption struct {
	N       int
	Label   string
	Ticked  bool
	Current bool
}

// IsRule is a line drawn rather than written: mostly box-drawing dashes, perhaps with a label in it (── name ──).
func IsRule(l string) bool {
	box, other := 0, 0

	for _, r := range l {
		switch {
		case r == '─' || r == '━' || r == '═' || r == '╌' || r == '┄':
			box++
		case r != ' ':
			other++
		}
	}

	return box >= 3 && box >= 2*other
}

// DialogMatches reports whether the active dialog's rows are the part's options, in order, by number.
func DialogMatches(rows []DialogOption, labels []string) bool {
	if len(rows) < len(labels) {
		return false
	}
	for i, l := range labels {
		if rows[i].Label != strings.Join(strings.Fields(l), " ") {
			return false
		}
	}
	return true
}
