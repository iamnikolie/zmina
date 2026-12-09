// Package tmux runs zmina's own tmux server: one detached tmux session per role, on a socket no other tmux shares.
package tmux

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
)

// Timeout bounds every tmux call: a hung server must not hang the ticker or hold zmina's lock.
var Timeout = 10 * time.Second

// minVersion is the oldest tmux zmina works with (new-session -e).
const minVersion = 3.2

// Client talks to zmina's tmux server.
type Client struct {
	// Bin is the tmux binary.
	Bin string
	// Socket is the tmux server's name (tmux -L), one per crew.
	Socket string
	// Drop lists environment variables (NAME, or PREFIX* ) kept out of the server, on top of DefaultDrop.
	Drop []string
	// Owner is the crew this client acts for (OwnerTag of its crew file): the value of the tag it puts on the panes it starts, and
	// the one Sessions takes for its own. Crews that share a server (a crew file's name: is what picks the socket) tell their sessions
	// apart by it. Empty: the old tag, "1", which proves nothing of whose a session is.
	Owner string
}

// fallback is where Homebrew puts tmux, for callers that run with a minimal PATH (a launchd job: /usr/bin:/bin).
var fallback = []string{"/opt/homebrew/bin/tmux", "/usr/local/bin/tmux"}

// New finds tmux on PATH, else where Homebrew puts it, checks its version and talks to the server named socket.
func New(socket string) (*Client, error) {
	bin, err := exec.LookPath("tmux")
	if err != nil {
		bin = ""

		for _, f := range fallback {
			if fi, serr := os.Stat(f); serr == nil && fi.Mode()&0o111 != 0 {
				bin = f

				break
			}
		}

		if bin == "" {
			return nil, errors.New("tmux is not on PATH: brew install tmux (or your package manager's tmux)")
		}
	}

	c := &Client{Bin: bin, Socket: socket}

	if v, err := c.version(); err == nil && v < minVersion {
		return nil, fmt.Errorf("tmux %.1f is too old; zmina needs %.1f or newer", v, minVersion)
	}

	return c, nil
}

var versionRe = regexp.MustCompile(`(\d+)\.(\d+)`)

func (c *Client) version() (float64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), Timeout)
	defer cancel()

	out, err := exec.CommandContext(ctx, c.Bin, "-V").Output()
	if err != nil {
		return 0, err
	}

	m := versionRe.FindStringSubmatch(string(out))
	if m == nil {
		return 0, fmt.Errorf("tmux -V: %q", out)
	}

	return strconv.ParseFloat(m[1]+"."+m[2], 64)
}

// State is what tmux says of a role's session.
type State int

const (
	// Absent: no such session (or no server at all).
	Absent State = iota
	// Up: the role's process runs.
	Up
	// Dead: the session is there but the role's process ended; its screen is kept (remain-on-exit).
	Dead
)

// Pane is a role's pane: the one zmina tagged when it started the role (@zmina), else — for a session started before
// zmina tagged panes — the first window's first pane. The owner may open more windows or panes when attached; every
// command aims at this one.
type Pane struct {
	State State
	ID    string
	PID   int
	// Kept is that the pane carries this crew's tag and its window has remain-on-exit on, as Start (or KeepScreens) sets
	// both: KeepScreens has nothing to do for it. A tag without the option (a KeepScreens that failed half way) is not kept.
	Kept bool
	// Cwd is the working directory of the program running in the pane, as tmux reads it from the system
	// (pane_current_path): where the process asking a question really is, whatever the crew file says now. Empty for a dead
	// pane or when tmux cannot tell.
	Cwd string
	// Exit is how a dead pane's process ended, as tmux tells it: "status 1", or "signal 9" for one a signal killed. Empty
	// while the process runs, and when tmux does not say: tmux 3.4 marks a pane dead as its terminal closes and knows the
	// status only once it has reaped the process, a moment later.
	Exit string
}

// tag marks the role's pane: its value is the crew that started it (Client.Owner), "1" for a pane tagged by a zmina that did not say.
const tag = "@zmina"

// legacyTag is the value every pane carried before the tag named a crew.
const legacyTag = "1"

