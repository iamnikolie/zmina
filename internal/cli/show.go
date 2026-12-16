package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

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
