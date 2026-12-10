package doctor

import (
	"fmt"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
)

// CheckModels warns about roles that name no model: they run on the default of the Claude Code or Codex that starts
// them, so a change of that default reprices them without the crew file saying so. A warning, never a failure.
func CheckModels(c *crew.Crew, add func(name, level, format string, args ...any)) {
	var open []string

	for _, name := range c.Names() {
		if !pinsModel(c.Roles[name]) {
			open = append(open, name)
		}
	}

	if len(open) == 0 {
		add("models", "ok", "every role names its model")

		return
	}

	noun := "roles"
	if len(open) == 1 {
		noun = "role"
	}

	add("models", "warn", "%d %s with no model: (%s) run on whatever default their CLI has today, so a change of it "+
		"reprices them unseen; zmina seat set <role> model=<name> pins one", len(open), noun, ClipList(open))
}

// CheckRemoteControl says in one line which roles start with --remote-control, each one more entry in the owner's
// phone list, and warns when the dispatcher's own key leaves it out: the dispatcher is the seat he reaches from the
// phone. The rest start without the flag; Claude's own auto-connect setting may still open them, which zmina does not see.
func CheckRemoteControl(c *crew.Crew, add func(name, level, format string, args ...any)) {
	var open []string

	for _, name := range c.Names() {
		if c.RemoteControlFor(c.Roles[name]) {
			open = append(open, name)
		}
	}

	if len(open) == 0 {
		add("remote", "ok", "no role starts with --remote-control")
	} else {
		add("remote", "ok", "--remote-control at start: %s (copies follow their role)", strings.Join(open, ", "))
	}

	if d, ok := c.Roles[c.Dispatcher]; ok && d.IsClaude() && d.RemoteControl != nil && !*d.RemoteControl {
		add("remote", "warn", "the dispatcher %s has remote_control: false, so it starts without --remote-control; "+
			"zmina seat remote %s on opens it", c.Dispatcher, c.Dispatcher)
	}
}

// CheckRunningModels warns about Claude roles that run another model than the crew file names: a role started before the
// file changed, or a model switched by hand in its session, bills at the price of the model it runs, not of the file's. A
// model change takes at the role's next start. A warning, never a failure; a role whose model is not known is passed over.
func CheckRunningModels(s *shift.Shift, add func(name, level, format string, args ...any)) {
	var off []string

	names := make([]string, 0, len(s.State.Roles))
	for name := range s.State.Roles {
		names = append(names, name)
	}

	slices.Sort(names)

	for _, name := range names {
		base, _, _ := shift.SplitInstance(name)

		r := s.Crew.Roles[base]
		if r == nil || r.IsBridge() || !s.State.Roles[name].Up {
			continue
		}

		want := crew.PinnedModel(r)
		if want == "" {
			continue
		}

		if got := s.RunningModel(name); got != "" && !SameModel(want, got) {
			off = append(off, fmt.Sprintf("%s runs %s, the file says %s", name, got, want))
		}
	}

	if len(off) == 0 {
		return
	}

	add("models", "warn", "%s: it bills the model it runs; zmina restart <role> starts it on the file's", ClipList(off))
}

// SameModel reports whether a model id a conversation answered with is the model a crew file names: an alias (sonnet, opus,
// haiku, fable) is any id of its family, a full id is that id or a dated release of it; a [1m]-style suffix is not part of
// the name. A name it cannot judge (opusplan, default, an id of another vendor) is taken as the same.
func SameModel(want, got string) bool {
	norm := func(m string) string {
		m = strings.ToLower(strings.TrimSpace(m))
		if i := strings.IndexByte(m, '['); i >= 0 {
			m = m[:i]
		}

		return m
	}

	want, got = norm(want), norm(got)

	switch {
	case want == "" || got == "" || got == "<synthetic>":
		return true
	case want == "sonnet" || want == "opus" || want == "haiku" || want == "fable":
		return strings.Contains(got, "-"+want+"-") || strings.HasSuffix(got, "-"+want)
	case strings.HasPrefix(want, "claude-"):
		return strings.HasPrefix(got, want) || strings.HasPrefix(want, got)
	default:
		return true
	}
}

// pinsModel reports whether a role's model is named by the crew file: model:, a --model among its args (Claude), or a
// profile (Codex), which carries the model of its own.
func pinsModel(r *crew.Role) bool {
	if r.Model != "" {
		return true
	}

	if r.IsCodex() {
		return r.Profile != ""
	}

	return slices.ContainsFunc(r.Args, func(a string) bool { return a == "--model" || strings.HasPrefix(a, "--model=") })
}

// CheckNotify says whether anything can reach the owner's phone. A crew with no notify key at all gets a warning:
// reminders and asks that hold a role up then only land on the todo, and nobody may have meant that. notify: off is the
// owner saying he does, and gets a plain line.
func CheckNotify(c *crew.Crew, add func(name, level, format string, args ...any)) {
	switch {
	case !c.Notify.Empty():
	case c.NotifyOff():
		add("alarms", "ok", "no notify channel set: nothing is pushed to the phone")
	default:
		add("alarms", "warn", "no notify command: a reminder for you and an ask that holds a role up only land on "+
			"the todo; nothing reaches your phone (notify: in the crew file; notify: off if you want none)")
	}
}