// OwnerTag is what a crew marks its panes with: a hash of the crew file's path with its folder's links resolved, which is no
// secret and is the same for every zmina that works the crew, whichever way it names the folder. The file itself is not followed:
// a crew file that is a link into a git clone (The crew file lives in git) is the crew of the folder that holds the link, and
// turning the file into one keeps the tag. It is empty for no path.
func OwnerTag(crewPath string) string {
	if crewPath == "" {
		return ""
	}

	if abs, err := filepath.Abs(crewPath); err == nil {
		crewPath = abs
	}

	if real, err := filepath.EvalSymlinks(filepath.Dir(crewPath)); err == nil {
		crewPath = filepath.Join(real, filepath.Base(crewPath))
	}

	sum := sha256.Sum256([]byte(filepath.Clean(crewPath)))

	return hex.EncodeToString(sum[:6])
}

// tagValue is what Start puts in the tag.
func (c *Client) tagValue() string {
	if c.Owner != "" {
		return c.Owner
	}

	return legacyTag
}

// paneFields is what Probe and Look read of each pane. A dead pane has no pid: its fifth field is how its process ended
// instead (exitField). The path comes last and is taken whole.
const paneFields = "#{pane_id}\t#{" + tag + "}\t#{pane_dead}\t#{remain-on-exit}\t#{?pane_dead,#{pane_dead_status}/#{pane_dead_signal},#{pane_pid}}" +
	"\t#{pane_current_path}"

// Probe reads a role's session. An error means tmux could not be asked (a timeout, a broken server) — not that the
// session is gone: callers must not take it as absence.
func (c *Client) Probe(name string) (Pane, error) {
	// "=name:" — without the colon tmux 3.8 reads the target as a window too and takes an unambiguous prefix:
	// "=dev" would find dev3's panes while dev is down.
	out, err := c.run("list-panes", "-s", "-t", "="+name+":", "-F", paneFields)
	if err != nil {
		if absent(err) {
			return Pane{State: Absent}, nil
		}

		return Pane{}, err
	}

	return c.pickPane(strings.Split(strings.TrimRight(out, "\r\n"), "\n")), nil
}

// pickPane is the role's pane among a session's panes, each a line of paneFields: the tagged one, else the first.
func (c *Client) pickPane(lines []string) Pane {
	var first, tagged *Pane

	// Only newlines are trimmed: a dead pane has no pid, and a path tmux cannot tell is empty, so a line may end in a tab
	// that is a field separator. The path comes last and is taken whole; a line without it (a tmux stand-in that answers
	// the first five) is a pane whose path is not known.
	for _, line := range lines {
		f := strings.SplitN(line, "\t", 6)
		if len(f) < 5 || f[0] == "" {
			continue
		}

		p := Pane{ID: f[0], State: Up, Kept: f[1] != "" && f[1] == c.tagValue() && f[3] == "on"}
		if f[2] == "1" {
			p.State, p.Exit = Dead, exitField(f[4])
		} else {
			p.PID, _ = strconv.Atoi(f[4])
			if len(f) == 6 {
				p.Cwd = f[5]
			}
		}

		if first == nil {
			first = &p
		}

		if f[1] != "" && tagged == nil {
			tagged = &p
		}
	}

	switch {
	case tagged != nil:
		return *tagged
	case first != nil:
		return *first
	default:
		return Pane{State: Absent}
	}
}

func exitField(f string) string {
	status, signal, _ := strings.Cut(f, "/")

	switch {
	case signal != "" && signal != "0":
		return "signal " + signal
	case status != "":
		return "status " + status
	}

	return ""
}

// SessionInfo is one session of the server.
type SessionInfo struct {
	Name string
	// Tagged is that the session is this crew's: its panes carry the tag of the client's Owner, and none carries another's. Only
	// that proves zmina of this crew started it; the old tag ("1"), no tag and a mixture prove nothing, and such a session is not
	// taken to be this crew's.
	Tagged bool
	// Foreign is that the session is another crew's, which shares the server: its panes carry another crew's tag. It is no business
	// of this crew's, and not to be reported.
	Foreign bool
}

