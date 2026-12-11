package registry

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

// recordTail is how much of a transcript's end LastTurnRecord reads: a turn's tool results can be big, and its start must be in it.
const recordTail = 16 << 20

// TurnRecord is what a conversation's last turn did, as its transcript says: the line that started it, the words it ended on, the
// files its tool calls wrote and the tasks its shell commands named. Never what a tool returned: a result is read for nothing.
type TurnRecord struct {
	// ID is the uuid of the turn's last reply (its newest line when it has none): the same however often the turn is read, and
	// whatever closing lines Claude Code writes after it; another for the next turn.
	ID string
	// Started is when the line that started the turn was written, Ended when its newest line was.
	Started, Ended time.Time
	// Asked is the text of the line that started the turn, without zmina's tags and wrappers; empty when that line is not in the
	// part read (Cut). More counts the lines that came while the turn ran (a queued line, a peer's message).
	Asked string
	More  int
	// Answered is the text of the turn's last reply; empty when it ended in no words or on an API error.
	Answered string
	// Wrote are the files the turn's Write, Edit, MultiEdit and NotebookEdit calls named, each once, in the order called.
	Wrote []string
	// Tasks are the tasks the turn's shell commands ran a zmina task command on (zmina task done T-5), each once.
	Tasks []string
	// Cut is true when the line that started the turn is not in the part read.
	Cut bool
}

// taskCommand is a zmina task command and the task it names, in a shell command: zmina task done T-5, zmina --crew x task note T-5.
var taskCommand = regexp.MustCompile(`\bzmina(?:\s+--?[a-z-]+(?:[ =]\S+)?)*\s+task\s+[a-z][a-z-]*\s+(?:--?[a-z-]+\s+)*(T-[0-9]+)\b`)

// writeTools are the tools whose calls write a file, with the input field that names it.
var writeTools = map[string]string{"Write": "file_path", "Edit": "file_path", "MultiEdit": "file_path", "NotebookEdit": "notebook_path"}

// LastTurnRecord reads what the newest turn of the conversation at path did (a hook's transcript_path). Subagents' lines are left
// out: what a subagent wrote shows in the call that ran it, not here.
func LastTurnRecord(path string) (TurnRecord, error) {
	f, err := os.Open(path)
	if err != nil {
		return TurnRecord{}, err
	}
	defer func() { _ = f.Close() }()

	st, err := f.Stat()
	if err != nil {
		return TurnRecord{}, err
	}

	off := max(st.Size()-recordTail, 0)

	tail := make([]byte, st.Size()-off)
	if _, err := f.ReadAt(tail, off); err != nil && !errors.Is(err, io.EOF) {
		return TurnRecord{}, err
	}

	raw := bytes.Split(tail, []byte("\n"))
	if off > 0 {
		raw = raw[1:]
	}

	lines := make([]line, 0, len(raw))

	for _, b := range raw {
		var l line
		if len(bytes.TrimSpace(b)) == 0 || json.Unmarshal(b, &l) != nil || l.Sidechain {
			continue
		}

		lines = append(lines, l)
	}

	return turnRecord(lines), nil
}

// startsTurn reports a line that starts a turn of the conversation, as opening reads it: a prompt, a line zmina delivered, a
// peer's message. A finished background agent and a compaction's summary carry on the turn before them, and a command typed at
// the prompt starts no work.
func startsTurn(l *line) bool {
	if l.Type != "user" {
		return false
	}

	trigger, _, _ := l.classify()
	if trigger == "" || trigger == TriggerAgent || trigger == TriggerCompact {
		return false
	}

	return trigger != TriggerOwner || !strings.HasPrefix(strings.TrimSpace(l.text()), "<")
}

// endsTurn reports a line that ends a turn: an end_turn reply, or the turn's closing system line.
func endsTurn(l *line) bool {
	return closesTurn(l) || l.Type == "assistant" && (l.Message.StopReason == "end_turn" || l.Message.StopReason == "stop_sequence")
}

// turnRecord reads the newest turn of lines: from the first line that started it after the turn before ended, to the end.
func turnRecord(lines []line) TurnRecord {
	start, opened := 0, false

	for i := len(lines) - 1; i >= 0; i-- {
		l := &lines[i]
		if opened && endsTurn(l) {
			break
		}

		if startsTurn(l) {
			start, opened = i, true
		}
	}

	var rec TurnRecord

	if len(lines) == 0 {
		return rec
	}

	turn := lines[start:]
	rec.ID, rec.Ended = turn[len(turn)-1].UUID, turn[len(turn)-1].Timestamp

	if !opened {
		rec.Cut = true
	} else {
		_, rec.Asked = openingText(strings.TrimSpace(turn[0].text()))
		rec.Started = turn[0].Timestamp

		for i := 1; i < len(turn); i++ {
			if startsTurn(&turn[i]) {
				rec.More++
			}
		}
	}

	var replyID string

	rec.Answered, replyID = lastReply(turn)
	if replyID != "" {
		rec.ID = replyID
	}

	for i := range turn {
		if turn[i].Type != "assistant" {
			continue
		}

		for _, call := range turnCalls(&turn[i]) {
			if field, ok := writeTools[call.Name]; ok {
				var in map[string]any
				if json.Unmarshal(call.Input, &in) == nil {
					if p, ok := in[field].(string); ok && p != "" && !slices.Contains(rec.Wrote, p) {
						rec.Wrote = append(rec.Wrote, p)
					}
				}
			}

			if call.Name == "Bash" {
				var in struct {
					Command string `json:"command"`
				}

				if json.Unmarshal(call.Input, &in) == nil {
					for _, m := range taskCommand.FindAllStringSubmatch(in.Command, -1) {
						if !slices.Contains(rec.Tasks, m[1]) {
							rec.Tasks = append(rec.Tasks, m[1])
						}
					}
				}
			}
		}
	}

	return rec
}

// lastReply is the text of the turn's newest reply that has words: the text blocks of its message, which Claude Code writes a line
// a block, and the uuid of its newest line. An API error is no reply.
func lastReply(turn []line) (string, string) {
	for i := len(turn) - 1; i >= 0; i-- {
		l := &turn[i]
		if l.Type != "assistant" || l.APIError {
			continue
		}

		text := strings.TrimSpace(l.text())
		if text == "" {
			continue
		}

		parts := []string{text}

		for j := i - 1; j >= 0 && l.Message.ID != ""; j-- {
			p := &turn[j]
			if p.Type != "assistant" || p.Message.ID != l.Message.ID {
				break
			}

			if t := strings.TrimSpace(p.text()); t != "" {
				parts = append([]string{t}, parts...)
			}
		}

		return strings.Join(parts, "\n\n"), l.UUID
	}

	return "", ""
}

// toolCall is a tool_use block of a reply: the tool and what it was asked, never its result.
type toolCall struct {
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

// turnCalls are the tool calls a reply's line makes.
func turnCalls(l *line) []toolCall {
	var parts []struct {
		Type string `json:"type"`
		toolCall
	}

	if json.Unmarshal(l.Message.Content, &parts) != nil {
		return nil
	}

	var out []toolCall

	for _, p := range parts {
		if p.Type == "tool_use" {
			out = append(out, p.toolCall)
		}
	}

	return out
}
