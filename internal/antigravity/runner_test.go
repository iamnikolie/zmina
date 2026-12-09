package antigravity

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestArgvMapsSandboxAndApproval(t *testing.T) {
	for _, c := range []struct {
		sandbox, approval string
		args              []string
		want              []string
		err               string
	}{
		{want: []string{"acp", "--stdio"}},
		{approval: "on-request", sandbox: "danger-full-access", want: []string{"acp", "--stdio"}},
		{sandbox: "workspace-write", want: []string{"acp", "--stdio", "--sandbox"}},
		{approval: "never", want: []string{"acp", "--stdio", "--dangerously-skip-permissions"}},
		{args: []string{"--add-dir", "/extra"}, want: []string{"acp", "--stdio", "--add-dir", "/extra"}},
		{sandbox: "read-only", err: "no read-only mode"},
		{approval: "untrusted", err: "on-request or never"},
		{approval: "on-request", args: []string{"--dangerously-skip-permissions"}, err: "approval_policy: never"},
		{args: []string{"--sandbox=true"}, err: "sandbox: workspace-write"},
	} {
		got, err := Options{Sandbox: c.sandbox, Approval: c.approval, Args: c.args}.Argv()
		if c.err != "" {
			assert.ErrorContains(t, err, c.err, "%+v", c)
			continue
		}

		require.NoError(t, err, "%+v", c)
		assert.Equal(t, c.want, got, "%+v", c)
	}
}

func TestRunSubprocess(t *testing.T) {
	t.Setenv("ZMINA_AGY_TEST_CHILD", "1")
	log := filepath.Join(t.TempDir(), "wire.log")
	t.Setenv("ZMINA_AGY_TEST_LOG", log)

	bin, err := os.Executable()
	require.NoError(t, err)

	input, send := io.Pipe()
	defer func() { _ = input.Close() }()
	defer func() { _ = send.Close() }()

	reg := Registry{Dir: filepath.Join(t.TempDir(), "antigravity")}
	kit := &KitConfig{Rules: "Kit rule: be brief.", MCPServers: []json.RawMessage{json.RawMessage(`{"name":"docs","command":"docs-mcp","args":[],"env":[]}`)}}
	out := &syncBuffer{}
	finished := make(chan error, 1)

	go func() {
		finished <- Run(Options{Bin: bin, Name: "zm-dev", Role: "dev", Dir: t.TempDir(), Boot: "boot: run the brief",
			Model: "gemini-4-neon-high", Mode: "auto", Sandbox: "workspace-write", Approval: "on-request", Kit: kit, Registry: reg},
			input, out, io.Discard)
	}()

	seat := func(status string) func() bool {
		return func() bool { s, _ := reg.ByPID(os.Getpid()); return s != nil && s.Status == status }
	}

	// The boot's turn runs a tool: the bridge waits for the owner's answer, and a line that is not one is no consent.
	require.Eventually(t, seat("waiting"), 5*time.Second, 10*time.Millisecond)
	s, _ := reg.ByPID(os.Getpid())
	assert.Equal(t, "fake-session", s.SessionID)
	assert.Equal(t, "permission prompt", s.WaitingFor)
	_, _ = io.WriteString(send, "a line is not consent\n")
	_, _ = io.WriteString(send, "y\n")
	require.Eventually(t, seat("idle"), 5*time.Second, 10*time.Millisecond)

	last, err := reg.Last("fake-session")
	require.NoError(t, err)
	assert.True(t, last.Ended)
	assert.False(t, last.At.IsZero())
	assert.Equal(t, 1234, last.Context)

	// The boot's turn is in the usage journal, on the model the seat set, given to the role and its directory.
	turns, err := reg.UsageSessions(time.Time{})
	require.NoError(t, err)
	require.Len(t, turns, 1)
	assert.Equal(t, "gemini-4-neon-high", turns[0].Model)
	assert.Equal(t, "dev", turns[0].Role)
	assert.Equal(t, 10393, turns[0].Tokens.Total)
	assert.Equal(t, 23, turns[0].Message.Output)

	// A line zmina queued starts the next turn.
	s, _ = reg.ByPID(os.Getpid())
	require.Equal(t, InboxDir(reg.Dir, "zm-dev"), s.Inbox)
	id, err := Inbox{}.Post("", s, "[zmina] T-1 ready")
	require.NoError(t, err)
	require.Eventually(t, func() bool { ok, _ := Inbox{}.Delivered(s.Inbox, "", id); return ok }, 5*time.Second, 20*time.Millisecond)
	require.Eventually(t, func() bool { return strings.Contains(out.String(), "ok") }, 5*time.Second, 10*time.Millisecond)
	require.Eventually(t, seat("idle"), 5*time.Second, 10*time.Millisecond)

	_, _ = io.WriteString(send, "/exit\n")
	select {
	case err := <-finished:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("bridge did not exit")
	}

	gone, err := reg.ByPID(os.Getpid())
	require.NoError(t, err)
	assert.Nil(t, gone, "the bridge's snapshot goes with it")

	raw, err := os.ReadFile(log)
	require.NoError(t, err)

	wire := string(raw)
	assert.Contains(t, wire, `argv ["acp","--stdio","--sandbox"]`)
	assert.NotContains(t, wire, "--dangerously-skip-permissions", "on-request is asked in the bridge, never skipped")
	assert.Contains(t, wire, `"systemPrompt":{"append":"Kit rule: be brief."}`)
	assert.Contains(t, wire, `"mcpServers":[{"name":"docs","command":"docs-mcp","args":[],"env":[]}]`)
	assert.Contains(t, wire, `"method":"session/set_model","params":{"modelId":"gemini-4-neon-high","sessionId":"fake-session"}`)
	assert.Contains(t, wire, `"method":"session/set_mode","params":{"modeId":"auto","sessionId":"fake-session"}`)
	assert.Contains(t, wire, `"text":"boot: run the brief"`)
	assert.Contains(t, wire, `{"id":"1","jsonrpc":"2.0","result":{"outcome":{"optionId":"allow","outcome":"selected"}}}`,
		"the agent's string id goes back as it came")
	assert.Contains(t, out.String(), "[execute] echo hi")
	assert.Contains(t, out.String(), "[zmina agy: waiting]")
}

