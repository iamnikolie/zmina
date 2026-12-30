package shift

import (
	"fmt"
	"maps"
	"time"

	"github.com/iamnikolie/zmina/internal/codex"
	"github.com/iamnikolie/zmina/internal/crew"
)

// A session takes its permission mode when it starts, so a switch of it (zmina bypass) starts the roles again, each on the
// conversation it is on. What is to be done is read from the switch and from what each role was started in, never kept as a list:
// a command or a beat that dies half way leaves the rest to the next beat.

// bypassCut is the line a role gets whose turn the switch ended.
const bypassCut = "[zmina] your last turn was cut off: the owner switched the crew's permission mode (bypass) and you were started again on this " +
	"conversation. A command that ran then may be half done: look at what it left, then go on with your task."

// StartsIn is the role as it starts now, with the crew's permission mode laid over it, and that mode (crew.BypassOf). A role that has one
// laid over it already is returned as it is.
func (s *Shift) StartsIn(r *crew.Role) (*crew.Role, string) {
	if mode := r.Bypass(); mode != "" {
		return r, mode
	}

	ch, _ := s.Crew.Layout().ReadBypass()
	mode, _ := s.Crew.BypassOf(r, ch)

	return RoleIn(r, mode), mode
}

// RoleIn is the role in a mode (crew.Role.WithBypass), with what a Codex role's profile names counted as its own: off must not loosen a
// read-only sandbox because it stands there. A profile that does not read stops the start itself.
func RoleIn(r *crew.Role, mode string) *crew.Role {
	if mode == crew.BypassOff && r.IsCodex() && r.Profile != "" {
		if p, err := codex.LoadProfile(r.CodexHome, r.Profile); err == nil {
			cp := *r
			if v, ok := p["sandbox_mode"].(string); ok && cp.Sandbox == "" {
				cp.Sandbox = v
			}

			if v, ok := p["approval_policy"].(string); ok && cp.ApprovalPolicy == "" {
				cp.ApprovalPolicy = v
			}

			r = &cp
		}
	}

	return r.WithBypass(mode)
}

// bypassSettings lays the mode over a Claude role's --settings. Leaving the flag out is not enough for off: the namespace's or a
// project's settings may start every session in bypass, so off forbids it. The kit's own rules under permissions stay.
func bypassSettings(mode string, set map[string]any) map[string]any {
	if mode != crew.BypassOn && mode != crew.BypassOff {
		return set
	}

	if set == nil {
		set = map[string]any{}
	}

	if mode == crew.BypassOn {
		set["skipDangerousModePermissionPrompt"] = true

		return set
	}

	perms := map[string]any{}
	if have, ok := set["permissions"].(map[string]any); ok {
		perms = maps.Clone(have)
	}

	perms["disableBypassPermissionsMode"] = "disable"
	set["permissions"] = perms
	delete(set, "skipDangerousModePermissionPrompt")

	return set
}

// BypassStale reports whether a role that is up still runs in the mode it had before the last switch. An edit of the crew file is no
// switch: it holds from the role's next start.
func (s *Shift) BypassStale(name string) bool {
	rs := s.State.Role(name)
	if !rs.Up {
		return false
	}

	ch, err := s.Crew.Layout().ReadBypass()
	if err != nil || ch.At.IsZero() || !rs.Started.Before(ch.At) {
		return false
	}

	r, err := s.Role(name)
	if err != nil {
		return false
	}

	want, _ := s.Crew.BypassOf(r, ch)

	return want != StartedIn(rs)
}

// StartedIn is the mode a role's session was started in; one of a zmina that knew no switch started as the crew file wrote it.
func StartedIn(rs *RoleState) string {
	if rs.Bypass == "" {
		return crew.BypassOwn
	}

	return rs.Bypass
}

// BypassRestart begins the restart of a role that BypassStale names: at its prompt, or, with now, in the middle of whatever it does. It
// returns a line for the log, "" when the role is left as it is; the restart itself is added to Restarts and ended by FinishRestart.
func (s *Shift) BypassRestart(name string, at time.Time, now bool) string {
	rs := s.State.Role(name)
	if !rs.Downing.IsZero() || !s.BypassStale(name) {
		return ""
	}

	idle := s.atPrompt(name, at)
	if !idle && !now {
		return ""
	}

	opts, err := s.OwnRestartOptions(name, false, false)
	if err == nil {
		_, _, err = s.BeginRotationDown(name, KindBypass, DownOptions{Force: true, Clear: now})
	}

	if err != nil {
		return name + ": not started again in the crew's permission mode, tried again: " + err.Error()
	}

	job := Restart{Name: name, Claim: rs.Downing, Opts: opts, Why: whyBypass, Bypass: true, Cut: !idle}
	s.Restarts = append(s.Restarts, job)
	rs.Pending = pendingOf(job)

	return name + ": starting again in the crew's permission mode"
}

// finishBypass ends the down BypassRestart began and starts the role on the conversation it was on.
func (s *Shift) finishBypass(job Restart) string {
	rid, err := s.FinishRotationDown(job.Name, job.Claim)
	if err == nil {
		// Queued before the start, whose save of the state holds it too.
		if job.Cut && !job.Opts.Fresh {
			s.enqueueHead(job.Name, Facts{From: "zmina"}, bypassCut)
		}

		err = s.StartRotation(job.Name, rid, job.Opts, KindBypass)
	}

	if err != nil {
		s.log(job.Name, "restart-failed", "", err.Error())
		s.addNotes([]string{fmt.Sprintf("%s: was put down to change its permission mode and did not start again: %s; zmina up %s", job.Name, err, job.Name)})

		return job.Name + ": restart: " + err.Error()
	}

	s.log(job.Name, "restarted", "", job.Why+": "+StartedIn(s.State.Role(job.Name)))

	return job.Name + ": restarted (" + job.Why + ")"
}
