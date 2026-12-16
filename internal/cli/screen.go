package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/iamnikolie/zmina/internal/shift"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/screenrules"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/txt"
)

// Reading a role's screen: the reader and the crew's own screen rules.

// ActiveDialog reads the question dialog at the bottom of the screen: the last place the question starts, its whole
// text from there, and the numbered rows under it in order. ok is false when that question is not the active one.
func (r ScreenReader) ActiveDialog(screen, question string) ([]DialogOption, bool) {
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
func (r ScreenReader) DialogLines(screen string) []string {
	lines := strings.Split(screen, "\n")
	for i, l := range lines {
		lines[i] = r.Table().Strip(screenrules.Claude, screenrules.ChatFrame, l)
	}
	return lines
}

// OnScreen reports whether the screen shows the whole question and every one of its options, line breaks and runs
// of spaces aside: another question that starts alike is not this one.
func (r ScreenReader) OnScreen(screen, want string, options ...string) bool {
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
func (r ScreenReader) CompactScreen(text string, n int) string {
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
func (r ScreenReader) FooterAt(lines []string) int {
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
func (r ScreenReader) IsOptionLine(l string) bool {
	_, ok := r.Table().Test(screenrules.Claude, screenrules.FooterOption, l)

	return ok
}

// IsFooterLine is a line Claude Code draws under its input box: indented, no box or cursor in it, and either one of
// its hint lines (claude.peek.hint-*) or — right under the rule — a status line (a path or a [model] in it).
func (r ScreenReader) IsFooterLine(l string, first bool) bool {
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

// ScreenReader reads peek's footer and the browser chat's dialogs by one table of screen rules: the crew's own, which its
// shift carries (shift.ScreenRules). It is built where a shift is at hand, never from a table kept for the process, so that
// one process serving several crews reads each crew's panes by that crew's rules.
type ScreenReader struct{ Rules *screenrules.Table }

// Table is the rules read by; the embedded ones for a reader with none (what the golden tests build).
func (r ScreenReader) Table() *screenrules.Table {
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

// ScreenRulesTold is the refusals already told in this process, by file and reason.
var ScreenRulesTold sync.Map

// screenRulesEvery is how often one reason is put in the event log: the ticker is a new process every beat, and a file that stays
// wrong would be an event a minute.
const screenRulesEvery = 24 * time.Hour

// ScreenRulesEvent is the event a refused screen-rules.yaml leaves in the log.
const ScreenRulesEvent = "screen-rules-refused"

// PrintableLine is a text as one line of printable characters: control, format and bidirectional characters gone and white
// space folded. A reason that came out of a file or a path is printed to a terminal, where such a character is a command.
func PrintableLine(s string) string { return strings.Join(strings.Fields(tmux.Printable(s)), " ") }

// RefusalReason is why a screen-rules.yaml was refused, as one printable line, cut.
func RefusalReason(err error) string { return txt.Clip(PrintableLine(err.Error()), 300) }

// TellRefusedScreenRules says that the crew's screen-rules.yaml was refused and the embedded rules stay in force, outside doctor:
// once in this process on the command's error stream, as the crew file's warnings are (not for a command a hook runs), and as an
// event in the log, once a day for each distinct reason, by a small marker beside the crew's other files (ScreenRulesTold): the
// log is never read for it. Nothing here fails a command.
func (a *App) TellRefusedScreenRules(c *crew.Crew, o screenrules.Overrides) {
	if o.Err == nil {
		return
	}

	reason, path := RefusalReason(o.Err), PrintableLine(o.Path)

	if _, told := ScreenRulesTold.LoadOrStore(path+"\x00"+reason, true); told {
		return
	}

	if !a.Hook {
		fmt.Fprintf(a.Err, "zmina: warning: %s is ignored and the embedded screen rules stay in force: %s (zmina doctor)\n", path, reason)
	}

	now := time.Now()
	if !screenRulesDue(c.Layout().ScreenRulesTold(), screenRulesKey(path, reason), now) {
		return
	}

	_ = EventLog(c).Add(events.Event{TS: now, Event: ScreenRulesEvent, By: a.ActorOver(c), Detail: reason})
}

// screenRulesKey names a refusal in the marker: a hash of the file and the reason, so that the marker keeps no words of it.
func screenRulesKey(path, reason string) string {
	sum := sha256.Sum256([]byte(path + "\x00" + reason))

	return hex.EncodeToString(sum[:8])
}

// screenRulesMarkerMax bounds the marker: the reasons told within a day, the newest of them.
const screenRulesMarkerMax = 16

// screenRulesDue reports whether a refusal was not put in the log within screenRulesEvery, and notes in the marker that it is
// now. A marker that does not read, or a time in it that is yet to come, says it is due; a directory that cannot keep one tells
// every time, which is no worse than a refusal that was never kept.
func screenRulesDue(marker, key string, now time.Time) bool {
	told := map[string]time.Time{}

	if f, err := os.Open(marker); err == nil {
		raw, _ := io.ReadAll(io.LimitReader(f, 1<<16))
		_ = f.Close()

		if json.Unmarshal(raw, &told) != nil {
			told = map[string]time.Time{}
		}
	}

	if at, ok := told[key]; ok && !at.After(now) && now.Sub(at) < screenRulesEvery {
		return false
	}

	told[key] = now

	for k, at := range told {
		if now.Sub(at) >= screenRulesEvery || at.After(now) {
			delete(told, k)
		}
	}

	for len(told) > screenRulesMarkerMax {
		oldest := ""

		for k, at := range told {
			if oldest == "" || at.Before(told[oldest]) {
				oldest = k
			}
		}

		delete(told, oldest)
	}

	told[key] = now

	if raw, err := json.Marshal(told); err == nil {
		_ = fsx.WriteFile(marker, append(raw, '\n'), 0o600)
	}

	return true
}

// PressChoice is chooseDialog's work: it presses choice n of the dialog on the role's screen and returns the dialog it
// pressed in. With check the dialog's id must be id (a question that changed is refused); without it any dialog that has
// the choice takes it, as the owner who reads the screen himself means it. The id is the one the view carries, which for a
// permission prompt covers the tool call the hook recorded. The screen is read last, right before the keys, and must still
// have that fingerprint. before, when given, is the last word before the keys go (a plugin's one-shot mark is spent there): an
// error from it presses nothing. It also returns when the wait on the screen began, which is what a one-shot mark is of.
func PressChoice(s *shift.Shift, role string, n int, id string, check bool, before func(d *shift.Dialog, since time.Time) error) (*shift.Dialog, time.Time, error) {
	v := ViewOf(s, role)
	if v == nil || v.Status != "waiting" {
		return nil, time.Time{}, errors.New("it is not waiting on a question now")
	}
	if _, ok, err := s.Tmux.Prompt(role); err != nil || ok {
		return nil, time.Time{}, errors.New("no question on its screen now")
	}
	if v.Dialog == nil {
		return nil, time.Time{}, errors.New("no question on its screen now")
	}
	i := slices.IndexFunc(v.Dialog.Options, func(o shift.DialogOption) bool { return o.N == n })
	if i < 0 || check && v.Dialog.ID != id {
		return nil, time.Time{}, errors.New("the question on its screen changed: look again")
	}
	screen, err := s.Tmux.Capture(role, 80)
	if err != nil {
		return nil, time.Time{}, err
	}
	d := s.DialogOn(role, screen)
	if d == nil {
		return nil, time.Time{}, errors.New("no question on its screen now")
	}
	if d.ID != v.Dialog.ID {
		return nil, time.Time{}, errors.New("the question on its screen changed: look again")
	}
	// A card presses only what it is certainly the card of. A permission prompt: the call it shows is the only one recorded for this
	// wait and is the very block the prompt draws. A question: the one the hook recorded for this wait, shown on the screen, with no sign
	// of a permission prompt under the same words (the session file is not written again while a session stays waiting). The record and
	// the screen are read again here, whatever the card was told.
	if before != nil {
		switch v.WaitingFor {
		case shift.WaitPermission:
			if d.Subject == "" || !d.SubjectChecked || d.SubjectCut {
				return nil, time.Time{}, errors.New("nothing shows that this permission prompt is the call the card showed, or the card could not show it " +
					"whole: answer it in a terminal")
			}
		case shift.WaitQuestion:
			if !v.Dialog.Asked || s.PermissionHinted(role, v.Since, screen) {
				return nil, time.Time{}, errors.New("nothing shows that this is the question the card showed (it is not the one the role asked, or " +
					"it looks like a permission prompt): answer it in a terminal")
			}
		default:
			return nil, time.Time{}, errors.New("the session does not say what it waits on: answer it in a terminal")
		}
	}
	if before != nil {
		if err := before(d, v.Since); err != nil {
			return nil, time.Time{}, err
		}
	}
	return d, v.Since, s.PressKeys(role, d.ChooseKeys(n))
}

// ViewOf is the role's view as ls shows it, nil when it has none.
func ViewOf(s *shift.Shift, role string) *shift.View {
	for _, v := range s.Views() {
		if v.Role == role {
			return &v
		}
	}
	return nil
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