// Sessions lists every session of the server, in the order tmux names them, each once, and says whose each is by its tag (see
// SessionInfo). No server (nothing was ever started, or its last session ended) is no sessions, not an error; an error means tmux
// could not be asked.
func (c *Client) Sessions() ([]SessionInfo, error) {
	out, err := c.run("list-panes", "-a", "-F", "#{session_name}\t#{"+tag+"}")
	if err != nil {
		if absent(err) {
			return nil, nil
		}

		return nil, err
	}

	type marks struct{ mine, other, legacy bool }

	var (
		list  []SessionInfo
		seen  []marks
		index = map[string]int{}
	)

	// Only newlines are trimmed: a pane with no tag ends its line in a tab that is a field separator.
	for _, line := range strings.Split(strings.TrimRight(out, "\r\n"), "\n") {
		name, mark, _ := strings.Cut(line, "\t")
		if name == "" {
			continue
		}

		i, ok := index[name]
		if !ok {
			i = len(list)
			index[name] = i
			list = append(list, SessionInfo{Name: name})
			seen = append(seen, marks{})
		}

		switch {
		case mark == "":
		case mark == legacyTag:
			seen[i].legacy = true
		case c.Owner != "" && mark == c.Owner:
			seen[i].mine = true
		default:
			seen[i].other = true
		}
	}

	for i, m := range seen {
		list[i].Tagged = m.mine && !m.other && !m.legacy
		// Another crew's only when nothing of it is ours or unclear: a session with a mixture is nobody's to be sure of.
		list[i].Foreign = m.other && !m.mine && !m.legacy
	}

	return list, nil
}

// absent tells "there is no such session or server" from a failure to ask. A server that died while it was
// asked ("server exited unexpectedly", as an OOM kill leaves it) is gone too: the next start makes a new one.
func absent(err error) bool {
	msg := err.Error()

	for _, m := range []string{"can't find session", "can't find window", "can't find pane", "no server running",
		"error connecting to", "session not found", "server exited unexpectedly"} {
		if strings.Contains(msg, m) {
			return true
		}
	}

	return false
}

// target is the pane commands go to, or an error when the role has no session.
func (c *Client) target(name string) (string, error) {
	p, err := c.Probe(name)
	if err != nil {
		return "", err
	}

	if p.State == Absent {
		return "", fmt.Errorf("tmux: no session %s", name)
	}

	return p.ID, nil
}

// Has reports whether a session is up and its process still runs.
func (c *Client) Has(name string) bool {
	p, err := c.Probe(name)

	return err == nil && p.State == Up
}

// Dead reports whether a session is there but its process has ended.
func (c *Client) Dead(name string) bool {
	p, err := c.Probe(name)

	return err == nil && p.State == Dead
}

// PanePID is the pid of the process the role runs (claude itself: it is started without a shell).
func (c *Client) PanePID(name string) (int, error) {
	p, err := c.Probe(name)
	if err != nil {
		return 0, err
	}

	if p.State != Up {
		return 0, fmt.Errorf("tmux: %s is not running", name)
	}

	return p.PID, nil
}

// Start opens a detached session in dir that runs argv with env on top of the server's environment, and tags its
// pane. The role's window stays after its process ends (remain-on-exit, set on that window only) until it is killed,
// so its last screen can be captured; other windows close as usual.
func (c *Client) Start(name, dir string, env []string, argv []string) error {
	// A dead session under the name (the ticker has not collected it yet) would refuse the new one.
	if c.Dead(name) {
		_ = c.Kill(name)
	}

	first := "=" + name + ":{start}.{top-left}"

	args := []string{"new-session", "-d", "-s", name, "-c", dir, "-x", "220", "-y", "60"}
	for _, kv := range env {
		args = append(args, "-e", kv)
	}

	args = append(args, "--")
	for _, a := range argv {
		args = append(args, escape(a))
	}

	args = append(args, ";", "set-option", "-p", "-t", first, tag, c.tagValue(),
		";", "set-option", "-w", "-t", "="+name+":{start}", "remain-on-exit", "on")

	_, err := c.run(args...)

	return err
}

// KeepScreens tags the role's pane and sets remain-on-exit on its window, for sessions started before zmina did
// both at start. A pane that carries a tag of the old kind or none gets this crew's; one that carries another crew's is left as it is.
func (c *Client) KeepScreens(name string) error {
	id, err := c.target(name)
	if err != nil {
		return err
	}

	mark := "#{" + tag + "}"

	if _, err := c.run("if-shell", "-F", "-t", id, "#{||:#{==:"+mark+",},#{==:"+mark+","+legacyTag+"}}",
		"set-option -p -t "+id+" "+tag+" "+c.tagValue()); err != nil {
		return err
	}

	_, err = c.run("set-option", "-w", "-t", id, "remain-on-exit", "on")

	return err
}

