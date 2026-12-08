package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/plugin"
)

// fakeBot is Telegram as the tests want it: it keeps what was sent, edited and answered, and fails a call when told to.
type fakeBot struct {
	mu      sync.Mutex
	next    int64
	sent    []Message
	edits   map[int64]Message
	answers []string
	fail    []error // the next sends fail with these, in order
	failEd  []error
	failAns error // every answer to a press fails with this
}

func newFakeBot() *fakeBot { return &fakeBot{next: 100, edits: map[int64]Message{}} }

func (b *fakeBot) Updates(context.Context, int64, time.Duration) ([]Update, error) { return nil, nil }

func (b *fakeBot) Send(_ context.Context, _ int64, m Message) (int64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if len(b.fail) > 0 {
		err := b.fail[0]
		b.fail = b.fail[1:]

		if err != nil {
			return 0, err
		}
	}

	b.next++
	b.sent = append(b.sent, m)

	return b.next, nil
}

func (b *fakeBot) Edit(_ context.Context, _, msg int64, m Message) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if len(b.failEd) > 0 {
		err := b.failEd[0]
		b.failEd = b.failEd[1:]

		if err != nil {
			return err
		}
	}

	b.edits[msg] = m

	return nil
}

func (b *fakeBot) AnswerPress(_ context.Context, _ string, text string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.answers = append(b.answers, text)

	return b.failAns
}

// fakeRun is the programs the hub runs: it keeps every argv, answers todo ls from lists, runs the remote side in
// process for an ssh argv, and exits code for an answer.
type fakeRun struct {
	mu    sync.Mutex
	argvs [][]string
	todo  map[string]string // crew file -> todo ls --json output
	ls    map[string]string // crew file -> ls --json output
	code  int
	said  string
}

func (f *fakeRun) run(ctx context.Context, argv []string, stdin []byte, env []string) ([]byte, int, error) {
	f.mu.Lock()
	f.argvs = append(f.argvs, slices.Clone(argv))
	f.mu.Unlock()

	if argv[0] == "ssh" {
		// ssh box zmina-telegram remote --crew F --name N op args...: the remote side, in process, with these same programs.
		var out bytes.Buffer

		if err := remoteMain(ctx, argv[5], argv[7], argv[8], argv[9:], bytes.NewReader(stdin), &out, f.run); err != nil {
			out.WriteString(err.Error())

			return out.Bytes(), 1, nil
		}

		return out.Bytes(), 0, nil
	}

	if len(argv) >= 6 && argv[3] == "todo" && argv[4] == "ls" {
		f.mu.Lock()
		out, ok := f.todo[argv[2]]
		f.mu.Unlock()

		if !ok {
			return []byte("no such crew"), 1, nil
		}

		return []byte(out), 0, nil
	}

	if len(argv) >= 4 && argv[3] == "ls" {
		f.mu.Lock()
		out, ok := f.ls[argv[2]]
		_, listed := f.todo[argv[2]]
		f.mu.Unlock()

		// A crew whose list is set and whose roles are not has none up.
		if !ok && listed {
			out, ok = "[]", true
		}

		switch {
		case !ok:
			return []byte("no such crew"), 1, nil
		case len(argv) == 5 && argv[4] == "--json":
			return []byte(out), 0, nil
		default:
			return []byte("ticker: beat 5s ago · 1 up, 1 down\nlead  up  idle\n"), 0, nil
		}
	}

	if len(argv) >= 5 && argv[3] == "send" && argv[4] == "--when-idle" {
		return []byte("delivered to " + argv[6] + "\n"), 0, nil
	}

	return []byte(f.said), f.code, nil
}

// answered are the argvs of answers run (not todo ls, not ssh).
func (f *fakeRun) answered() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()

	var out [][]string

	for _, a := range f.argvs {
		if a[0] == "zmina" && (len(a) <= 4 || a[3] != "todo" || a[4] != "ls") {
			out = append(out, a)
		}
	}

	return out
}

const owner = int64(4242)

// world is a hub on a temporary machine: crew acme on it, crew site on a box reached by ssh (run in process).
type world struct {
	t      *testing.T
	s      *state
	bot    *fakeBot
	run    *fakeRun
	acme   CrewConf
	site   CrewConf
	clock  time.Time
	logbuf *syncBuf
}

func newWorld(t *testing.T) *world {
	t.Helper()

	return newWorldWith(t, "", nil)
}

