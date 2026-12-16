package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/alarm"
	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/events"

	"github.com/iamnikolie/zmina/internal/chat"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/inbox"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
)

// How the run shows things: JSON, the beat's lines, times, a line's head.

// PrintJSON prints v as indented JSON on the run's output.
func (a *App) PrintJSON(v any) error {
	enc := json.NewEncoder(a.Out)
	enc.SetIndent("", "  ")

	return enc.Encode(v)
}

// TickRepeat is a line the beat printed again and again: how often, and at which count it was last shown.
type TickRepeat struct {
	Line    string `json:"line"`
	Repeats uint64 `json:"repeats"`
	Shown   uint64 `json:"shown"`
}

// FoldTickLines keeps one consecutive run, not a growing catalogue of every line ever printed. Counts at powers
// of two bound the log while a failure lasts; its final count is printed when another line arrives.
func FoldTickLines(dir string, lines []string) []string {
	if len(lines) == 0 {
		return nil
	}
	lock, err := os.OpenFile(filepath.Join(dir, "tick-lines.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return lines
	}
	defer func() { _ = lock.Close() }()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return lines
	}
	path := filepath.Join(dir, "tick-lines.json")
	var prev TickRepeat
	raw, _ := os.ReadFile(path)
	_ = json.Unmarshal(raw, &prev)
	var out []string
	summary := func() {
		out = append(out, fmt.Sprintf("previous line repeated %d times: %s", prev.Repeats, prev.Line))
		prev.Shown = prev.Repeats
	}
	for _, line := range lines {
		if line != prev.Line {
			if prev.Repeats > prev.Shown {
				summary()
			}
			out = append(out, line)
			prev = TickRepeat{Line: line}
			continue
		}
		prev.Repeats++
		if prev.Repeats&(prev.Repeats-1) == 0 {
			summary()
		}
	}
	raw, err = json.Marshal(prev)
	if err != nil || fsx.WriteFile(path, append(raw, '\n'), 0600) != nil {
		return lines
	}
	return out
}

// TickLog is where the ticker's output goes: tick.log next to the crew file.
func TickLog(c *crew.Crew) string { return c.Layout().TickLog() }

// AlarmTime writes an alarm's time on the crew's clock with how far it is: Mon 2 Nov 09:00 (in 2h).
func AlarmTime(s *shift.Shift, t time.Time) string {
	out := t.In(s.Crew.Location()).Format("Mon 2 Jan 15:04")

	if d := t.Sub(s.Now()); d > 0 {
		out += " (in " + txt.Age(d) + ")"
	} else {
		out += " (" + txt.Age(-d) + " ago)"
	}

	return out
}

// CrewMoment is a moment in the crew's own time, with how long before it was: "12:03:10 (4m ago)".
func CrewMoment(s *shift.Shift, at time.Time, ageSeconds int) string {
	if at.IsZero() {
		return ""
	}

	text := at.In(s.Crew.Location()).Format("15:04:05")
	if ageSeconds > 0 {
		text += " (" + txt.Age(time.Duration(ageSeconds)*time.Second) + " ago)"
	}

	return text
}

// OneLine folds every run of whitespace, newlines too, into one space.
func OneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// TellHeadMax is how much of a sent line its record keeps, in characters.
const TellHeadMax = 80

// TellHead is the head of a sent line its record keeps: its words on one line, at most TellHeadMax characters.
func TellHead(body string) string {
	r := []rune(strings.Join(strings.Fields(body), " "))
	if len(r) <= TellHeadMax {
		return string(r)
	}

	return string(r[:TellHeadMax-1]) + "…"
}

// EntryShown is an entry's text as the page or the terminal shows it: a remote one through quoteSafe, control
// characters out of every one.
func EntryShown(e inbox.Entry, text string) string {
	text = strings.Map(func(r rune) rune {
		if r != '\n' && (r < ' ' || r == 0x7f) {
			return -1
		}

		return r
	}, text)

	if e.Remote {
		return QuoteSafe(text)
	}

	return text
}

// ClaudeExitTail is what claude said on its way out, for an error: its exit and the last line of its stderr.
func ClaudeExitTail(err error, stderr string) string {
	var parts []string

	if err != nil {
		parts = append(parts, err.Error())
	}

	if lines := strings.Split(strings.TrimSpace(stderr), "\n"); lines[len(lines)-1] != "" {
		parts = append(parts, lines[len(lines)-1])
	}

	if len(parts) == 0 {
		return ""
	}

	return " (" + strings.Join(parts, ": ") + ")"
}