// syncBuffer is a bytes.Buffer the bridge writes while the test reads.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

// testRunner is a runner on a wire buffer, past initialize: what it sends is in wire, what it shows in out.
func testRunner(t *testing.T) (*runner, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()

	wire, out := new(bytes.Buffer), new(bytes.Buffer)
	r := newRunner(Options{Registry: Registry{Dir: t.TempDir()}, Dir: "/work"}, out, wire)
	r.canResume, r.canLoad, r.canAppend = true, true, true

	return r, wire, out
}

func respond(t *testing.T, r *runner, result string) {
	t.Helper()

	id, _ := json.Marshal(r.next)
	require.NoError(t, r.handle(message{ID: id, Result: json.RawMessage(result)}))
}

func respondError(r *runner, id int, e string) error {
	raw, _ := json.Marshal(id)
	return r.handle(message{ID: raw, Error: json.RawMessage(e)})
}

func idleSession(t *testing.T) (*runner, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()

	r, wire, out := testRunner(t)
	require.NoError(t, r.openSession(""))
	respond(t, r, `{"sessionId":"s1"}`)
	require.Equal(t, "idle", r.rec.Status)
	wire.Reset()

	return r, wire, out
}

func TestInitializeOpensOrTakesUpTheSession(t *testing.T) {
	caps := func(resume string) string {
		return `{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"sessionCapabilities":{` + resume +
			`},"_meta":{"antigravity":{"systemPrompt":{"append":true}}}}}`
	}

	r, wire, _ := testRunner(t)
	require.NoError(t, r.initialize())
	respond(t, r, caps(`"resume":{}`))
	assert.Contains(t, wire.String(), `"method":"session/new"`)
	assert.Contains(t, wire.String(), `"mcpServers":[]`, "no kit is an empty list, never null")
	assert.Contains(t, wire.String(), `"cwd":"/work"`)

	r, wire, _ = testRunner(t)
	r.o.Resume = "saved"
	require.NoError(t, r.initialize())
	respond(t, r, caps(`"resume":{}`))
	assert.Contains(t, wire.String(), `"method":"session/resume","params":{"cwd":"/work","mcpServers":[],"sessionId":"saved"}`)
	respond(t, r, `{}`)
	assert.Equal(t, "saved", r.rec.SessionID, "a resume that names no id keeps the one asked for")

	r, wire, _ = testRunner(t)
	r.o.Resume = "saved"
	require.NoError(t, r.initialize())
	respond(t, r, caps(``))
	assert.Contains(t, wire.String(), `"method":"session/load"`, "no resume: load")

	r, _, _ = testRunner(t)
	r.o.Resume = "saved"
	require.NoError(t, r.initialize())
	id, _ := json.Marshal(r.next)
	err := r.handle(message{ID: id, Result: json.RawMessage(`{"protocolVersion":1,"agentCapabilities":{}}`)})
	assert.ErrorContains(t, err, "neither resume nor load")

	r, _, _ = testRunner(t)
	require.NoError(t, r.initialize())
	id, _ = json.Marshal(r.next)
	err = r.handle(message{ID: id, Result: json.RawMessage(`{"protocolVersion":2}`)})
	assert.ErrorContains(t, err, "protocol version 2")
}

