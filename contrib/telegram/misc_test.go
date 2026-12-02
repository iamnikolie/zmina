package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestThePluginKeepsEachLineOnce(t *testing.T) {
	dir := t.TempDir()
	crew := filepath.Join(dir, "crew.yaml")
	t.Setenv("ZMINA_CREW", crew)
	t.Setenv("ZMINA_PLUGIN", "telegram")

	line := `{"v":1,"event":"ask","id":"A-1"}`

	for range 2 {
		if err := run(context.Background(), []string{"plugin"}, strings.NewReader(line+"\n"), io.Discard, io.Discard); err != nil {
			t.Fatal(err)
		}
	}

	names, err := spoolList(spoolDir(crew, "telegram"))
	if err != nil || len(names) != 1 {
		t.Fatalf("%v %v", names, err)
	}

	data := mustRead(t, filepath.Join(spoolDir(crew, "telegram"), names[0]))
	if string(data) != line+"\n" {
		t.Fatalf("kept %q", data)
	}

	fi, _ := os.Stat(filepath.Join(spoolDir(crew, "telegram"), names[0]))
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}

	t.Setenv("ZMINA_PLUGIN", "")

	if err := run(context.Background(), []string{"plugin"}, strings.NewReader(line), io.Discard, io.Discard); err == nil {
		t.Fatal("ran without ZMINA_PLUGIN")
	}
}

func TestConfigIsCheckedWhole(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")

	write := func(s string) {
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	good := `{"owner_id":1,"token_file":"/t","crews":[{"label":"laptop/acme","crew":"/c/crew.yaml"}]}`
	write(good)

	h, err := readConfig(path)
	if err != nil || h.Name != "telegram" || h.cap != 3 || h.State != filepath.Join(dir, "state") {
		t.Fatalf("%+v %v", h, err)
	}

	for _, bad := range []string{
		`{"owner_id":1,"token_file":"/t","crews":[{"label":"laptop/acme","crew":"/c/crew.yaml"}],"tokn":"x"}`,
		`{"owner_id":"1","token_file":"/t","crews":[{"label":"laptop/acme","crew":"/c/crew.yaml"}]}`,
		`{"owner_id":1,"token_file":"t","crews":[{"label":"laptop/acme","crew":"/c/crew.yaml"}]}`,
		`{"owner_id":1,"token_file":"/t","crews":[{"label":"laptop/acme","crew":"c/crew.yaml"}]}`,
		`{"owner_id":1,"token_file":"/t","crews":[{"label":"a/acme","crew":"/c/crew.yaml"},{"label":"b/acme","crew":"/d/crew.yaml"}]}`,
		`{"owner_id":1,"token_file":"/t","crews":[]}`,
	} {
		write(bad)

		if _, err := readConfig(path); err == nil {
			t.Fatalf("took %s", bad)
		}
	}

	// The hub sends no daily digest: a config that still names its hour, with any value, null included, is refused in one
	// line that says so.
	for _, at := range []string{`"09:00"`, `"off"`, `""`, `null`, `0`, `{}`} {
		write(`{"owner_id":1,"token_file":"/t","digest_at":` + at + `,"crews":[{"label":"laptop/acme","crew":"/c/crew.yaml"}]}`)

		if _, err := readConfig(path); err == nil || !strings.Contains(err.Error(), "digest_at: the hub sends no daily digest") || strings.Contains(err.Error(), "\n") {
			t.Fatalf("digest_at %s: %v", at, err)
		}
	}
}

func TestTheTokenFileMustBeTheOwnersAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	tok := "123456:" + strings.Repeat("A", 35)

	if err := os.WriteFile(path, []byte(tok+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// The process umask may have taken the group and other bits off at
	// creation (077 on some servers): set the mode the case is about.
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := readToken(path); err == nil || strings.Contains(err.Error(), tok) {
		t.Fatalf("read a 0644 token: %v", err)
	}

	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}

	if got, err := readToken(path); err != nil || got != tok {
		t.Fatalf("%v", err)
	}
}

func TestTheBotAPIClientNeverSaysTheToken(t *testing.T) {
	tok := "123456:" + strings.Repeat("B", 35)

	var calls []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path)
		body, _ := io.ReadAll(r.Body)

		switch {
		case strings.HasSuffix(r.URL.Path, "/sendMessage") && bytes.Contains(body, []byte("slow down")):
			_, _ = w.Write([]byte(`{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":7}}`))
		case strings.HasSuffix(r.URL.Path, "/sendMessage") && bytes.Contains(body, []byte("bad")):
			_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: can't parse entities ` + tok + `"}`))
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			var p map[string]any
			_ = json.Unmarshal(body, &p)

			if p["parse_mode"] != "HTML" || p["chat_id"] != float64(owner) {
				http.Error(w, "bad params", 400)

				return
			}

			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":55}}`))
		case strings.HasSuffix(r.URL.Path, "/editMessageText"):
			_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: message is not modified"}`))
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			_, _ = w.Write([]byte(`{"ok":true,"result":[{"update_id":9,"callback_query":{"id":"q","from":{"id":4242},"message":{"message_id":55,"chat":{"id":4242,"type":"private"}},"data":"z:x"}}]}`))
		default:
			w.WriteHeader(500)
		}
	}))
	defer srv.Close()

	b := newAPIBot(srv.URL, tok)
	ctx := context.Background()

	if id, err := b.Send(ctx, owner, Message{HTML: "hi"}); err != nil || id != 55 {
		t.Fatalf("%d %v", id, err)
	}

	_, err := b.Send(ctx, owner, Message{HTML: "slow down"})

	var ce *CallError
	if !asCallError(err, &ce) || ce.Kind != notSent || ce.After != 7*time.Second {
		t.Fatalf("429: %v", err)
	}

	_, err = b.Send(ctx, owner, Message{HTML: "bad"})
	if failKind(err) != refused || strings.Contains(err.Error(), tok) {
		t.Fatalf("400: %v", err)
	}

	if err := b.Edit(ctx, owner, 55, Message{HTML: "same"}); err != nil {
		t.Fatalf("not modified: %v", err)
	}

	ups, err := b.Updates(ctx, 0, 0)
	if err != nil || len(ups) != 1 || ups[0].Press == nil || ups[0].Press.Msg.Chat.Type != "private" {
		t.Fatalf("%+v %v", ups, err)
	}

	if err := b.AnswerPress(ctx, "q", "x"); failKind(err) != uncertain || strings.Contains(err.Error(), tok) {
		t.Fatalf("500: %v", err)
	}

	// No server at all: not sent, and the URL with the token is not in the error.
	dead := newAPIBot("http://127.0.0.1:1", tok)

	_, err = dead.Send(ctx, owner, Message{HTML: "hi"})
	if failKind(err) != notSent || strings.Contains(err.Error(), tok) {
		t.Fatalf("dial: %v", err)
	}
}