// ReadingSeen is how long ago a reading was taken, with where from when that is worth saying.
func ReadingSeen(at, now time.Time, from string) string {
	d := now.Sub(at)
	if d < 0 {
		d = 0
	}

	out := "seen just now"
	if d >= time.Minute {
		out = "seen " + txt.Age(d) + " ago"
	}

	if from != "" {
		out += " (" + from + ")"
	}

	return out
}

// ReaderClock is a moment on the reader's ReaderClock: the time of day for today, the weekday with it within the week, else
// the date.
func ReaderClock(t, now time.Time) string {
	t = t.In(now.Location())

	switch d := t.Sub(now); {
	case t.Format("2006-01-02") == now.Format("2006-01-02"):
		return t.Format("15:04")
	case d > -6*24*time.Hour && d < 6*24*time.Hour:
		return t.Format("Mon 15:04")
	}

	return t.Format("2 Jan 15:04")
}

// OldNameNoticeLine is a line oldNameNotice writes.
var OldNameNoticeLine = regexp.MustCompile(`(?m)^zmina [^\n]+ is now zmina [^\n]+(\n|$)`)

// DropOldNameNotices takes out of what a far zmina wrote on its error stream the lines of its old-name notice: this zmina
// asks a far node with an old word on purpose, so that an older zmina there answers too, and a newer one's notice is no
// news for the owner here, nor the far side's reason when the run failed.
func DropOldNameNotices(s string) string { return OldNameNoticeLine.ReplaceAllString(s, "") }

func ReadAllStdin() ([]byte, error) {
	var b strings.Builder

	buf := make([]byte, 32<<10)

	for {
		n, err := os.Stdin.Read(buf)
		b.Write(buf[:n])

		if err != nil {
			break
		}
	}

	return []byte(b.String()), nil
}

// TildeHome writes a path under the home directory with ~.
func TildeHome(p string) string {
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(p, home+"/") {
		return "~" + strings.TrimPrefix(p, home)
	}

	return p
}

// Within is true when path is root or under it.
func Within(path, root string) bool {
	if root == string(filepath.Separator) {
		return true
	}

	return path == root || strings.HasPrefix(path, root+string(filepath.Separator))
}

// Piped reports whether a reader is not a terminal: a hook's stdin, a pipe or a file.
func Piped(in io.Reader) bool {
	f, ok := in.(*os.File)
	if !ok {
		return true
	}

	st, err := f.Stat()

	return err == nil && st.Mode()&os.ModeCharDevice == 0
}

