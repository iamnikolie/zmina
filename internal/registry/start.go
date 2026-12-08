package registry

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// startReadMax is how much of a transcript's head StartIn reads for its first turn: a fresh session's first reply
// follows its instructions, skill list and hook output, some hundred kilobytes; past this the head is not a start.
const startReadMax = 8 << 20

// charsPerToken turns the characters of a part of a fresh session's prefix into tokens: measured on Claude Opus
// transcripts against Claude Code's /context, mixed English and Cyrillic text, 2.2 to 3.1 characters a token.
const charsPerToken = 2.6

// Start is what a session's transcript says of its fresh start: how full its first turn's request was, and of what.
type Start struct {
	// At is when the first reply came; Context how many tokens its request held (input, cache read and cache write),
	// 0 when the session has no reply yet.
	At      time.Time
	Context int
	Model   string
	// Parts are the pieces of the prefix the transcript records before the first reply, largest first; Rest is what
	// they leave of Context: Claude Code's own system prompt and tool definitions, which it does not record.
	Parts []StartPart
	Rest  int
	// Codex is set for a Codex thread's start (CodexStartIn): its parts are Codex's, and so is the advice on them.
	Codex bool
}

// StartPart is one piece of a fresh session's prefix.
type StartPart struct {
	// Kind is memory (MEMORY.md, the auto memory index), instructions (a CLAUDE.md or a rules file), skills (the skill
	// list), hook (a SessionStart hook's output), lists (the deferred tools, agents and MCP servers' instructions) or
	// prompt (the first message the session was given, its boot).
	Kind string
	// Label names it for a reader: a path, a hook's command, or the kind in words.
	Label string
	Chars int
	// Tokens is Chars as tokens, an estimate (charsPerToken).
	Tokens int
}

// Start kinds.
const (
	StartMemory       = "memory"
	StartInstructions = "instructions"
	StartSkills       = "skills"
	StartHook         = "hook"
	StartLists        = "lists"
	StartPrompt       = "prompt"
	// StartTools is a Codex thread's tool definitions, the MCP servers' and plugins' among them.
	StartTools = "tools"
)

// Start reads the fresh start of a session's transcript; a session with no transcript yet has none.
func (r *Registry) Start(sessionID string) (Start, error) {
	path := r.transcript(sessionID)
	if path == "" {
		return Start{}, nil
	}

	return StartIn(path)
}

// startLine is what StartIn reads of a line of the transcript's head.
type startLine struct {
	Type       string          `json:"type"`
	Sidechain  bool            `json:"isSidechain"`
	APIError   bool            `json:"isApiErrorMessage"`
	Meta       bool            `json:"isMeta"`
	Timestamp  time.Time       `json:"timestamp"`
	Attachment json.RawMessage `json:"attachment"`
	Message    struct {
		Model   string          `json:"model"`
		Content json.RawMessage `json:"content"`
		Usage   *struct {
			Input         int `json:"input_tokens"`
			CacheCreation int `json:"cache_creation_input_tokens"`
			CacheRead     int `json:"cache_read_input_tokens"`
		} `json:"usage"`
	} `json:"message"`
}

// attachment is the part of a transcript attachment StartIn sizes, by its type.
type attachment struct {
	Type string `json:"type"`
	// Files are an instructions attachment's: each CLAUDE.md, rules file and MEMORY.md loaded.
	Files []struct {
		Path    string `json:"path"`
		Type    string `json:"type"`
		Content string `json:"content"`
	} `json:"files"`
	// Content is a skill listing's text, or a hook's when it printed plain text.
	Content json.RawMessage `json:"content"`
	// Stdout and Command are a hook's: its output (JSON with additionalContext, or the text) and what ran.
	Stdout  string `json:"stdout"`
	Command string `json:"command"`
	// AddedLines and AddedBlocks are the deferred tool and agent lists and the MCP servers' instructions.
	AddedLines  []string `json:"addedLines"`
	AddedBlocks []string `json:"addedBlocks"`
}