func asCallError(err error, ce **CallError) bool {
	c, ok := err.(*CallError)
	*ce = c

	return ok
}

func TestTheRemoteSideRunsOnlyAnswersOfItsCrew(t *testing.T) {
	dir := t.TempDir()
	crew := filepath.Join(dir, "crew.yaml")

	if err := os.WriteFile(crew, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	var ran [][]string

	fake := func(_ context.Context, argv []string, _ []byte, env []string) ([]byte, int, error) {
		ran = append(ran, argv)

		return []byte("ok"), 0, nil
	}

	for _, argv := range [][]string{
		{"zmina", "--crew", "/other/crew.yaml", "todo", "done", "--by", "telegram", "--", "A-1"},
		{"zmina", "--crew", crew, "todo", "yes", "--by", "telegram", "--", "A-1"},
		{"zmina", "--crew", crew, "crew", "push", "box"},
		{"sh", "-c", "true"},
		{"zmina", "--crew", crew, "todo", "done", "--by", "other", "--", "A-1"},
	} {
		in, _ := json.Marshal(writeReq{Argv: argv, Until: time.Now().Add(time.Minute).UnixMilli()})

		var out bytes.Buffer
		if err := remoteMain(context.Background(), crew, "telegram", "answer", nil, bytes.NewReader(in), &out, fake); err != nil {
			t.Fatal(err)
		}

		if !strings.Contains(out.String(), `"ok":false`) {
			t.Fatalf("%v: %s", argv, out.String())
		}
	}

	if len(ran) != 0 {
		t.Fatalf("ran %v", ran)
	}

	in, _ := json.Marshal(writeReq{Argv: []string{"zmina", "--crew", crew, "todo", "done", "--by", "telegram", "--", "A-1"}, Until: time.Now().Add(time.Minute).UnixMilli()})

	var out bytes.Buffer
	if err := remoteMain(context.Background(), crew, "telegram", "answer", nil, bytes.NewReader(in), &out, fake); err != nil {
		t.Fatal(err)
	}

	if len(ran) != 1 || !strings.Contains(out.String(), `"ok":true`) {
		t.Fatalf("%v %s", ran, out.String())
	}

	if err := remoteMain(context.Background(), crew, "telegram", "ack", []string{"../crew.yaml"}, nil, io.Discard, fake); err == nil {
		t.Fatal("acked a path")
	}
}

func TestTheServeLoopTakesUpdatesAndSpools(t *testing.T) {
	w := newWorld(t)
	w.tell(w.acme, w.ask(w.acme, "A-1", "decide", "blue"))
	w.tell(w.site, w.ask(w.site, "A-2", "decide", "blue"))

	bot := &loopBot{fakeBot: w.bot, ups: make(chan []Update, 4)}
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan error, 1)
	go func() { done <- serveWith(ctx, w.s.hub, bot, w.run.run, io.Discard) }()

	// Wait for the card by its button.
	var data string

	waitFor(t, func() bool {
		bot.mu.Lock()
		defer bot.mu.Unlock()

		for _, m := range bot.sent {
			if len(m.Rows) > 0 && len(m.Rows[0]) > 0 {
				data = m.Rows[0][0].Data

				return true
			}
		}

		return false
	})

	bot.ups <- []Update{{ID: 3, Press: &Press{ID: "p", From: User{ID: owner}, Msg: &TgMsg{ID: 101, Chat: Chat{ID: owner, Type: "private"}}, Data: data}}}

	waitFor(t, func() bool { return len(w.run.answered()) == 1 })

	// The remote crew's event: fetched in its own goroutine, kept by the loop, sent by the pass, acked there.
	waitFor(t, func() bool {
		bot.mu.Lock()
		defer bot.mu.Unlock()

		names, _ := spoolList(spoolDir(w.site.Crew, "telegram"))

		return len(names) == 0 && slices.ContainsFunc(bot.sent, func(m Message) bool { return strings.Contains(m.HTML, "site · A-2") })
	})

	cancel()

	if err := <-done; err != nil {
		t.Fatal(err)
	}

	if o, err := load(w.s.offsetPath(), checkOffset); err != nil || o.Next != 4 {
		t.Fatalf("offset %+v %v", o, err)
	}

	// The loop sends no overview of its own, whatever the hour: only the two cards went.
	if len(bot.sent) != 2 {
		t.Fatalf("sent %d", len(bot.sent))
	}

	// One hub per state.
	if _, err := lockFile(filepath.Join(w.s.State, "hub.lock")); err != nil {
		t.Fatalf("the lock was not let go: %v", err)
	}
}