// sgr matches one terminal colour or style sequence.
var sgr = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// Prompt reads Claude Code's input line on the role's screen: what is typed into it, and whether it is there at
// all (a dialog has none). The input line is a ❯ line right under a rule (─────); a dialog's ❯ marks its
// selected answer and has none above it. A dimmed placeholder counts as empty; a draft that starts with an empty
// line is read from its first line that is not.
func (c *Client) Prompt(name string) (draft string, ok bool, err error) {
	draft, _, ok, err = c.Input(name)

	return draft, ok, err
}

// Input reads the role's input line: what is typed there (draft) and Claude Code's suggested next prompt, which it
// shows dim in an empty line (suggestion). Only text that is neither dim nor reversed (the drawn cursor) is typed
// text; a line that holds a suggestion alone is empty. ok is false when no input line shows.
func (c *Client) Input(name string) (draft, suggestion string, ok bool, err error) {
	id, err := c.target(name)
	if err != nil {
		return "", "", false, err
	}

	return c.InputPane(id)
}

// InputPane is Input of a pane known by its id (Pane.ID), without looking the session up first: one tmux call.
func (c *Client) InputPane(id string) (draft, suggestion string, ok bool, err error) {
	out, err := c.run("capture-pane", "-p", "-e", "-t", id)
	if err != nil {
		return "", "", false, err
	}

	lines := strings.Split(out, "\n")
	// A bridge (Codex, Antigravity) marks its current mode. Never mistake an old input line for a live prompt.
	for i := len(lines) - 1; i >= 0; i-- {
		plain := strings.TrimSpace(sgr.ReplaceAllString(lines[i], ""))
		if mode, ok := bridgeMode(plain); ok {
			if mode != "idle" {
				return "", "", false, nil
			}
			break
		}
	}
	for i := len(lines) - 1; i >= 0; i-- {
		plain := strings.TrimSpace(sgr.ReplaceAllString(lines[i], ""))
		if !strings.HasPrefix(plain, "❯") || !underRule(lines[:i]) {
			continue
		}

		rest := lines[i][strings.Index(lines[i], "❯")+len("❯"):]
		suggestion = strings.TrimSpace(sgr.ReplaceAllString(rest, ""))

		// A question's last choice sits under a rule of the dialog's own ("Chat about this"); with the cursor on it the
		// row looks like an input line. The input box is closed by a rule under it; a numbered row that none closes is
		// the dialog's.
		if numberedRow.MatchString(suggestion) && !ruleBelow(lines[i+1:]) {
			continue
		}

		if draft := ownText(rest); draft != "" {
			return draft, "", true, nil
		}

		for _, l := range lines[i+1:] {
			plain := strings.TrimSpace(sgr.ReplaceAllString(l, ""))
			if strings.HasPrefix(plain, "───") {
				break
			}

			if own := ownText(l); own != "" {
				return own, "", true, nil
			}
		}

		return "", suggestion, true, nil
	}

	return "", "", false, nil
}

// ownText is the text of a captured line that is neither dim (SGR 2, a suggestion or a placeholder) nor reversed
// (SGR 7, the cursor Claude Code draws), trimmed.
func ownText(line string) string {
	var (
		b        strings.Builder
		dim, rev bool
		last     int
	)

	keep := func(seg string) {
		if !dim && !rev {
			b.WriteString(seg)
		}
	}

	for _, m := range sgr.FindAllStringIndex(line, -1) {
		keep(line[last:m[0]])

		for _, p := range strings.Split(line[m[0]+2:m[1]-1], ";") {
			switch p {
			case "", "0":
				dim, rev = false, false
			case "2":
				dim = true
			case "22":
				dim = false
			case "7":
				rev = true
			case "27":
				rev = false
			}
		}

		last = m[1]
	}

	keep(line[last:])

	return strings.TrimSpace(b.String())
}

// numberedRow is a dialog's choice as its row reads after the cursor: a number, a dot or bracket, a space.
var numberedRow = regexp.MustCompile(`^\d+[.)]\s`)