// saveRecordFile saves a record from a file, and makes it the task's result or checkpoint: unless the session that saves it
// is not the one the task is handed to now (ledger.Current), whose record is kept as a revision and changes nothing of the task.
// ReadSmallFile reads a file, or stdin for -, of at most 1 MiB.
func ReadSmallFile(file string, cmd *cobra.Command) ([]byte, error) {
	in := cmd.InOrStdin()
	if file != "-" {
		f, err := os.Open(file)
		if err != nil {
			return nil, err
		}
		defer func() { _ = f.Close() }()
		in = f
	}
	raw, err := io.ReadAll(io.LimitReader(in, (1<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > 1<<20 {
		return nil, fmt.Errorf("record exceeds 1 MiB")
	}
	return raw, nil
}

// OptionLabels are an item's option OptionLabels as the dialog draws them.
func OptionLabels(item chat.QuestionItem) []string {
	out := make([]string, 0, len(item.Options))
	for _, o := range item.Options {
		out = append(out, o.Label)
	}
	return out
}

func WriteJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// DocSession is the conversation a revision is saved from, when the runtime says it.
func DocSession() string {
	for _, k := range []string{"CLAUDE_CODE_SESSION_ID", "CODEX_THREAD_ID"} {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}

	return ""
}

// LineCard is lineText's lines; false when the line waits for no ack and is not in the log.
func LineCard(s *shift.Shift, id string) (board.TextCard, bool) {
	if ack, ok := s.State.Acks[id]; ok {
		state := "queued for " + ack.Role + ", not delivered yet"
		if !ack.First.IsZero() {
			state = "delivered to " + ack.Role + " " + txt.Age(s.Now().Sub(ack.First)) + " ago, waits for its ack"
			if ack.Renotes > 0 {
				state += fmt.Sprintf(" (said again %d×)", ack.Renotes)
			}
		}

		return board.TextCard{Head: id + " · " + txt.Clip(OneLine(ack.Text), 120), Lines: []string{"a line · " + state},
			Act: "zmina lines --role " + ack.Role}, true
	}

	evs, err := EventLog(s.Crew).Read(events.Filter{})
	if err == nil {
		for _, e := range slices.Backward(evs) {
			if (e.Event == "acked" || e.Event == "ack-dropped") && strings.HasPrefix(e.Detail, id+" ") {
				text := strings.TrimPrefix(e.Detail, id+" ")
				state := e.Event + " by " + txt.Dash(e.By)
				if e.Event == "ack-dropped" {
					state = "dropped unacked (too many waiting)"
				}

				return board.TextCard{Head: id + " · " + txt.Clip(OneLine(text), 120),
					Lines: []string{"a line for " + txt.Dash(e.Role) + " · " + state + " · " + e.TS.Local().Format(time.DateTime)},
					Act:   "zmina log --role " + e.Role}, true
			}
		}
	}

	return board.TextCard{Head: id + " · waits for no ack and is not in the log"}, false
}

// AlarmCard is alarmText's lines; false when the alarm does not read.
func AlarmCard(s *shift.Shift, id string) (board.TextCard, bool) {
	al, err := AlarmStore(s.Crew).Get(id)
	if err != nil {
		return board.TextCard{Head: id + " · " + err.Error()}, false
	}

	when := al.At.In(s.Crew.Location()).Format("Mon 2 Jan 15:04")
	state := "rings " + when + " (in " + txt.Age(al.At.Sub(s.Now())) + ")"

	switch al.State {
	case alarm.Rang:
		state = "rang " + when + txt.IfSet(" → ", al.Ask)
	case alarm.Off:
		state = "taken off"
	case alarm.Failed:
		state = "failed, not delivered after " + alarm.Tries(al.Tries) + " · was due " + when
	default:
		if al.Owed != "" {
			state = "due " + when + ", not delivered yet (" + alarm.Tries(al.Tries) + ")"
		}
	}

	what := map[alarm.Kind]string{alarm.Later: "brings back " + al.Later}[al.Kind]
	if what == "" {
		what = string(al.Kind)
	}

	act := "zmina remind ls"
	if al.Pending() || al.State == alarm.Failed {
		act = "zmina remind off " + al.ID
	}

	return board.TextCard{Head: al.ID + " · " + txt.Clip(OneLine(al.Text), 160), Lines: []string{
		what + " · for " + al.For() + " · " + state,
		txt.IfSet("error: ", al.Err),
		txt.IfSet("last try failed: ", al.TryErr),
	}, Act: act}, true
}

// LessonCard is lessonText's lines; false when the lesson does not read.
func LessonCard(s *shift.Shift, id string) (board.TextCard, bool) {
	l, err := LessonStore(s.Crew).Get(id)
	if err != nil {
		return board.TextCard{Head: id + " · " + err.Error()}, false
	}

	from := "from " + txt.Dash(l.Role)
	if l.Task != "" {
		from += " · " + l.Task
	}

	return board.TextCard{Head: l.ID + " · " + txt.Clip(OneLine(l.Rule), 160), Lines: []string{
		"lesson · " + string(l.State) + " · " + txt.Age(s.Now().Sub(l.At)) + " · " + from,
		txt.IfSet("why: ", txt.Clip(OneLine(l.Why), 300)),
	}, Act: "zmina lesson show " + l.ID}, true
}

// PlainCard is the card of an id of the families that have no chain: a line (S-), a reminder or alarm (R-), a lesson
// (LS-), the same lines zmina show prints. The cockpit's /api/items serves it.
func PlainCard(s *shift.Shift, id string) board.ItemCard {
	c := board.ItemCard{ID: id}

	var (
		card board.TextCard
		ok   bool
	)

	switch {
	case strings.HasPrefix(id, "LS-"):
		c.Kind = "lesson"
		card, ok = LessonCard(s, id)
	case strings.HasPrefix(id, "S-"):
		c.Kind = "line"
		card, ok = LineCard(s, id)
	default:
		c.Kind = "alarm"
		card, ok = AlarmCard(s, id)
	}

	if !ok {
		return board.ItemCard{ID: id}
	}

	c.Found, c.Plain = true, &card

	return c
}
