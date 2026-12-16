package running

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/hookinput"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/spf13/cobra"
)

// contextAgain is the share of the limit (1/4) a conversation grows past the size last told before it is told again.
const contextAgain = 4

// contextTold is what the in-turn check last told a role (HookContext).
type contextTold struct {
	Session string `json:"session"`
	Context int    `json:"context"`
}

func init() { commands.Add(cli.GroupSetup, build((*area).contextCheckCommand)) }

// contextCheckCommand is the PostToolUse hook of a Claude role (roleSettings): the ticker compacts or restarts a role only
// between turns, so a long turn ran on past context_max (329k at 250k). After each tool call it reads the size the turn has
// reached from the transcript, and past the role's bound tells the model, in the hook's additionalContext, to finish the step
// at hand and end its turn; once a conversation, and again each time it has grown a quarter of the bound since. Silent and
// exit 0 otherwise, whatever goes wrong: it never blocks a call.
func (a *area) contextCheckCommand() *cobra.Command {
	var role string

	c := &cobra.Command{
		Use:           "_context-check",
		Hidden:        true,
		Args:          cobra.ArbitraryArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			defer a.SwallowPanic()

			raw := hookinput.ReadBounded(cmd.InOrStdin())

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
					fmt.Fprintln(a.Out, string(out))
				}
			}

			return nil
		},
	}

	c.Flags().StringVar(&role, "role", "", "the role the hook runs for")

	return c
}

// contextBound is the size inside a turn past which a role is told to end it: its context_max, else (a role the ticker
// restarts: not the dispatcher) its restart_at; 0 for none. A role holding a task is told at a restart_at that comes
// first (restartFirst).
func contextBound(r *crew.Role, dispatcher bool) (int, string) {
	if n := r.ContextLimit(); n > 0 {
		return n, "context_max"
	}

	if n := r.RestartContext(); n > 0 && !dispatcher {
		return n, "restart_at"
	}

	return 0, ""
}

// restartFirst is the role's restart_at when the ticker restarts it (not the dispatcher) and it comes before its context_max,
// 0 otherwise: a role holding a task is told to end a long turn there (contextCheck).
func restartFirst(r *crew.Role, dispatcher bool) int {
	at, limit := r.RestartContext(), r.ContextLimit()
	if dispatcher || at == 0 || limit == 0 || at >= limit {
		return 0
	}

	return at
}

// holdsTask reports whether the role (or the copy of it, dev#2, its packet went to) holds an active task. store reads a task kept
// under an old name of the role as the role's (taskStore).
func holdsTask(store *task.Store, role, base string) bool {
	for _, t := range store.Active() {
		if t.Role == role || t.Role == base && (role == base || t.Delivery != nil && t.Delivery.Role == role) {
			return true
		}
	}

	return false
}

// contextCheck is the line the in-turn check gives the role, "" when it says nothing.
func (a *area) contextCheck(role, session, transcript string) string {
	l, ok := a.HookLayout()
	if !ok {
		return ""
	}

	cr, err := crew.Load(a.CrewPath())
	if err != nil {
		return ""
	}

	base, _, _ := shift.SplitInstance(role)

	r, ok := cr.Roles[base]
	if !ok || r.IsBridge() {
		return ""
	}

	bound, key := contextBound(r, base == cr.Dispatcher)
	if bound == 0 {
		return ""
	}

	// The nearer bound: a restart_at that comes before context_max, for a role holding a task (below).
	first := bound
	if at := restartFirst(r, base == cr.Dispatcher); at > 0 {
		first = at
	}

	turn, err := registry.LastIn(transcript)
	if err != nil || turn.Ended || turn.Context < first {
		return ""
	}

	path := l.HookContext(role)

	var told contextTold
	if raw, err := os.ReadFile(path); err != nil || json.Unmarshal(raw, &told) != nil || told.Session != session {
		told = contextTold{}
	}

	// Under context_max, past a restart_at that comes before it, only a role holding a task is told: the ticker restarts it
	// there, between turns. Once told, the ledger is not read again until the conversation has grown a quarter of it.
	if turn.Context < bound {
		if told.Session == session && turn.Context < told.Context+first/contextAgain ||
			!holdsTask(cli.TaskStore(cr), cr.Canonical(role), cr.Canonical(base)) {
			return ""
		}

		bound, key = first, "restart_at"
	}

	if told.Session == session && turn.Context < told.Context+bound/contextAgain {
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
