package registry

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// CodexRollout is the path of a Codex thread's rollout under a CODEX_HOME (sessions/<y>/<m>/<d>/rollout-<time>-<thread>
// .jsonl, archived_sessions/ once archived), empty when there is none.
func CodexRollout(home, thread string) string {
	if home == "" || thread == "" || strings.ContainsAny(thread, `/\*?[`) {
		return ""
	}

	var found []string

	for _, pattern := range []string{
		filepath.Join(home, "sessions", "*", "*", "*", "rollout-*-"+thread+".jsonl"),
		filepath.Join(home, "archived_sessions", "rollout-*-"+thread+".jsonl"),
	} {
		m, _ := filepath.Glob(pattern)
		found = append(found, m...)
	}

	if len(found) == 0 {
		return ""
	}

	sort.Strings(found)

	return found[0]
}

// codexLine is what CodexStartIn reads of a line of a rollout's head.
type codexLine struct {
	Timestamp time.Time `json:"timestamp"`
	Type      string    `json:"type"`
	Payload   struct {
		Type    string `json:"type"`
		Role    string `json:"role"`
		Model   string `json:"model"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		Tools json.RawMessage `json:"tools"`
		Info  *struct {
			Last struct {
				Input int `json:"input_tokens"`
			} `json:"last_token_usage"`
		} `json:"info"`
	} `json:"payload"`
}

// CodexStartIn is StartIn for a Codex rollout: the first request's input tokens (its first token count) and what the
// rollout records before it, Codex's base instructions, its skill list, AGENTS.md, the tool definitions and the first
// message the thread was given. A rollout with no token count yet has no start.
func CodexStartIn(path string) (Start, error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return Start{}, err
	}
	defer func() { _ = f.Close() }()

	st := Start{Codex: true}
	developer, prompt := 0, false
	rd := bufio.NewReaderSize(io.LimitReader(f, startReadMax), 256<<10)

	for {
		raw, err := rd.ReadBytes('\n')
		if len(raw) > 0 {
			var l codexLine
			if json.Unmarshal(raw, &l) == nil {
				p := l.Payload

				switch {
				case l.Type == "event_msg" && p.Type == "token_count" && p.Info != nil && p.Info.Last.Input > 0:
					st.At, st.Context = l.Timestamp, p.Info.Last.Input
					st.finish()

					return st, nil
				case l.Type == "turn_context" && st.Model == "":
					st.Model = p.Model
				case l.Type == "response_item" && p.Type == "additional_tools":
					st.add(StartTools, "the tool definitions", len([]rune(string(p.Tools))))
				case l.Type == "response_item" && p.Type == "message":
					st.codexMessage(p.Role, p.Content, &developer, &prompt)
				}
			}
		}

		if errors.Is(err, io.EOF) {
			return Start{}, nil
		}

		if err != nil {
			return Start{}, err
		}
	}
}

// codexMessage sizes one message of a rollout's head: the first developer message is Codex's base instructions, one
// that opens with <skills_instructions> the skill list, the others Codex's own; a user message that opens with
// "# AGENTS.md instructions" is AGENTS.md, the first other one the role's boot.
func (st *Start) codexMessage(role string, content []struct {
	Text string `json:"text"`
}, developer *int, prompt *bool,
) {
	var b strings.Builder
	for _, c := range content {
		b.WriteString(c.Text)
	}

	text := b.String()
	n := len([]rune(text))

	switch {
	case role == "developer" && strings.HasPrefix(text, "<skills_instructions>"):
		st.add(StartSkills, "the skill list", n)
	case role == "developer" && *developer == 0:
		*developer++
		st.add(StartInstructions, "Codex's base instructions", n)
	case role == "developer":
		st.add(StartInstructions, "Codex's other instructions", n)
	case role == "user" && strings.HasPrefix(text, "# AGENTS.md instructions"):
		st.add(StartInstructions, "AGENTS.md", n)
	case role == "user" && !*prompt && !strings.HasPrefix(text, "<environment_context>"):
		*prompt = true
		st.add(StartPrompt, "the first message (the role's boot)", n)
	}
}
