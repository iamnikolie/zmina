package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/spf13/cobra"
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

// DocSession is the conversation a revision is saved from, when the runtime says it.
func DocSession() string {
	for _, k := range []string{"CLAUDE_CODE_SESSION_ID", "CODEX_THREAD_ID"} {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}

	return ""
}

// SpanText is a span as a person writes it in the crew file: 14d, 12h, 90s.
func SpanText(d time.Duration) string {
	if d > 0 && d%(24*time.Hour) == 0 {
		return fmt.Sprintf("%dd", d/(24*time.Hour))
	}

	return donecheck.Span(d)
}
