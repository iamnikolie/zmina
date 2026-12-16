package cli

import (
	"fmt"
	"os"
	"path/filepath"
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

// ClaudePlanHeld says whether the Claude plan is held for the crew now: no learning or plain pass then.
func (a *App) ClaudePlanHeld(now time.Time) bool {
	held := false

	_ = a.ReadState(func(s *shift.Shift) error {
		held = s.PlanHeldFor(limits.PlanClaude, now)

		return nil
	})

	return held
}
