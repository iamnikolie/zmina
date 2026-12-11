package registry

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"time"
)

// ToolLoop is the observable evidence only. No command, tool result or
// content fingerprint leaves the transcript reader or bridge process.
type ToolLoop struct {
	Count int
	Since time.Time
	Last  time.Time
}

// FailureRun compares consecutive completed foreground failures in one turn.
// Successful calls, new input and new turns reset the run. Counting unique
// call IDs avoids treating a repeated protocol frame as another attempt.
type FailureRun struct {
	last  [32]byte
	ids   map[string]bool
	since time.Time
}

func (r *FailureRun) Failed(id, input, result string, at time.Time) *ToolLoop {
	if id == "" || input == "" || result == "" || at.IsZero() {
		*r = FailureRun{}
		return nil
	}
	digest := sha256.Sum256([]byte(input + "\x00" + result))
	if r.ids == nil || digest != r.last {
		*r = FailureRun{last: digest, ids: map[string]bool{}, since: at}
	}
	// Bound the bridge's memory even when a single turn never ends.
	if len(r.ids) < 16 {
		r.ids[id] = true
	}
	if len(r.ids) < 3 {
		return nil
	}
	return &ToolLoop{Count: len(r.ids), Since: r.since, Last: at}
}

type toolBlock struct {
	Type    string          `json:"type"`
	Name    string          `json:"name"`
	ID      string          `json:"id"`
	Call    string          `json:"tool_use_id"`
	Input   json.RawMessage `json:"input"`
	Content json.RawMessage `json:"content"`
	Failed  bool            `json:"is_error"`
}

// Only an unambiguous single call and its failed result can count.
// Skip background jobs and deliberate shell waits. A changed input, result,
// new prompt, success, compaction or concurrent calls end the sequence.
func repeatedFailures(lines []line) *ToolLoop {
	var run FailureRun
	var pending toolBlock
	var loop *ToolLoop
	for _, l := range lines[max(0, len(lines)-32):] {
		switch l.Type {
		case "system":
			if l.Subtype != "compact_boundary" && !closesTurn(&l) {
				continue
			}
		case "assistant", "user":
			var blocks []toolBlock
			raw := l.Message.Content
			if bytes.Contains(raw, []byte(`"tool_`)) && json.Unmarshal(raw, &blocks) == nil {
				var call toolBlock
				for _, b := range blocks {
					if b.Type == "thinking" || b.Type == "text" && l.Type == "assistant" {
						continue
					}
					if call.Type != "" {
						call = toolBlock{}
						break
					}
					call = b
				}
				if l.Type == "assistant" && call.Type == "tool_use" && call.Name != "" && call.ID != "" && len(call.Input) > 0 {
					var opts struct {
						Command    string `json:"command"`
						Background bool   `json:"run_in_background"`
					}
					if pending.ID == "" && json.Unmarshal(call.Input, &opts) == nil && !opts.Background && !WaitCall(opts.Command) {
						pending = call
						continue
					}
				}
				if l.Type == "user" && call.Type == "tool_result" && call.Failed && call.Call != "" && call.Call == pending.ID &&
					len(call.Content) > 0 && string(call.Content) != "null" && string(call.Content) != `""` {
					loop = run.Failed(call.Call, pending.Name+"\x00"+string(pending.Input), string(call.Content), l.Timestamp)
					pending = toolBlock{}
					continue
				}
			}
		default:
			continue
		}
		run, pending, loop = FailureRun{}, toolBlock{}, nil
	}
	if pending.ID != "" {
		return nil
	}
	return loop
}