// newWorldWith is newWorld with more crews, made by more from the world's directory, and its state in state (empty: in
// the world's directory).
func newWorldWith(t *testing.T, state string, more func(dir string) []CrewConf) *world {
	t.Helper()

	dir := t.TempDir()
	acme := filepath.Join(dir, "acme", "crew.yaml")
	site := filepath.Join(dir, "box", "site", "crew.yaml")

	crews := []CrewConf{{Label: "laptop/acme", Crew: acme}, {Label: "box/site", Crew: site, SSH: []string{"ssh", "box"}}}
	if more != nil {
		crews = append(crews, more(dir)...)
	}

	if state == "" {
		state = filepath.Join(dir, "state")
	}

	for _, cc := range crews {
		f := cc.Crew
		if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(f, []byte("dir: "+dir+"\ndispatcher: lead\nroles:\n  lead:\n  dev:\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("PATH", "/nonexistent")

	h, err := prepare(Config{OwnerID: owner, TokenFile: "/nonexistent/token", State: state, Timezone: "UTC", Crews: crews}, dir)
	if err != nil {
		t.Fatal(err)
	}

	w := &world{t: t, bot: newFakeBot(), run: &fakeRun{todo: map[string]string{}, ls: map[string]string{}}, acme: h.crews["laptop/acme"], site: h.crews["box/site"],
		clock: time.Date(2026, 3, 2, 8, 0, 0, 0, time.UTC), logbuf: &syncBuf{}}
	w.s = newState(h, w.bot, w.run.run, w.logbuf)
	w.s.now = func() time.Time { return w.clock }

	return w
}

// builder makes events as zmina makes them, for crew cc.
func (w *world) builder(cc CrewConf) plugin.Builder {
	return plugin.Builder{Crew: cc.Crew, Plugin: "telegram"}
}

// tell puts an event in the spool of crew cc, as the plugin does.
func (w *world) tell(cc CrewConf, ev plugin.Event) {
	w.t.Helper()
	w.tellLine(cc, ev.Line())
}

func (w *world) tellLine(cc CrewConf, line []byte) {
	w.t.Helper()

	w.clock = w.clock.Add(time.Second)

	dir := spoolDir(cc.Crew, "telegram")
	if err := spoolPut(dir, line, w.clock); err != nil {
		w.t.Fatal(err)
	}
}

// pass is one pass of the hub, the remote crew's spool fetched first.
func (w *world) pass() {
	w.t.Helper()

	if err := w.s.fetch(context.Background(), w.site); err != nil {
		w.t.Fatal(err)
	}

	w.s.pass(context.Background())
}

func (w *world) card(cc CrewConf, id string) (Card, bool) {
	w.t.Helper()

	c, ok, err := w.s.readCard(key(cc.Label, id))
	if err != nil {
		w.t.Fatal(err)
	}

	return c, ok
}

func (w *world) cardFile(cc CrewConf, id string) string { return w.s.cardPath(key(cc.Label, id)) }

func (w *world) spool(cc CrewConf) []string {
	names, err := spoolList(w.s.crewSpool(cc))
	if err != nil {
		w.t.Fatal(err)
	}

	return names
}

// ask is a decide or look ask event as zmina tells it.
func (w *world) ask(cc CrewConf, id, class, rec string, opts ...string) plugin.Event {
	return w.builder(cc).Item(plugin.Ask, plugin.Item{ID: id, Role: "dev", Title: "Pick a region", Text: "Which region for the test box?",
		Rec: rec, Reason: "closest", Options: opts, Opened: w.clock, Class: class})
}

func (w *world) answeredEv(cc CrewConf, id, how, by, text string) plugin.Event {
	return w.builder(cc).Answered(plugin.Closure{ID: id, For: plugin.Ask, How: how, By: by, Text: text, At: w.clock})
}

// press is the owner pressing button tap of the message msg of card (cc, id).
func (w *world) press(cc CrewConf, id string, msg int64, tap string) {
	w.t.Helper()

	c, ok := w.card(cc, id)
	if !ok {
		w.t.Fatalf("no card %s", id)
	}

	w.update(Update{ID: w.clock.Unix(), Press: &Press{ID: "p", From: User{ID: owner}, Msg: &TgMsg{ID: msg, Chat: Chat{ID: owner, Type: "private"}},
		Data: pressData(key(cc.Label, id), rev(c.Event), tap)}})
}

func (w *world) update(u Update) {
	w.t.Helper()

	w.clock = w.clock.Add(time.Second)
	w.s.updates(context.Background(), []Update{u})
}

// buttons are the data of every button of a message.
func buttons(m Message) []string {
	var out []string

	for _, row := range m.Rows {
		for _, b := range row {
			out = append(out, b.Text)
		}
	}

	return out
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	return data
}

// replaceIn changes a file by hand, as a person or a broken tool would: old (once) becomes new, the rest byte for byte.
func replaceIn(t *testing.T, path, old, new string) {
	t.Helper()

	data := string(mustRead(t, path))
	if strings.Count(data, old) != 1 {
		t.Fatalf("%s: %q is there %d times", path, old, strings.Count(data, old))
	}

	if err := os.WriteFile(path, []byte(strings.Replace(data, old, new, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
}

func contains(xs []string, sub string) bool {
	for _, x := range xs {
		if strings.Contains(x, sub) {
			return true
		}
	}

	return false
}

// syncBuf is a log the hub's goroutines write and a test reads.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.b.Write(p)
}

func (b *syncBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.b.String()
}

// fetch takes what waits in a remote crew's spool into the hub's in/ for it, then has it removed there: the three steps
// below in a row, for a caller that is the one goroutine that changes the state. serve runs fetchRemote and ackRemote
// in a goroutine of their own and receive in its loop.
func (s *state) fetch(ctx context.Context, cc CrewConf) error {
	files, err := s.fetchRemote(ctx, cc)
	if err != nil {
		return err
	}

	return s.ackRemote(ctx, cc, s.receive(cc, files))
}
