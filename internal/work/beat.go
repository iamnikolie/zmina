package work

import (
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/task"
)

// HasOpenWork reports whether any of works is open.
func HasOpenWork(works []Work) bool {
	for _, w := range works {
		if w.State.Open() {
			return true
		}
	}

	return false
}

// LastRole is the role of the latest step made, instance marks off.
func LastRole(steps []task.Task) string {
	var last task.Task

	for _, t := range steps {
		if t.Review == nil && t.Verify == nil && !t.Created.Before(last.Created) {
			last = t
		}
	}

	role, _, _ := strings.Cut(last.Role, "#")

	return role
}

// LastMove is when a work last moved: its newest step change, or what was last said of it.
func LastMove(w Work, st Status) time.Time {
	last := st.Last
	for _, t := range []time.Time{w.Updated, w.Created, w.NowAt} {
		if t.After(last) {
			last = t
		}
	}

	return last
}

// StuckKey names a work's stall, "" when it cannot be stuck: it waits on the owner already, on a date or an answer whose
// day is to come, on another work, or all remaining work is parked. A new stall is a new key: the owner is asked once for each.
func StuckKey(w Work, st Status) string {
	if !st.State.Open() || st.Ready || st.ParkedOnly || st.WaitsOn == OnOwner || w.Wait != nil {
		return ""
	}

	return "stuck:" + LastMove(w, st).UTC().Format("2006-01-02T15:04")
}

// IdlePrefix begins the keys of IdleKey in a work's Told for an idle work (Status.Idle), HeldPrefix for one held open by its wait
// with every step done (Status.Held).
const (
	IdlePrefix = "idle:"
	HeldPrefix = "held:"
)

// IdleKey names a stretch in which the work is idle (Status.Idle) or held open by its wait (Status.Held), "" when it is neither:
// by the newest of its steps and of its parts here, so a new step or part ends the stretch and the next one has a key of its own.
// The dispatcher is told once for each; a reopen clears them (Reopen).
func IdleKey(st Status, steps []task.Task, parts []Work) string {
	if !st.State.Open() {
		return ""
	}

	prefix := ""

	switch {
	case st.Idle:
		prefix = IdlePrefix
	case st.Held:
		prefix = HeldPrefix
	default:
		return ""
	}

	step, part := "-", "-"

	for _, t := range steps {
		if step == "-" || task.Num(t.ID) > task.Num(step) {
			step = t.ID
		}
	}

	for _, p := range parts {
		if part == "-" || num(p.ID) > num(part) {
			part = p.ID
		}
	}

	return prefix + step + "/" + part
}