// ruleBelow reports whether a rule is among the lines below.
func ruleBelow(below []string) bool {
	for _, l := range below {
		if strings.HasPrefix(strings.TrimSpace(sgr.ReplaceAllString(l, "")), "───") {
			return true
		}
	}

	return false
}

// underRule reports whether the nearest non-empty line at the end of above is a rule.
func underRule(above []string) bool {
	for i := len(above) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(sgr.ReplaceAllString(above[i], "")); l != "" {
			return strings.HasPrefix(l, "───")
		}
	}

	return false
}

// Attached reports whether a terminal is attached to the role's session: someone may be typing into it.
func (c *Client) Attached(name string) (bool, error) {
	id, err := c.target(name)
	if err != nil {
		return false, err
	}

	out, err := c.run("display-message", "-p", "-t", id, "#{session_attached}")
	if err != nil {
		return false, err
	}

	n := strings.TrimSpace(out)

	return n != "" && n != "0", nil
}

// Capture is the last n lines of the role's screen and scrollback, as text, trailing blank lines dropped.
func (c *Client) Capture(name string, n int) (string, error) {
	id, err := c.target(name)
	if err != nil {
		return "", err
	}

	out, err := c.run("capture-pane", "-p", "-J", "-t", id, "-S", "-"+strconv.Itoa(n+200))
	if err != nil {
		return "", err
	}

	return trimCapture(out, n), nil
}

// trimCapture is what Capture makes of capture-pane's text: trailing blanks dropped, a dead pane's status kept under the
// last output, the last n lines.
func trimCapture(out string, n int) string {
	lines := strings.Split(strings.TrimRight(out, "\n "), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " ")
	}

	// A dead pane shows "Pane is dead (...)" on its bottom row, below empty rows: keep it under the last output.
	var status []string
	if last := len(lines) - 1; last >= 0 && strings.HasPrefix(lines[last], "Pane is dead") {
		status = lines[last:]
		lines = lines[:last]

		for len(lines) > 0 && lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
	}

	lines = append(lines, status...)
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}

	return strings.Join(lines, "\n")
}

// Keys presses named keys (Enter, Down, Escape, ...) in the role's pane.
func (c *Client) Keys(name string, keys ...string) error {
	id, err := c.target(name)
	if err != nil {
		return err
	}

	_, err = c.run(append([]string{"send-keys", "-t", id}, keys...)...)

	return err
}

// Kill ends a session and what runs in it.
func (c *Client) Kill(name string) error {
	_, err := c.run("kill-session", "-t", "="+name)

	return err
}

// Type types one line into the role's pane and presses Enter. The text goes after -- so a leading dash is text,
// and only its printable characters go: send-keys -l passes control bytes as keys (C-u clears the input line, ESC
// starts a sequence), so a line must never carry one. A line break in it becomes a space: what it types is one line,
// for any input (a dialog's text field, a Codex bridge's console) where a break would submit part of it.
func (c *Client) Type(name, text string) error {
	return c.typeLines(name, []string{Printable(text)})
}

// TypeLines is Type keeping the text's line breaks, each typed as Ctrl-J, the key that breaks a line in Claude Code's
// input line without sending it; Enter sends the whole. Only for Claude Code's prompt: elsewhere Ctrl-J may submit.
func (c *Client) TypeLines(name, text string) error {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, line := range lines {
		lines[i] = Printable(line)
	}

	return c.typeLines(name, lines)
}

// typeLines types lines with Ctrl-J between them, then Enter. Typed as a person types: a burst of more than about 800
// characters Claude Code reads as a paste, which it keeps as a placeholder, wraps as pasted content and, cut into,
// loses the start of. So each line goes in pieces with a pause between them.
//
// An error says whether any key of the line may have reached the pane: one from before the first send-keys (the pane
// could not be found or asked for) or from a first send-keys that tmux itself refused is an ErrNotTyped. The first
// send-keys that got no answer is not: it may still have run.
func (c *Client) typeLines(name string, lines []string) error {
	id, err := c.target(name)
	if err != nil {
		return notTyped(err)
	}

	first := true

	send := func(keys ...string) error {
		_, err := c.run(append([]string{"send-keys", "-t", id}, keys...)...)
		if err != nil && first && !noAnswer(err) {
			err = notTyped(err)
		}

		first = false

		return err
	}

	for i, line := range lines {
		if i > 0 {
			if err := send("C-j"); err != nil {
				return err
			}
		}

		for _, piece := range pieces(line, typePiece) {
			if err := send("-l", "--", escape(piece)); err != nil {
				return err
			}

			time.Sleep(typePause)
		}
	}

	return send("Enter")
}

