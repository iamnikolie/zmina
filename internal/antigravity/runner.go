package antigravity

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/bridge"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/registry"
)

// Options configure one agy acp process and the role session it holds.
type Options struct {
	// Bin is the agy executable; Name the role's session name, Role its crew key; Dir the working directory.
	Bin, Name, Role, Dir string
	// Resume is the agy session to resume, empty for a new one.
	Resume string
	// Boot is the start's boot, the session's first prompt; empty sends none.
	Boot string
	// Model is an id agy's models list names (gemini-4-neon-high); Mode one of its modes (accept-edits, auto, plan).
	Model, Mode string
	// Sandbox and Approval are the seat's sandbox and approval_policy: crew.AntigravityAccess maps them to agy's flags.
	Sandbox, Approval string
	// Args are more agy acp flags from the crew file.
	Args     []string
	Registry Registry
	// Kit is the role's kit config (--kit-config), nil without one.
	Kit *KitConfig
}

// Argv is agy's command line: acp over stdio, the flags the seat's sandbox and approval policy come to, then its args.
// The two access flags come only from those settings: an args list that carries one is refused.
func (o Options) Argv() ([]string, error) {
	access, err := crew.AntigravityAccess(o.Sandbox, o.Approval)
	if err != nil {
		return nil, err
	}

	for _, a := range o.Args {
		flag, _, _ := strings.Cut(a, "=")
		switch flag {
		case "--dangerously-skip-permissions":
			return nil, errors.New("args: --dangerously-skip-permissions comes only from approval_policy: never")
		case "--sandbox":
			return nil, errors.New("args: --sandbox comes only from sandbox: workspace-write")
		}
	}

	return slices.Concat([]string{"acp", "--stdio"}, access, o.Args), nil
}