func TestKitRulesNeedTheAppend(t *testing.T) {
	r, _, _ := testRunner(t)
	r.o.Kit = &KitConfig{Rules: "rule"}
	r.canAppend = false
	assert.ErrorContains(t, r.openSession(""), "kit's rules cannot reach")
}

func TestBootIsTheFirstPromptAfterModelAndMode(t *testing.T) {
	r, wire, _ := testRunner(t)
	r.o.Boot, r.o.Model, r.o.Mode = "read the brief", "gemini-4-neon-low", "plan"
	require.NoError(t, r.openSession(""))
	respond(t, r, `{"sessionId":"s1","models":{"availableModels":[{"modelId":"gemini-4-neon-low"}]}}`)
	assert.Contains(t, wire.String(), `"method":"session/set_model"`)
	assert.NotContains(t, wire.String(), `"session/prompt"`)
	respond(t, r, `{}`)
	assert.Contains(t, wire.String(), `"method":"session/set_mode","params":{"modeId":"plan","sessionId":"s1"}`)
	respond(t, r, `{}`)
	assert.Contains(t, wire.String(), `"method":"session/prompt","params":{"prompt":[{"text":"read the brief","type":"text"}],"sessionId":"s1"}`)
	assert.Equal(t, "busy", r.rec.Status)
	respond(t, r, `{"stopReason":"end_turn"}`)
	assert.Equal(t, "idle", r.rec.Status)
	assert.True(t, r.rec.Turn.Ended)
	assert.False(t, r.rec.Turn.At.IsZero(), "a turn's end carries its time: the boot is over once one ended after the start")
}

func TestModelNotOfferedIsRefused(t *testing.T) {
	r, _, _ := testRunner(t)
	r.o.Model = "gemini-9"
	require.NoError(t, r.openSession(""))
	id, _ := json.Marshal(r.next)
	err := r.handle(message{ID: id, Result: json.RawMessage(`{"sessionId":"s1","models":{"availableModels":[{"modelId":"gemini-4-neon-high"}]}}`)})
	assert.ErrorContains(t, err, `model "gemini-9" is not one agy offers: gemini-4-neon-high`)
}

