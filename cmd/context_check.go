package cmd

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/shift"
)

// contextAgain is the share of the limit (1/4) a conversation grows past the size last told before it is told again.
const contextAgain = 4

// contextTold is what the in-turn check last told a role (HookContext).
type contextTold struct {
	Session string `json:"session"`
	Context int    `json:"context"`
}

// contextCheckCommand is the PostToolUse hook of a Claude role (roleSettings): the ticker compacts or restarts a role only
// between turns, so a long turn ran on past context_max (329k at 250k). After each tool call it reads the size the turn has
// reached from the transcript, and past the role's bound tells the model, in the hook's additionalContext, to finish the step
// at hand and end its turn; once a conversation, and again each time it has grown a quarter of the bound since. Silent and
// exit 0 otherwise, whatever goes wrong: it never blocks a call.
func (a *app) contextCheckCommand() *cobra.Command {
	var role string

	c := &cobra.Command{
		Use:           "_context-check",
		Hidden:        true,
		Args:          cobra.ArbitraryArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			defer func() { _ = recover() }()

			raw := readHookInput(cmd.InOrStdin())

			var in struct {
				SessionID  string `json:"session_id"`
				Transcript string `json:"transcript_path"`
				AgentID    string `json:"agent_id"`
			}

			// A subagent's call says nothing of the turn of the conversation it runs for, and cannot end it.
			if role == "" || json.Unmarshal(raw, &in) != nil || in.SessionID == "" || in.Transcript == "" || in.AgentID != "" {
				return nil
			}

			if line := a.contextCheck(role, in.SessionID, in.Transcript); line != "" {
				out, err := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{
					"hookEventName": "PostToolUse", "additionalContext": line}})
				if err == nil {
					fmt.Fprintln(a.out, string(out))
				}
			}

			return nil
		},
	}

	c.Flags().StringVar(&role, "role", "", "the role the hook runs for")

	return c
}

// contextBound is the size inside a turn past which a role is told to end it: its context_max, else (a role the ticker
// restarts: not the dispatcher) its restart_at; 0 for none.
func contextBound(r *crew.Role, dispatcher bool) (int, string) {
	if n := r.ContextLimit(); n > 0 {
		return n, "context_max"
	}

	if n := r.RestartContext(); n > 0 && !dispatcher {
		return n, "restart_at"
	}

	return 0, ""
}

// contextCheck is the line the in-turn check gives the role, "" when it says nothing.
func (a *app) contextCheck(role, session, transcript string) string {
	l, ok := a.hookLayout()
	if !ok {
		return ""
	}

	cr, err := crew.Load(a.crewPath())
	if err != nil {
		return ""
	}

	base, _, _ := shift.SplitInstance(role)

	r, ok := cr.Roles[base]
	if !ok || r.IsCodex() {
		return ""
	}

	bound, key := contextBound(r, base == cr.Dispatcher)
	if bound == 0 {
		return ""
	}

	turn, err := registry.LastIn(transcript)
	if err != nil || turn.Ended || turn.Context < bound {
		return ""
	}

	path := l.HookContext(role)

	var told contextTold
	if raw, err := os.ReadFile(path); err == nil && json.Unmarshal(raw, &told) == nil &&
		told.Session == session && turn.Context < told.Context+bound/contextAgain {
		return ""
	}

	raw, err := json.Marshal(contextTold{Session: session, Context: turn.Context})
	if err != nil || fsx.MkdirAll(l.Hooks(), 0o700) != nil || os.WriteFile(path, raw, 0o600) != nil {
		return ""
	}

	return fmt.Sprintf("[zmina] context: your conversation holds %s, over its %s %s, and this turn is still going. zmina "+
		"compacts or restarts a role only between turns: finish the step at hand, save your checkpoint if you hold a task "+
		"(zmina task checkpoint), and end the turn.", shift.Tokens(turn.Context), key, shift.Tokens(bound))
}