type message struct {
	JSONRPC string          `json:"jsonrpc,omitempty"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   json.RawMessage `json:"error,omitempty"`
}

type runner struct {
	o   Options
	out io.Writer
	enc *json.Encoder
	rec Record
	// next is the bridge's last request id; pending what each open one asked. The agent's own requests carry ids of
	// their own (strings in agy), echoed back as they came.
	next    int
	pending map[int]string
	// request is the permission request the owner answers now; requests those that wait behind it.
	request  *message
	requests []message
	// prompt is the id of the session/prompt the session's turn runs on, 0 when no turn runs.
	prompt int
	// What initialize said agy can do.
	canResume, canLoad, canAppend bool
	// models are the ids session/new offered, to check the seat's model against; model the one the session runs on.
	models []string
	model  string
	// turn names the running turn in the usage journal; account is its accounting record, tokens aside.
	turn    string
	account registry.Message
}

// Run serves a line-oriented console in tmux over agy acp --stdio. A turn's life comes from the JSON-RPC wire, never
// from the screen.
func Run(o Options, input io.Reader, output, stderr io.Writer) error {
	argv, err := o.Argv()
	if err != nil {
		return err
	}

	cmd := exec.Command(o.Bin, argv...)
	cmd.Dir, cmd.Stderr = o.Dir, stderr
	// The pane's environment goes on as it is: zmina started it with $ZMINA_ROLE and $ZMINA_CREW, which the
	// commands agy runs for the seat need.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	pipe, err := cmd.StdinPipe()
	if err != nil {
		return err
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("agy acp: %w", err)
	}

	defer func() {
		// Closing stdin ends agy acp; one that does not end goes with its process group.
		_ = pipe.Close()
		exited := make(chan struct{})

		go func() { _ = cmd.Wait(); close(exited) }()

		select {
		case <-exited:
		case <-time.After(2 * time.Second):
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			<-exited
		}
	}()

	r := newRunner(o, output, pipe)
	// zmina's lines come through the inbox, never typed into this console; one it cannot make is left to tmux.
	if dir := InboxDir(o.Registry.Dir, o.Name); o.Registry.Dir != "" && o.Name != "" && bridge.OpenInbox(dir) == nil {
		r.rec.Inbox = dir
	}

	if err := r.status("busy"); err != nil {
		return err
	}

	defer func() { _ = o.Registry.Remove(r.rec.PID) }()

	done := make(chan struct{})
	defer close(done)

	incoming, failures := readWire(stdout, done)
	lines := readLines(input, done)

	sig := make(chan os.Signal, 2)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sig)

	if err := r.initialize(); err != nil {
		return err
	}

	startup := time.NewTimer(90 * time.Second)
	defer startup.Stop()

	poll := time.NewTicker(time.Second)
	defer poll.Stop()

	var interrupted time.Time

	for {
		select {
		case <-startup.C:
			if r.rec.SessionID == "" {
				return errors.New("agy acp opened no session in 90s")
			}
		case <-poll.C:
			r.drainInbox()
		case s := <-sig:
			// Ctrl-C cancels the running turn; a second within a second, or one with no turn, ends the bridge.
			if s != os.Interrupt || r.prompt == 0 || time.Since(interrupted) < time.Second {
				return nil
			}

			interrupted = time.Now()

			if err := r.cancel(); err != nil {
				return err
			}
		case err := <-failures:
			return fmt.Errorf("agy acp stopped: %w", err)
		case m := <-incoming:
			if err := r.handle(m); err != nil {
				return err
			}
		case line, ok := <-lines:
			if !ok || strings.TrimSpace(line) == "/exit" {
				return nil
			}

			if err := r.input(line); err != nil {
				return err
			}
		}
	}
}

func newRunner(o Options, out io.Writer, wire io.Writer) *runner {
	r := &runner{o: o, out: out, enc: json.NewEncoder(wire), pending: map[int]string{}}
	r.rec.PID, r.rec.Name, r.rec.Cwd = os.Getpid(), o.Name, o.Dir

	return r
}

// readWire reads agy's newline-delimited JSON-RPC; the end of the stream or a line that is no JSON is a failure.
func readWire(stdout io.Reader, done <-chan struct{}) (<-chan message, <-chan error) {
	incoming, failures := make(chan message), make(chan error, 1)

	go func() {
		scan := bufio.NewScanner(stdout)
		scan.Buffer(make([]byte, 4096), 16<<20)

		for scan.Scan() {
			if len(strings.TrimSpace(scan.Text())) == 0 {
				continue
			}

			var m message
			if err := json.Unmarshal(scan.Bytes(), &m); err != nil {
				failures <- fmt.Errorf("not JSON-RPC: %w", err)
				return
			}

			select {
			case incoming <- m:
			case <-done:
				return
			}
		}

		err := scan.Err()
		if err == nil {
			err = io.EOF
		}

		failures <- err
	}()

	return incoming, failures
}

func readLines(input io.Reader, done <-chan struct{}) <-chan string {
	lines := make(chan string)

	go func() {
		scan := bufio.NewScanner(input)
		scan.Buffer(make([]byte, 4096), 1<<20)

		for scan.Scan() {
			select {
			case lines <- scan.Text():
			case <-done:
				return
			}
		}

		close(lines)
	}()

	return lines
}

func (r *runner) call(method string, params any) error {
	r.next++
	r.pending[r.next] = method

	return r.enc.Encode(map[string]any{"jsonrpc": "2.0", "id": r.next, "method": method, "params": params})
}

func (r *runner) notify(method string, params any) error {
	return r.enc.Encode(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

func (r *runner) reply(id json.RawMessage, result any) error {
	return r.enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func (r *runner) status(status string) error {
	r.rec.Status, r.rec.StatusUpdatedAt = status, time.Now().UnixMilli()
	r.rec.WaitingFor = ""

	if status == "waiting" {
		r.rec.WaitingFor = "permission prompt"
	}

	if err := r.o.Registry.Save(r.rec); err != nil {
		return err
	}

	fmt.Fprintf(r.out, "\n[zmina agy: %s]\n", status)

	if status == "idle" {
		fmt.Fprintln(r.out, "────────────────────────────────────────")
		fmt.Fprintln(r.out, "❯ ")
	}

	return nil
}

func (r *runner) initialize() error {
	return r.call("initialize", map[string]any{
		"protocolVersion": 1,
		// The bridge serves no files and no terminal: agy uses its own tools, in the seat's working directory.
		"clientCapabilities": map[string]any{"fs": map[string]bool{"readTextFile": false, "writeTextFile": false}, "terminal": false},
		"clientInfo":         map[string]string{"name": "zmina", "version": "1"},
	})
}

func (r *runner) initialized(result json.RawMessage) error {
	var p struct {
		ProtocolVersion int `json:"protocolVersion"`
		Capabilities    struct {
			LoadSession bool `json:"loadSession"`
			Session     struct {
				Resume json.RawMessage `json:"resume"`
			} `json:"sessionCapabilities"`
			Meta struct {
				Antigravity struct {
					SystemPrompt struct {
						Append bool `json:"append"`
					} `json:"systemPrompt"`
				} `json:"antigravity"`
			} `json:"_meta"`
		} `json:"agentCapabilities"`
	}

	if err := json.Unmarshal(result, &p); err != nil {
		return fmt.Errorf("agy initialize: %w", err)
	}

	if p.ProtocolVersion != 1 {
		return fmt.Errorf("agy speaks ACP protocol version %d; this bridge speaks 1", p.ProtocolVersion)
	}

	r.canLoad = p.Capabilities.LoadSession
	r.canResume = len(p.Capabilities.Session.Resume) > 0 && string(p.Capabilities.Session.Resume) != "null"
	r.canAppend = p.Capabilities.Meta.Antigravity.SystemPrompt.Append

	return r.openSession(r.o.Resume)
}

// openSession starts a new session, or takes up the one named: session/resume where agy has it (no history replayed),
// else session/load (history replayed as notifications before the answer). The kit's rules go to the session's
// system prompt, every time: a resumed session takes them again from its next turn.
func (r *runner) openSession(resume string) error {
	p := map[string]any{"cwd": r.o.Dir, "mcpServers": r.o.Kit.servers()}

	if rules := r.o.Kit.rules(); rules != "" {
		if !r.canAppend {
			return errors.New("agy takes no system prompt append: the kit's rules cannot reach the session")
		}

		p["_meta"] = map[string]any{"antigravity": map[string]any{"systemPrompt": map[string]string{"append": rules}}}
	}

	method := "session/new"

	if resume != "" {
		p["sessionId"] = resume

		switch {
		case r.canResume:
			method = "session/resume"
		case r.canLoad:
			method = "session/load"
		default:
			return fmt.Errorf("agy can neither resume nor load a session; %s cannot be taken up", resume)
		}
	}

	return r.call(method, p)
}

func (r *runner) opened(method string, result json.RawMessage) error {
	var p struct {
		SessionID string `json:"sessionId"`
		Models    struct {
			Current   string `json:"currentModelId"`
			Available []struct {
				ID string `json:"modelId"`
			} `json:"availableModels"`
		} `json:"models"`
	}

	if err := json.Unmarshal(result, &p); err != nil {
		return fmt.Errorf("agy %s: %w", method, err)
	}

	id := p.SessionID
	if id == "" && method != "session/new" {
		id = r.o.Resume
	}

	if id == "" {
		return fmt.Errorf("agy %s returned no session id", method)
	}

	r.rec.SessionID = id
	r.models = r.models[:0]
	r.model = p.Models.Current

	for _, m := range p.Models.Available {
		r.models = append(r.models, m.ID)
	}

	fmt.Fprintf(r.out, "Antigravity session: %s\n", id)

	return r.setUp("session")
}

// setUp sends the settings agy takes once a session is open, one after the answer to the one before (after), then
// the boot's turn.
func (r *runner) setUp(after string) error {
	switch after {
	case "session":
		if r.o.Model != "" {
			if len(r.models) > 0 && !slices.Contains(r.models, r.o.Model) {
				return fmt.Errorf("model %q is not one agy offers: %s", r.o.Model, strings.Join(r.models, ", "))
			}

			return r.call("session/set_model", map[string]string{"sessionId": r.rec.SessionID, "modelId": r.o.Model})
		}

		fallthrough
	case "session/set_model":
		if r.o.Mode != "" {
			return r.call("session/set_mode", map[string]string{"sessionId": r.rec.SessionID, "modeId": r.o.Mode})
		}
	}

	if r.o.Boot != "" {
		return r.startPrompt(r.o.Boot)
	}

	return r.status("idle")
}

func (r *runner) startPrompt(text string) error {
	r.rec.Turn.Ended, r.rec.Turn.At, r.rec.Turn.Error, r.rec.Turn.ErrorID = false, time.Time{}, "", ""

	if err := r.status("busy"); err != nil {
		return err
	}

	err := r.call("session/prompt", map[string]any{
		"sessionId": r.rec.SessionID,
		"prompt":    []any{map[string]string{"type": "text", "text": text}},
	})
	r.prompt = r.next
	r.noteTurn(text)

	return err
}

// noteTurn names the turn a prompt starts and keeps what its usage is accounted by: the directory it runs in and
// what started it (the owner, a zmina line, a peer).
func (r *runner) noteTurn(text string) {
	r.turn = strconv.FormatInt(time.Now().UnixNano(), 10) + "/" + strconv.Itoa(r.prompt)
	r.account = registry.Message{Cwd: r.o.Dir}
	r.account.Trigger, r.account.From = registry.TextTrigger(text)

	if r.account.Trigger == registry.TriggerDelivery {
		r.account.DeliveryBody = registry.DeliveryBody(text)
	}
}

// saveUsage journals the usage agy gave the running turn's answer, for zmina's cost accounting.
func (r *runner) saveUsage(t Tokens) error {
	if r.o.Registry.Dir == "" || r.turn == "" {
		return nil
	}

	role := or(r.o.Role, r.o.Name)
	group, _, _ := strings.Cut(role, "#")
	m := r.account
	m.At = time.Now()

	return r.o.Registry.SaveUsage(Usage{Session: r.rec.SessionID, Turn: r.turn, Role: role, Group: group,
		Model: or(r.model, r.o.Model), Tokens: t, Message: m})
}

// endTurn closes the running turn: its answer came, or its error did.
func (r *runner) endTurn(stop string, failed *RPCError) error {
	r.prompt = 0
	r.request, r.requests = nil, nil
	r.rec.Turn.Ended, r.rec.Turn.At = true, time.Now()

	if failed != nil {
		r.rec.Turn.Error = failed.Error()
		r.rec.Turn.ErrorID = failed.ID

		if r.rec.Turn.ErrorID == "" {
			r.rec.Turn.ErrorID = r.rec.SessionID + "/" + strconv.Itoa(r.next)
		}

		fmt.Fprintln(r.out, "\n"+failed.Error())
	} else if stop != "" && stop != "end_turn" {
		fmt.Fprintf(r.out, "\n[turn ended: %s]", stop)
	}

	fmt.Fprintln(r.out)

	return r.status("idle")
}

func (r *runner) input(line string) error {
	if r.request != nil {
		return r.answer(strings.TrimSpace(line))
	}

	if r.rec.Status != "idle" {
		if strings.TrimSpace(line) != "" {
			fmt.Fprintln(r.out, "Antigravity is busy: Ctrl-C cancels the turn; zmina's lines wait in the inbox.")
		}

		return nil
	}

	switch strings.TrimSpace(line) {
	case "":
		return nil
	case "/clear":
		r.rec.Turn = Record{}.Turn
		r.rec.SessionID = ""

		if err := r.status("busy"); err != nil {
			return err
		}

		return r.openSession("")
	}

	// Any other line, a slash command among them (/compact, /goal …), is a prompt: agy runs its commands itself.
	return r.startPrompt(line)
}

// drainInbox starts a turn with the oldest line zmina queued, once the session is idle and no request is open.
func (r *runner) drainInbox() {
	if r.rec.Inbox == "" || r.rec.Status != "idle" || r.request != nil || r.rec.SessionID == "" {
		return
	}

	l, path, err := bridge.NextLine(r.rec.Inbox)
	if err != nil || l == nil {
		return // a read error is tried again next second
	}

	fmt.Fprintln(r.out, "\n› "+l.Text)

	if err := r.startPrompt(l.Text); err != nil {
		fmt.Fprintln(r.out, "zmina inbox: "+err.Error())
		return
	}

	// A line that could not be marked taken does not end the bridge: Take sets it aside, and if even that failed
	// the inbox is left alone from here on rather than start the same turn every second.
	if err := bridge.Take(r.rec.Inbox, path, l.ID); err != nil {
		fmt.Fprintln(r.out, "zmina inbox: "+err.Error())

		if _, serr := os.Stat(path); serr == nil {
			fmt.Fprintln(r.out, "zmina inbox: the line is still there; this bridge reads its inbox no more")
			r.rec.Inbox = ""
		}
	}
}

func (r *runner) handle(m message) error {
	switch {
	case m.Method != "" && len(m.ID) > 0:
		return r.onRequest(m)
	case m.Method != "":
		if m.Method == "session/update" {
			return r.update(m.Params)
		}

		return nil
	}

	var id int
	if json.Unmarshal(m.ID, &id) != nil {
		return nil // not an answer to this bridge
	}

	method, ok := r.pending[id]
	if !ok {
		return nil
	}

	delete(r.pending, id)

	if len(m.Error) > 0 && string(m.Error) != "null" {
		e := ParseError(method, m.Error)
		// A turn's error ends that turn, not the bridge: the seat takes its next line.
		if method == "session/prompt" && id == r.prompt {
			return r.endTurn("", e)
		}

		return e
	}

	switch method {
	case "initialize":
		return r.initialized(m.Result)
	case "session/new", "session/resume", "session/load":
		return r.opened(method, m.Result)
	case "session/set_model", "session/set_mode":
		if method == "session/set_model" {
			r.model = r.o.Model
		}

		return r.setUp(method)
	case "session/prompt":
		if id != r.prompt {
			return nil
		}

		var p struct {
			StopReason string  `json:"stopReason"`
			Usage      *Tokens `json:"usage"`
		}

		_ = json.Unmarshal(m.Result, &p)

		if p.Usage != nil {
			if err := r.saveUsage(*p.Usage); err != nil {
				return err
			}
		}

		return r.endTurn(p.StopReason, nil)
	}

	return nil
}

// update shows what agy says of its session: the answer's text, each tool it runs, what fills the context.
func (r *runner) update(params json.RawMessage) error {
	var p struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			Kind    string `json:"sessionUpdate"`
			Content struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			Title  string `json:"title"`
			Tool   string `json:"kind"`
			Status string `json:"status"`
			Used   int    `json:"used"`
		} `json:"update"`
	}

	if json.Unmarshal(params, &p) != nil || p.SessionID != r.rec.SessionID {
		return nil
	}

	u := p.Update

	switch u.Kind {
	case "agent_message_chunk":
		if u.Content.Type == "text" {
			fmt.Fprint(r.out, u.Content.Text)
		}
	case "tool_call":
		fmt.Fprintf(r.out, "\n[%s] %s\n", or(u.Tool, "tool"), u.Title)
	case "tool_call_update":
		if u.Status == "failed" {
			fmt.Fprintf(r.out, "\n[failed] %s\n", u.Title)
		}
	case "usage_update":
		r.rec.Turn.Context = u.Used
		return r.o.Registry.Save(r.rec)
	}

	return nil
}

// onRequest takes a request agy sends the bridge: a permission request waits for the owner's answer at the console,
// one at a time; any other is refused, the bridge having said it serves no files and no terminal.
func (r *runner) onRequest(m message) error {
	if m.Method != "session/request_permission" {
		return r.enc.Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID,
			"error": map[string]any{"code": codeMethodNotFound, "message": "zmina's bridge does not serve " + m.Method}})
	}

	if r.request != nil {
		r.requests = append(r.requests, m)
		return nil
	}

	return r.ask(m)
}

type permission struct {
	ToolCall struct {
		Title string `json:"title"`
		Kind  string `json:"kind"`
	} `json:"toolCall"`
	Options []struct {
		ID   string `json:"optionId"`
		Name string `json:"name"`
		Kind string `json:"kind"`
	} `json:"options"`
}

func (r *runner) ask(m message) error {
	r.request = &m

	var p permission

	_ = json.Unmarshal(m.Params, &p)
	fmt.Fprintf(r.out, "\nAntigravity asks to run: [%s] %s\n", or(p.ToolCall.Kind, "tool"), p.ToolCall.Title)
	fmt.Fprintln(r.out, "Type y, n, or cancel, then Enter.")

	return r.status("waiting")
}

// answer answers the open permission request: y takes agy's allow option, n its reject option, cancel cancels the
// request and the turn. Anything else, a line from zmina among them, is no consent and leaves the request open.
func (r *runner) answer(line string) error {
	var p permission

	_ = json.Unmarshal(r.request.Params, &p)

	var outcome map[string]string

	switch line {
	case "y", "n":
		kinds := []string{"allow_once", "allow_always"}
		if line == "n" {
			kinds = []string{"reject_once", "reject_always"}
		}

		for _, kind := range kinds {
			for _, o := range p.Options {
				if o.Kind == kind && outcome == nil {
					outcome = map[string]string{"outcome": "selected", "optionId": o.ID}
				}
			}
		}

		if outcome == nil {
			fmt.Fprintln(r.out, "agy offered no such option here: type cancel, or the other answer.")
			return nil
		}
	case "cancel":
		return r.cancel()
	default:
		fmt.Fprintln(r.out, "Type y, n, or cancel, then Enter.")
		return nil
	}

	if err := r.reply(r.request.ID, map[string]any{"outcome": outcome}); err != nil {
		return err
	}

	r.request = nil

	if len(r.requests) > 0 {
		next := r.requests[0]
		r.requests = r.requests[1:]

		return r.ask(next)
	}

	return r.status("busy")
}

// cancel stops the running turn: every open permission request is answered cancelled, as ACP asks of a client that
// cancels, then session/cancel goes; the turn ends when agy answers its prompt (stopReason cancelled).
func (r *runner) cancel() error {
	for _, q := range append(r.requestList(), r.requests...) {
		if err := r.reply(q.ID, map[string]any{"outcome": map[string]string{"outcome": "cancelled"}}); err != nil {
			return err
		}
	}

	r.request, r.requests = nil, nil

	if err := r.notify("session/cancel", map[string]string{"sessionId": r.rec.SessionID}); err != nil {
		return err
	}

	if r.prompt != 0 {
		return r.status("busy")
	}

	return nil
}

func (r *runner) requestList() []message {
	if r.request == nil {
		return nil
	}

	return []message{*r.request}
}

func or(s, d string) string {
	if s == "" {
		return d
	}

	return s
}
