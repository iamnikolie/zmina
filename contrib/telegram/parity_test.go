package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/plugin"
)

// Telegram refusing a text for its markup did nothing: the same text goes bare, tags gone and entities read, once. Any
// other refusal is not sent again.
func TestATextTelegramCannotParseGoesBare(t *testing.T) {
	var (
		mu     sync.Mutex
		bodies []map[string]any
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)

		var p map[string]any
		_ = json.Unmarshal(body, &p)

		mu.Lock()
		bodies = append(bodies, p)
		mu.Unlock()

		switch {
		case p["parse_mode"] == "HTML" && strings.Contains(p["text"].(string), "parse"):
			_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: can't parse entities: Unsupported start tag"}`))
		case strings.Contains(p["text"].(string), "chat not found"):
			_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`))
		case strings.HasSuffix(r.URL.Path, "/editMessageText"):
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":77}}`))
		}
	}))
	defer srv.Close()

	b := newAPIBot(srv.URL, "123456:"+strings.Repeat("C", 35))

	id, err := b.Send(context.Background(), owner, Message{HTML: "<b>parse</b> a &lt;tag&gt; &amp; more", ReplyTo: 9})
	if err != nil || id != 77 {
		t.Fatalf("%d %v", id, err)
	}

	if len(bodies) != 2 || bodies[1]["parse_mode"] != nil || bodies[1]["text"] != "parse a <tag> & more" {
		t.Fatalf("%v", bodies)
	}

	if rp, _ := bodies[1]["reply_parameters"].(map[string]any); rp["message_id"] != float64(9) {
		t.Fatalf("the bare one is no reply: %v", bodies[1])
	}

	if err := b.Edit(context.Background(), owner, 77, Message{HTML: "<i>parse</i>"}); err != nil || len(bodies) != 4 || bodies[3]["text"] != "parse" {
		t.Fatalf("edit: %v %v", err, bodies)
	}

	_, err = b.Send(context.Background(), owner, Message{HTML: "chat not found"})
	if failKind(err) != refused || len(bodies) != 5 {
		t.Fatalf("another refusal went again: %v %d", err, len(bodies))
	}
}

func TestALongQuoteFoldsAndARolesBoldIsBold(t *testing.T) {
	var t1 text

	t1.quote("a **plan** with <tags> & a ** alone")

	if got := t1.html(); got != "<blockquote>a <b>plan</b> with &lt;tags&gt; &amp; a ** alone</blockquote>" {
		t.Fatalf("%s", got)
	}

	var t2 text

	t2.quote(strings.Repeat("x", quoteFold+1))

	if !strings.HasPrefix(t2.html(), "<blockquote expandable>") {
		t.Fatalf("%.40s", t2.html())
	}

	if bare(t1.html()) != "a plan with <tags> & a ** alone" {
		t.Fatalf("bare: %q", bare(t1.html()))
	}
}

func TestATurnsQuestionIsHeadedAsTheLiveHubHeadsIt(t *testing.T) {
	w := newWorld(t)
	ev := plugin.Event{V: 1, Event: plugin.Dialog, ID: "dev:abc:m1", Role: "dev", Prompt: "turn", Question: "Ship it?"}

	if h := head(Card{Crew: w.acme.Label, Event: ev}, "acme"); !strings.HasPrefix(h, "Ждёт твоего ответа · acme · dev") {
		t.Fatalf("%s", h)
	}
}

// A press whose answer Telegram no longer takes on the press (a far answer outlasted its wait) is said in the chat, as a
// reply to the card.
func TestWhatAPressCameToIsSaidInTheChatWhenThePressNoLongerTakesIt(t *testing.T) {
	w := newWorld(t)
	w.tell(w.acme, w.ask(w.acme, "A-1", "decide", "", "yes", "no"))
	w.s.pass(context.Background())

	w.bot.failAns = &CallError{Kind: refused, Code: 400, Say: "answerCallbackQuery: 400 Bad Request: query is too old"}
	n := len(w.bot.sent)
	w.press(w.acme, "A-1", 101, "1")

	if len(w.bot.sent) != n+1 || w.bot.sent[n].ReplyTo != 101 || !strings.Contains(w.bot.sent[n].HTML, "Принято.") {
		t.Fatalf("%+v", w.bot.sent[n:])
	}
}

func TestAPressOnAnOldHubsCardSaysSo(t *testing.T) {
	w := newWorld(t)
	w.update(Update{ID: 5, Press: &Press{ID: "p", From: User{ID: owner}, Msg: &TgMsg{ID: 3, Chat: Chat{ID: owner, Type: "private"}}, Data: "z:mac_default_A-1:yes"}})

	if len(w.bot.answers) != 1 || !strings.Contains(w.bot.answers[0], "карточка прежнего хаба") {
		t.Fatalf("%v", w.bot.answers)
	}

	if len(w.run.argvs) != 0 {
		t.Fatalf("ran %v", w.run.argvs)
	}
}

// conflictBot is a bot another program polls too.
type conflictBot struct{ *fakeBot }

func (b *conflictBot) Updates(ctx context.Context, _ int64, _ time.Duration) ([]Update, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(20 * time.Millisecond):
	}

	return nil, &CallError{Kind: refused, Code: 409, Say: "getUpdates: 409 Conflict: terminated by other getUpdates request"}
}

func TestAnotherPollerOfTheBotIsTold(t *testing.T) {
	w := newWorld(t)
	bot := &conflictBot{fakeBot: w.bot}
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan error, 1)
	go func() { done <- serveWith(ctx, w.s.hub, bot, w.run.run, io.Discard) }()

	waitFor(t, func() bool {
		bot.mu.Lock()
		defer bot.mu.Unlock()

		return len(bot.sent) > 0
	})
	cancel()

	if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}

	if len(w.bot.sent) != 1 || !strings.Contains(w.bot.sent[0].HTML, "409 Conflict") {
		t.Fatalf("%v", w.bot.sent)
	}
}