// ErrNotTyped is what a failed Type or TypeLines wraps when none of the line reached the pane: tmux was not asked to
// send a key, or refused the first. A caller may try the line again without saying it twice.
var ErrNotTyped = errors.New("nothing was typed")

// notTypedError carries the failure's own words and is an ErrNotTyped.
type notTypedError struct{ err error }

func (e *notTypedError) Error() string        { return e.err.Error() }
func (e *notTypedError) Unwrap() error        { return e.err }
func (e *notTypedError) Is(target error) bool { return target == ErrNotTyped }

func notTyped(err error) error { return &notTypedError{err: err} }

// noAnswerError is a call that got no answer within Timeout: tmux may still have run it.
type noAnswerError struct{ msg string }

func (e *noAnswerError) Error() string { return e.msg }

func noAnswer(err error) bool {
	var n *noAnswerError

	return errors.As(err, &n)
}

// NewNoAnswer is the error of a call that got no answer in time, for a fake of tmux to give.
func NewNoAnswer(msg string) error { return &noAnswerError{msg: msg} }

// NoAnswer reports a call that got no answer within Timeout: tmux may still have run it, so a key it was to send may have landed.
func NoAnswer(err error) bool { return noAnswer(err) }

// typePiece is the most characters typed in one go, typePause the wait after each: well under what Claude Code takes
// for a paste even when a few pieces reach it in one read.
const (
	typePiece = 200
	typePause = 20 * time.Millisecond
)

// pieces cuts text into runs of at most n characters, never inside one.
func pieces(text string, n int) []string {
	var out []string

	r := []rune(text)
	for len(r) > n {
		out = append(out, string(r[:n]))
		r = r[n:]
	}

	if len(r) > 0 {
		out = append(out, string(r))
	}

	return out
}

// Printable is text with every control or format character gone; tabs, newlines and other white space become
// spaces.
func Printable(text string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == ' ' || unicode.IsGraphic(r):
			return r
		case unicode.IsSpace(r):
			return ' '
		default:
			return -1
		}
	}, text)
}

// escape keeps a trailing semicolon of an argument: tmux reads an argument ending in ';' as a command separator.
func escape(arg string) string {
	if strings.HasSuffix(arg, ";") {
		return strings.TrimSuffix(arg, ";") + "\\;"
	}

	return arg
}

// AttachArgv is the command that attaches the terminal to a session.
func (c *Client) AttachArgv(name string) []string {
	return []string{c.Bin, "-u", "-L", c.Socket, "attach-session", "-t", "=" + name}
}

func (c *Client) run(args ...string) (string, error) {
	defer track(args)()

	ctx, cancel := context.WithTimeout(context.Background(), Timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, c.Bin, append([]string{"-u", "-L", c.Socket}, args...)...)
	cmd.Env = CleanEnv(os.Environ(), c.Drop)

	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return "", &noAnswerError{msg: fmt.Sprintf("tmux %s: no answer in %s", args[0], Timeout)}
	}

	if err != nil {
		return "", fmt.Errorf("tmux %s: %s: %w", args[0], strings.TrimSpace(string(out)), err)
	}

	return string(out), nil
}

// DefaultDrop are the variables that tie a process to the session or terminal it runs in. The first zmina call
// starts the tmux server and every role inherits its environment: a role started from inside a Claude Code session
// or a terminal app must not look like a child of it. Provider settings (CLAUDE_CODE_USE_BEDROCK, ANTHROPIC_*) pass.
// The cockpit's own secrets (ZMINA_UI_TOKEN, ZMINA_UI_CODE_COMMAND) never reach a role: a role that reads its
// environment must not hold the credential that opens every node's terminal.
var DefaultDrop = []string{
	"CLAUDECODE", "CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_CHILD_SESSION",
	"CLAUDE_CODE_MESSAGING_*", "CLAUDE_CODE_SESSION_ATTENDED", "CLAUDE_CODE_EXECPATH", "CLAUDE_PID", "CLAUDE_EFFORT",
	"CLAUDE_CONFIG_DIR", "ZMINA_ROLE", "TMUX", "TMUX_PANE", "CMUX_*", "TERM_SESSION_ID", "ITERM_SESSION_ID",
	"__CFBundleIdentifier", "CODEX_THREAD_ID", "CODEX_INTERNAL_ORIGINATOR_OVERRIDE", "ZMINA_UI_*",
	// A plugin's own run names itself (ZMINA_PLUGIN, ZMINA_PLUGIN_EVENT): a role that inherited it would sign for the plugin.
	"ZMINA_PLUGIN*",
}