// StartIn is Start for a transcript named by its path. It reads the head up to the first reply of the main
// conversation: a session that has none yet has no start (Context 0), and neither has a head past startReadMax.
func StartIn(path string) (Start, error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return Start{}, err
	}
	defer func() { _ = f.Close() }()

	var (
		st     Start
		prompt bool
	)

	rd := bufio.NewReaderSize(io.LimitReader(f, startReadMax), 256<<10)

	for {
		raw, err := rd.ReadBytes('\n')
		if len(raw) > 0 {
			var l startLine
			if json.Unmarshal(raw, &l) == nil && !l.Sidechain {
				switch {
				case l.Type == "assistant" && l.Message.Usage != nil && !l.APIError:
					u := l.Message.Usage
					st.At, st.Model = l.Timestamp, l.Message.Model
					st.Context = u.Input + u.CacheCreation + u.CacheRead
					st.finish()

					return st, nil
				case l.Type == "attachment" && len(l.Attachment) > 0:
					st.attach(l.Attachment)
				case l.Type == "user" && !l.Meta && !prompt:
					prompt = true
					if n := len([]rune(contentText(l.Message.Content))); n > 0 {
						st.add(StartPrompt, "the first message (the role's boot)", n)
					}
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

// attach sizes one attachment of the head; kinds it does not know are left to Rest.
func (st *Start) attach(raw json.RawMessage) {
	var a attachment
	if json.Unmarshal(raw, &a) != nil {
		return
	}

	switch a.Type {
	case "instructions":
		for _, f := range a.Files {
			kind := StartInstructions
			if strings.EqualFold(filepath.Base(f.Path), "MEMORY.md") {
				kind = StartMemory
			}

			st.add(kind, f.Path, len([]rune(f.Content)))
		}
	case "skill_listing":
		st.add(StartSkills, "the skill list", len([]rune(contentText(a.Content))))
	case "hook_success":
		if text := hookText(a); text != "" {
			st.add(StartHook, "hook "+hookLabel(a.Command), len([]rune(text)))
		}
	case "deferred_tools_delta", "agent_listing_delta", "mcp_instructions_delta":
		n := 0
		for _, s := range append(a.AddedLines, a.AddedBlocks...) {
			n += len([]rune(s)) + 1
		}

		st.add(StartLists, "the tool, agent and MCP lists", n)
	}
}

// add counts a part, one entry a label: the lists come in three attachments.
func (st *Start) add(kind, label string, chars int) {
	if chars <= 0 {
		return
	}

	for i := range st.Parts {
		if st.Parts[i].Label == label {
			st.Parts[i].Chars += chars

			return
		}
	}

	st.Parts = append(st.Parts, StartPart{Kind: kind, Label: label, Chars: chars})
}

// finish turns the parts' characters into tokens, sorts them largest first and sets Rest.
func (st *Start) finish() {
	// A tokenizer that packs more characters a token than charsPerToken (Codex's models do, about four and a half)
	// would make the parts add up to more than the request held: they are scaled down to it then.
	per, chars := charsPerToken, 0
	for _, p := range st.Parts {
		chars += p.Chars
	}

	if st.Context > 0 && float64(chars)/per > float64(st.Context) {
		per = float64(chars) / float64(st.Context)
	}

	sum := 0

	for i := range st.Parts {
		st.Parts[i].Tokens = int(float64(st.Parts[i].Chars) / per)
		sum += st.Parts[i].Tokens
	}

	for i := 1; i < len(st.Parts); i++ {
		for j := i; j > 0 && st.Parts[j].Tokens > st.Parts[j-1].Tokens; j-- {
			st.Parts[j], st.Parts[j-1] = st.Parts[j-1], st.Parts[j]
		}
	}

	st.Rest = max(st.Context-sum, 0)
}

// hookText is what a SessionStart hook put into the session: the additionalContext of its JSON output, else its
// plain output.
func hookText(a attachment) string {
	if text := contentText(a.Content); text != "" {
		return text
	}

	var out struct {
		Specific struct {
			Context string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}

	if json.Unmarshal([]byte(a.Stdout), &out) == nil {
		return out.Specific.Context
	}

	return strings.TrimSpace(a.Stdout)
}

// hookLabel is a hook's command, cut to fit a line.
func hookLabel(command string) string {
	command = strings.Join(strings.Fields(command), " ")
	if r := []rune(command); len(r) > 60 {
		return string(r[:59]) + "…"
	}

	return command
}

// contentText is a message's or an attachment's content as text: a string, or the text of its parts.
func contentText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}

	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}

	var parts []json.RawMessage
	if json.Unmarshal(raw, &parts) != nil {
		return ""
	}

	var out []string

	for _, p := range parts {
		var text string
		if json.Unmarshal(p, &text) == nil {
			out = append(out, text)

			continue
		}

		var block struct {
			Text string `json:"text"`
		}

		if json.Unmarshal(p, &block) == nil && block.Text != "" {
			out = append(out, block.Text)
		}
	}

	return strings.Join(out, "\n")
}