func permissionRequest(id string) message {
	return message{ID: json.RawMessage(id), Method: "session/request_permission", Params: json.RawMessage(`{"sessionId":"s1",
		"toolCall":{"kind":"execute","title":"rm -rf build"},
		"options":[{"optionId":"allow","kind":"allow_once"},{"optionId":"deny","kind":"reject_once"}]}`)}
}

func TestPermissionAnswers(t *testing.T) {
	r, wire, out := idleSession(t)
	require.NoError(t, r.input("clean the build"))
	require.NoError(t, r.handle(permissionRequest(`"1"`)))
	require.NoError(t, r.handle(permissionRequest(`"2"`)))
	assert.Equal(t, "waiting", r.rec.Status)
	assert.Contains(t, out.String(), "[execute] rm -rf build")
	wire.Reset()

	require.NoError(t, r.input("[zmina] a task is not consent"))
	assert.Empty(t, wire.String())
	require.NoError(t, r.input("n"))
	assert.Contains(t, wire.String(), `"id":"1","jsonrpc":"2.0","result":{"outcome":{"optionId":"deny","outcome":"selected"}}`)
	assert.Equal(t, "waiting", r.rec.Status, "the request that waited behind is asked next")
	require.NoError(t, r.input("y"))
	assert.Contains(t, wire.String(), `"id":"2","jsonrpc":"2.0","result":{"outcome":{"optionId":"allow","outcome":"selected"}}`)
	assert.Equal(t, "busy", r.rec.Status)
	assert.Nil(t, r.request)
}

func TestPermissionWithNoSuchOptionStaysOpen(t *testing.T) {
	r, wire, out := idleSession(t)
	require.NoError(t, r.input("go"))
	require.NoError(t, r.handle(message{ID: json.RawMessage(`"1"`), Method: "session/request_permission",
		Params: json.RawMessage(`{"sessionId":"s1","options":[{"optionId":"deny","kind":"reject_once"}]}`)}))
	wire.Reset()
	require.NoError(t, r.input("y"))
	assert.Empty(t, wire.String())
	assert.NotNil(t, r.request)
	assert.Contains(t, out.String(), "no such option")
}

func TestCancelAnswersOpenRequestsAndCancelsTheTurn(t *testing.T) {
	r, wire, _ := idleSession(t)
	require.NoError(t, r.input("go"))
	prompt := r.prompt
	require.NoError(t, r.handle(permissionRequest(`"1"`)))
	require.NoError(t, r.handle(permissionRequest(`"2"`)))
	wire.Reset()
	require.NoError(t, r.input("cancel"))
	assert.Contains(t, wire.String(), `"id":"1","jsonrpc":"2.0","result":{"outcome":{"outcome":"cancelled"}}`)
	assert.Contains(t, wire.String(), `"id":"2","jsonrpc":"2.0","result":{"outcome":{"outcome":"cancelled"}}`)
	assert.Contains(t, wire.String(), `"method":"session/cancel","params":{"sessionId":"s1"}`)
	assert.Equal(t, "busy", r.rec.Status, "the turn ends when agy answers its prompt")
	id, _ := json.Marshal(prompt)
	require.NoError(t, r.handle(message{ID: id, Result: json.RawMessage(`{"stopReason":"cancelled"}`)}))
	assert.Equal(t, "idle", r.rec.Status)
}

func TestOtherAgentRequestsAreRefused(t *testing.T) {
	r, wire, _ := idleSession(t)
	require.NoError(t, r.handle(message{ID: json.RawMessage(`"7"`), Method: "fs/read_text_file", Params: json.RawMessage(`{}`)}))
	assert.Contains(t, wire.String(), `"error":{"code":-32601,"message":"zmina's bridge does not serve fs/read_text_file"},"id":"7"`)
	assert.Equal(t, "idle", r.rec.Status)
}

