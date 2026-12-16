package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
)

// CrewPath is the crew file this run reads: --crew, else --config's, else the default one.
func (a *App) CrewPath() string {
	if a.CrewFile != "" {
		return crew.ExpandHome(a.CrewFile)
	}

	if a.Config != "" {
		return crew.ConfigPath(a.Config)
	}

	return crew.DefaultPath()
}

// HookLayout is the layout of the crew this run's crew file names, when its directory is there: what a hook writes to
// without loading the crew file.
func (a *App) HookLayout() (crew.Layout, bool) {
	path, err := filepath.Abs(a.CrewPath())
	if err != nil {
		return crew.Layout{}, false
	}

	if st, err := os.Stat(filepath.Dir(path)); err != nil || !st.IsDir() {
		return crew.Layout{}, false
	}

	return crew.Layout{Dir: filepath.Dir(path)}, true
}

// By is who runs this command: $ZMINA_ROLE, else the owner's hand.
func By() string {
	if r := os.Getenv("ZMINA_ROLE"); r != "" {
		return r
	}

	return "hand"
}

// Self is the path of this zmina binary, links resolved; "" when it cannot be read.
func Self() string {
	path, err := os.Executable()
	if err != nil {
		return ""
	}

	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}

	return path
}

// PanicEvent is the event a panic of a zmina command leaves in its crew's log: a count of the shifts reads it, as a
// panic otherwise leaves only lines on stderr, which the ticker's tick.log keeps cut and folded, and a hook's none.
const PanicEvent = "panic"

// PanicDetailMax is how much of a panic's value the event keeps.
const PanicDetailMax = 300

// Panicked records a panic of the command running in its crew's event log (PanicEvent): the command (tick, a hook's
// name), the value, clipped, and the frame that panicked; never the stack, which stays on stderr. Recording is best
// effort: a crew whose directory is not there records nothing, and nothing in here panics or fails the caller.
func (a *App) Panicked(v any) {
	defer func() { _ = recover() }()

	l, ok := a.HookLayout()
	if !ok {
		return
	}

	who := By()
	if a.Verb == "tick" {
		who = "ticker"
	}

	where := a.Verb
	if where == "" {
		where = "zmina"
	}

	detail := where + ": " + clipPanic(fmt.Sprint(v))
	if at := panicFrame(); at != "" {
		detail += " · at " + at
	}

	_ = (&events.Log{Path: l.Events()}).Add(events.Event{Role: strings.TrimSpace(os.Getenv("ZMINA_ROLE")),
		Event: PanicEvent, By: who, Detail: detail})
}

// SwallowPanic is the deferred guard of a hook that must end quietly whatever happens (a Go panic exits 2, which
// Claude Code reads as a refusal): the panic is recovered and recorded (Panicked). Deferred directly, so recover sees
// it.
func (a *App) SwallowPanic() {
	if v := recover(); v != nil {
		a.Panicked(v)
	}
}

// clipPanic is a panic's value on one line, at most PanicDetailMax runes.
func clipPanic(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > PanicDetailMax {
		return string(r[:PanicDetailMax]) + "…"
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
