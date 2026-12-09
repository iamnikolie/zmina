package antigravity

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

// The test binary doubles as a fake agy acp --stdio: newline-delimited JSON-RPC with the shapes agy 1.5.27 sent, no
// model, no account, no network. It logs its argv and every line it reads to $ZMINA_AGY_TEST_LOG.
//
// A prompt whose text holds "run" asks for permission first (a string id, as agy sends) and waits for the answer;
// one whose text holds "quota" fails with a rate-limit error.
func TestMain(m *testing.M) {
	if os.Getenv("ZMINA_AGY_TEST_CHILD") == "1" {
		fakeAgent()
		os.Exit(0)
	}

	os.Exit(m.Run())
}

func fakeAgent() {
	logf, _ := os.OpenFile(os.Getenv("ZMINA_AGY_TEST_LOG"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	defer func() { _ = logf.Close() }()

	argv, _ := json.Marshal(os.Args[1:])
	_, _ = fmt.Fprintf(logf, "argv %s\n", argv)

	dec, enc := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	read := func() (message, bool) {
		var raw json.RawMessage
		if dec.Decode(&raw) != nil {
			return message{}, false
		}

		_, _ = fmt.Fprintf(logf, "%s\n", raw)

		var msg message
		_ = json.Unmarshal(raw, &msg)

		return msg, true
	}
	update := func(sid string, u map[string]any) {
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": sid, "update": u}})
	}
	answer := func(id json.RawMessage, result any) {
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}

	for {
		msg, ok := read()
		if !ok {
			return
		}

		if len(msg.ID) == 0 {
			continue
		}

		var p struct {
			SessionID string `json:"sessionId"`
			Prompt    []struct {
				Text string `json:"text"`
			} `json:"prompt"`
		}

		_ = json.Unmarshal(msg.Params, &p)

		switch msg.Method {
		case "initialize":
			resume := any(map[string]any{})
			if os.Getenv("ZMINA_AGY_TEST_NORESUME") == "1" {
				resume = nil
			}

			answer(msg.ID, map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{
				"loadSession": true, "sessionCapabilities": map[string]any{"resume": resume},
				"_meta": map[string]any{"antigravity": map[string]any{"systemPrompt": map[string]any{"append": true}}}}})
		case "session/new", "session/resume", "session/load":
			sid := p.SessionID
			if sid == "" {
				sid = "fake-session"
			}

			answer(msg.ID, map[string]any{"sessionId": sid, "models": map[string]any{"availableModels": []any{
				map[string]string{"modelId": "gemini-4-neon-high"}, map[string]string{"modelId": "gemini-4-neon-low"}},
				"currentModelId": "gemini-4-neon-low"}})
			update(sid, map[string]any{"sessionUpdate": "usage_update", "used": 0, "size": 1048576})
		case "session/prompt":
			text := ""
			if len(p.Prompt) > 0 {
				text = p.Prompt[0].Text
			}

			if strings.Contains(text, "quota") {
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": 429, "message": "RESOURCE_EXHAUSTED: rate limit"}})
				continue
			}

			reply := "ok"

			if strings.Contains(text, "run") {
				update(p.SessionID, map[string]any{"sessionUpdate": "tool_call", "toolCallId": "call_1", "kind": "execute", "title": "echo hi", "status": "pending"})
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": "1", "method": "session/request_permission", "params": map[string]any{
					"sessionId": p.SessionID, "toolCall": map[string]any{"toolCallId": "call_1", "kind": "execute", "title": "echo hi"},
					"options": []any{map[string]string{"optionId": "allow", "name": "Allow", "kind": "allow_once"},
						map[string]string{"optionId": "deny", "name": "Deny", "kind": "reject_once"}}}})

				got, ok := read()
				if !ok {
					return
				}

				reply = "answered " + string(got.Result)
			}

			update(p.SessionID, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": reply}})
			update(p.SessionID, map[string]any{"sessionUpdate": "usage_update", "used": 1234, "size": 1048576})
			// The counts of a live turn: input apart from cache reads, output with the thinking in it.
			answer(msg.ID, map[string]any{"stopReason": "end_turn", "usage": map[string]int{"inputTokens": 3154, "outputTokens": 23,
				"cachedReadTokens": 7216, "cachedWriteTokens": 0, "thoughtTokens": 21, "totalTokens": 10393}})
		default:
			answer(msg.ID, map[string]any{})
		}
	}
}