type loopBot struct {
	*fakeBot
	ups chan []Update
}

func (b *loopBot) Updates(ctx context.Context, _ int64, _ time.Duration) ([]Update, error) {
	select {
	case u := <-b.ups:
		return u, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(50 * time.Millisecond):
		return nil, nil
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()

	for range 300 {
		if ok() {
			return
		}

		time.Sleep(20 * time.Millisecond)
	}

	t.Fatal("waited in vain")
}

// pollBot is Telegram whose first poll returns one update after the journal was overwritten while the poll was out.
type pollBot struct {
	*fakeBot
	path   string
	update Update
	once   sync.Once
}

func (b *pollBot) Updates(ctx context.Context, _ int64, _ time.Duration) ([]Update, error) {
	first := false
	b.once.Do(func() { first = true })

	if first {
		if err := os.WriteFile(b.path, []byte("{\"next\":\"broken\"}\n"), 0o600); err != nil {
			return nil, err
		}

		return []Update{b.update}, nil
	}

	<-ctx.Done()

	return nil, ctx.Err()
}

// The journal is read at the claim, not only before the poll: one that stopped reading while the poll was out is left as
// it is, and the update is not acted on.
func TestAJournalCorruptedDuringAPollStopsTheUpdate(t *testing.T) {
	w := newWorld(t)
	sentCard(w)

	if err := save(w.s.offsetPath(), Offset{Next: 5}, checkOffset); err != nil {
		t.Fatal(err)
	}

	c, _ := w.card(w.acme, "A-1")
	b := &pollBot{fakeBot: w.bot, path: w.s.offsetPath(), update: Update{ID: 5, Press: &Press{ID: "p", From: User{ID: owner},
		Msg: &TgMsg{ID: 101, Chat: Chat{ID: owner, Type: "private"}}, Data: pressData(key(w.acme.Label, "A-1"), rev(c.Event), "y")}}}

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	if err := serveWith(ctx, w.s.hub, b, w.run.run, io.Discard); err != nil {
		t.Fatal(err)
	}

	if got := w.run.answered(); len(got) != 0 {
		t.Fatalf("ran %v", got)
	}

	if got := string(mustRead(t, b.path)); got != "{\"next\":\"broken\"}\n" {
		t.Fatalf("journal %q", got)
	}

	if !contains(w.bot.answers, "журнал команд не читается") {
		t.Fatalf("press answers %v", w.bot.answers)
	}
}