// SecretEnv are the variables that hold a credential of zmina's own (the cockpit's token and code command): a program
// zmina runs that is not the cockpit — a role, a check, a plugin — never gets them.
var SecretEnv = []string{"ZMINA_UI_*"}

// CleanEnv drops DefaultDrop and the extra names (NAME, or PREFIX*) from env.
func CleanEnv(env, extra []string) []string {
	return WithoutEnv(env, append(append([]string{}, DefaultDrop...), extra...))
}

// WithoutEnv drops the named variables (NAME, or PREFIX*) from env.
func WithoutEnv(env, drop []string) []string {
	out := make([]string, 0, len(env))

	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if !matches(k, drop) {
			out = append(out, kv)
		}
	}

	return out
}

func matches(name string, patterns []string) bool {
	for _, p := range patterns {
		if prefix, ok := strings.CutSuffix(p, "*"); ok {
			if strings.HasPrefix(name, prefix) {
				return true
			}
		} else if name == p {
			return true
		}
	}

	return false
}

// SocketPath is where tmux keeps the socket of the server named socket (tmux -L): $TMUX_TMPDIR, else /tmp, in
// tmux-<uid>.
func SocketPath(socket string) string {
	dir := os.Getenv("TMUX_TMPDIR")
	if dir == "" {
		dir = "/tmp"
	}

	return filepath.Join(dir, "tmux-"+strconv.Itoa(os.Getuid()), socket)
}

// KillServer ends the server named socket, waits until its process is gone, and removes its socket file, which tmux
// leaves behind. A server that does not end on kill-server within a few seconds is killed by its pid, the one it
// answered on that socket, and waited for a few seconds more. Each tmux command it sends is bounded too (a stopped server
// answers nothing). The file is removed in every case: also when no pid was learned (no server, or one that did not
// answer in time) and when the process outlived SIGKILL and its wait.
func KillServer(socket string) {
	bin, err := exec.LookPath("tmux")
	if err == nil {
		out, _ := askTmux(bin, socket, "display-message", "-p", "#{pid}")
		pid, _ := strconv.Atoi(strings.TrimSpace(string(out)))
		_, _ = askTmux(bin, socket, "kill-server")

		if pid > 0 && !processGone(pid, 5*time.Second) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			processGone(pid, 5*time.Second)
		}
	}

	_ = os.Remove(SocketPath(socket))
}

// killServerAsk bounds each tmux command KillServer sends.
const killServerAsk = 3 * time.Second

// askTmux runs tmux -L socket args and returns what it printed; it is killed when it has not ended in killServerAsk.
// The client hands its output descriptors to the server, so a stopped server keeps the pipe open after the client is
// killed: WaitDelay stops waiting for it.
func askTmux(bin, socket string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), killServerAsk)
	defer cancel()

	c := exec.CommandContext(ctx, bin, append([]string{"-L", socket}, args...)...)
	c.WaitDelay = time.Second

	return c.Output()
}

// processGone says whether process pid has ended, waiting up to wait for it.
func processGone(pid int, wait time.Duration) bool {
	for deadline := time.Now().Add(wait); ; time.Sleep(20 * time.Millisecond) {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return true
		}

		if time.Now().After(deadline) {
			return false
		}
	}
}

// bridgeMarks are the line starts a bridge of zmina's prints its mode under: idle, busy or waiting.
var bridgeMarks = []string{"[zmina codex: ", "[zmina agy: ", "[zmina pass: "}

// bridgeMode is the mode a bridge's marker line says, and whether the line is one.
func bridgeMode(plain string) (string, bool) {
	for _, mark := range bridgeMarks {
		if rest, ok := strings.CutPrefix(plain, mark); ok {
			return strings.TrimSuffix(rest, "]"), true
		}
	}

	return "", false
}
