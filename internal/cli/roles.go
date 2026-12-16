package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/iamnikolie/zmina/internal/shift"
)

// CallerSession is the conversation this command runs in when a runtime's tool runs it, as role's: Claude Code and Codex name
// theirs in their tools' environment (a shared Codex daemon's tools carry no ZMINA_ROLE, but their thread). Both can be there: a
// daemon started from a Claude session's tool keeps that session (CLAUDE_CODE_SESSION_ID) in its environment, and so does every
// seat's tool on it. So the runtime of role says which one is its conversation: a Codex role's is its thread, any other's (a
// Claude role, the owner's hand, a name the crew does not know) its Claude session first.
func CallerSession(s *shift.Shift, role string) string {
	claude, thread := os.Getenv("CLAUDE_CODE_SESSION_ID"), os.Getenv("CODEX_THREAD_ID")
	if r, err := s.Role(role); err == nil && r.IsCodex() && thread != "" {
		return thread
	}

	if claude != "" {
		return claude
	}

	return thread
}

// PrintTick prints the beat's lines with the time, a line that repeats folded (FoldTickLines).
func (a *App) PrintTick(lines []string) {
	for _, line := range FoldTickLines(filepath.Dir(a.CrewPath()), lines) {
		fmt.Fprintln(a.Out, time.Now().Format(time.DateTime), line)
	}
}

// PickRoles resolves the roles a command acts on: the named ones, or with all those matching filter.
func PickRoles(s *shift.Shift, args []string, all bool, filter func(shift.View) bool) ([]string, error) {
	if all {
		var names []string

		for _, v := range s.Views() {
			if filter(v) {
				names = append(names, v.Role)
			}
		}

		return names, nil
	}

	if len(args) == 0 {
		return nil, fmt.Errorf("name roles or pass --all (roles: %s)", strings.Join(s.Crew.Names(), ", "))
	}

	names := make([]string, 0, len(args))

	for _, n := range args {
		if _, err := s.Role(n); err != nil {
			return nil, err
		}

		// A role's old name (was:) is the role.
		names = append(names, s.Crew.Canonical(n))
	}

	return names, nil
}

// ViewSince is how long a role has been up, "-" when it is not.
func ViewSince(v shift.View) string {
	if v.Since.IsZero() {
		return "-"
	}

	return time.Since(v.Since).Round(time.Minute).String()
}

// KeepColumn is the KEEP column: KeepColumn, and the next scheduled run or the expiry when there is one.
func KeepColumn(v shift.View) string {
	out := string(v.Keep)
	if !v.NextRun.IsZero() {
		out += " · next " + v.NextRun.Format("01-02 15:04")
	}

	if v.Temp {
		out += " · " + TempMark(v)
	} else if !v.Expires.IsZero() {
		out += " · expires " + v.Expires.Format("01-02")
	}

	return out
}

// TempMark is how a temporary role is marked: temp, and until when.
func TempMark(v shift.View) string {
	return "temp, until " + v.Expires.Local().Format("01-02 15:04")
}

// ClaudePlanHeld says whether the Claude plan is held for the crew now: no learning or plain pass then.
func (a *App) ClaudePlanHeld(now time.Time) bool {
	held := false

	_ = a.ReadState(func(s *shift.Shift) error {
		held = s.PlanHeldFor(limits.PlanClaude, now)

		return nil
	})

	return held
}