func TestTurnErrorEndsTheTurnNotTheBridge(t *testing.T) {
	r, _, out := idleSession(t)
	require.NoError(t, r.input("go"))
	require.NoError(t, respondError(r, r.prompt, `{"code":429,"message":"RESOURCE_EXHAUSTED: quota exceeded. Error ID: abc123"}`))
	assert.Equal(t, "idle", r.rec.Status)
	last, err := r.o.Registry.Last("s1")
	require.NoError(t, err)
	assert.True(t, last.Ended)
	assert.Contains(t, last.Error, "quota")
	assert.Equal(t, "abc123", last.ErrorID)
	assert.Contains(t, out.String(), "agy usage says when it resets")

	require.NoError(t, r.input("again"))
	assert.Equal(t, "busy", r.rec.Status)
	assert.Empty(t, r.rec.Turn.Error, "a new turn clears the last one's error")
}

func TestSessionErrorEndsTheBridgeWithAHint(t *testing.T) {
	r, _, _ := testRunner(t)
	require.NoError(t, r.openSession(""))
	err := respondError(r, r.next, `{"code":-32000,"message":"Authentication required"}`)

	var e *RPCError
	require.ErrorAs(t, err, &e)
	assert.Equal(t, KindAuth, e.Kind)
	assert.ErrorContains(t, err, "log in")
}

func TestUpdatesShowTextAndToolsOfThisSessionOnly(t *testing.T) {
	r, _, out := idleSession(t)
	upd := func(sid, u string) {
		require.NoError(t, r.handle(message{Method: "session/update", Params: json.RawMessage(`{"sessionId":"` + sid + `","update":` + u + `}`)}))
	}
	upd("s1", `{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"hidden thought"}}`)
	upd("s1", `{"sessionUpdate":"tool_call","kind":"execute","title":"go test","status":"in_progress"}`)
	upd("s1", `{"sessionUpdate":"tool_call_update","title":"go test","status":"failed"}`)
	upd("s1", `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"done here"}}`)
	upd("other", `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"not ours"}}`)
	upd("s1", `{"sessionUpdate":"usage_update","used":9550,"size":1048576}`)

	assert.Contains(t, out.String(), "[execute] go test")
	assert.Contains(t, out.String(), "[failed] go test")
	assert.Contains(t, out.String(), "done here")
	assert.NotContains(t, out.String(), "hidden thought")
	assert.NotContains(t, out.String(), "not ours")
	last, err := r.o.Registry.Last("s1")
	require.NoError(t, err)
	assert.Equal(t, 9550, last.Context)
}

func TestConsoleLines(t *testing.T) {
	r, wire, out := idleSession(t)
	require.NoError(t, r.input("/compact"))
	assert.Contains(t, wire.String(), `"text":"/compact"`, "agy runs its own slash commands")
	require.NoError(t, r.input("typed while busy"))
	assert.Contains(t, out.String(), "Antigravity is busy")
	respond(t, r, `{"stopReason":"end_turn"}`)

	wire.Reset()
	require.NoError(t, r.input("/clear"))
	assert.Contains(t, wire.String(), `"method":"session/new"`)
	assert.Empty(t, r.rec.SessionID)
	respond(t, r, `{"sessionId":"s2"}`)
	assert.Equal(t, "s2", r.rec.SessionID)
	assert.Equal(t, "idle", r.rec.Status)
}

func TestStrayAnswersAreIgnored(t *testing.T) {
	r, _, _ := idleSession(t)
	require.NoError(t, r.handle(message{ID: json.RawMessage(`99`), Result: json.RawMessage(`{}`)}))
	require.NoError(t, r.handle(message{ID: json.RawMessage(`"x"`), Result: json.RawMessage(`{}`)}))
	require.NoError(t, r.handle(message{Method: "session/update", Params: json.RawMessage(`not json`)}))
	assert.Equal(t, "idle", r.rec.Status)
}
