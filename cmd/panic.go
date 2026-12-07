package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/iamnikolie/zmina/internal/events"
)

// panicEvent is the event a panic of a zmina command leaves in its crew's log: a count of the shifts reads it,
// as a panic otherwise leaves only lines on stderr, which the ticker's tick.log keeps cut and folded, and a hook's none.
const panicEvent = "panic"

// panicDetailMax is how much of a panic's value the event keeps.
const panicDetailMax = 300

// panicked records a panic of the command running in its crew's event log (panicEvent): the command (tick, a hook's
// name), the value, clipped, and the frame that panicked; never the stack, which stays on stderr. Recording is best
// effort: a crew whose directory is not there records nothing, and nothing in here panics or fails the caller.
func (a *app) panicked(v any) {
	defer func() { _ = recover() }()

	l, ok := a.hookLayout()
	if !ok {
		return
	}

	who := by()
	if a.verb == "tick" {
		who = "ticker"
	}

	where := a.verb
	if where == "" {
		where = "zmina"
	}

	detail := where + ": " + clipPanic(fmt.Sprint(v))
	if at := panicFrame(); at != "" {
		detail += " · at " + at
	}

	_ = (&events.Log{Path: l.Events()}).Add(events.Event{Role: strings.TrimSpace(os.Getenv("ZMINA_ROLE")), Event: panicEvent, By: who, Detail: detail})
}

// swallowPanic is the deferred guard of a hook that must end quietly whatever happens (a Go panic exits 2, which Claude Code
// reads as a refusal): the panic is recovered, as before, and now recorded (panicked). Deferred directly, so recover sees it.
func (a *app) swallowPanic() {
	if v := recover(); v != nil {
		a.panicked(v)
	}
}

// clipPanic is a panic's value on one line, at most panicDetailMax runes.
func clipPanic(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > panicDetailMax {
		return string(r[:panicDetailMax]) + "…"
	}

	return s
}

// panicFrame is where the panic began: the first frame below the runtime's panic that is not the runtime's own, as
// <file>:<line> <function>, with the file's base name only (no path of the machine that built it).
func panicFrame() string {
	pc := make([]uintptr, 64)
	n := runtime.Callers(1, pc)
	frames := runtime.CallersFrames(pc[:n])

	seen := false

	for {
		f, more := frames.Next()

		switch {
		case f.Function == "runtime.gopanic":
			seen = true
		case seen && !strings.HasPrefix(f.Function, "runtime."):
			fn := f.Function
			if i := strings.LastIndex(fn, "/"); i >= 0 {
				fn = fn[i+1:]
			}

			return fmt.Sprintf("%s:%d %s", filepath.Base(f.File), f.Line, fn)
		}

		if !more {
			return ""
		}
	}
}
