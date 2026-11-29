package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// Bot is the part of the Telegram Bot API the hub uses. The hub has one implementation that speaks HTTP (apiBot) and the
// tests a fake.
type Bot interface {
	Updates(ctx context.Context, offset int64, wait time.Duration) ([]Update, error)
	Send(ctx context.Context, chat int64, m Message) (int64, error)
	Edit(ctx context.Context, chat, msg int64, m Message) error
	AnswerPress(ctx context.Context, id, text string) error
}

// Message is a text the hub sends: HTML as Telegram's parse mode takes it, buttons in rows, Silent without a sound,
// ReplyTo the message it answers (0: none).
type Message struct {
	HTML    string
	Rows    [][]Button
	Silent  bool
	ReplyTo int64
}

// Button is one inline button: its words and the data a press sends back.
type Button struct {
	Text string `json:"text"`
	Data string `json:"callback_data"`
}

// Update is what the hub reads of one Telegram update: a message, or a press of a button.
type Update struct {
	ID    int64  `json:"update_id"`
	Msg   *TgMsg `json:"message,omitempty"`
	Press *Press `json:"callback_query,omitempty"`
}

// TgMsg is a message in the chat.
type TgMsg struct {
	ID      int64  `json:"message_id"`
	From    *User  `json:"from,omitempty"`
	Chat    Chat   `json:"chat"`
	Text    string `json:"text,omitempty"`
	ReplyTo *TgMsg `json:"reply_to_message,omitempty"`
}

// Press is a button pressed.
type Press struct {
	ID   string `json:"id"`
	From User   `json:"from"`
	Msg  *TgMsg `json:"message,omitempty"`
	Data string `json:"data,omitempty"`
}

// User is who sent a message or pressed a button.
type User struct {
	ID int64 `json:"id"`
}

// Chat is where.
type Chat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"`
}

// The ways a call can fail, as far as a send is concerned.
const (
	// notSent: the request did not reach Telegram, or Telegram said it did nothing (rate limit): send again later.
	notSent = "not sent"
	// refused: Telegram refused it for what it is: sending it again does the same.
	refused = "refused"
	// uncertain: it may have gone (a timeout after the request left, a server error): never sent again blindly.
	uncertain = "uncertain"
)

// CallError is a failed call. It never holds the URL or the token. Code is the Bot API's error_code, when it gave one.
type CallError struct {
	Kind  string
	After time.Duration
	Say   string
	Code  int
}

func (e *CallError) Error() string { return e.Kind + ": " + e.Say }

// failKind is how a call failed ("" when err is no CallError: then it is uncertain).
func failKind(err error) string {
	var ce *CallError
	if errors.As(err, &ce) {
		return ce.Kind
	}

	return uncertain
}

// apiBot calls the Bot API over HTTP.
type apiBot struct {
	base  string // https://api.telegram.org/bot<token>; never printed
	token string
	http  *http.Client
}

func newAPIBot(api, token string) *apiBot {
	return &apiBot{base: api + "/bot" + token, token: token, http: &http.Client{Timeout: 70 * time.Second}}
}

type apiReply struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	Description string          `json:"description"`
	ErrorCode   int             `json:"error_code"`
	Parameters  *struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

// call posts one method with its parameters as JSON and decodes the result into out.
func (b *apiBot) call(ctx context.Context, method string, params, out any) error {
	body, err := json.Marshal(params)
	if err != nil {
		return &CallError{Kind: refused, Say: method + ": " + err.Error()}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.base+"/"+method, bytes.NewReader(body))
	if err != nil {
		return &CallError{Kind: refused, Say: method + ": bad request"}
	}

	req.Header.Set("Content-Type", "application/json")

	resp, err := b.http.Do(req)
	if err != nil {
		return &CallError{Kind: transportKind(err), Say: method + ": " + b.redact(transportSay(err))}
	}

	defer func() { _ = resp.Body.Close() }()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return &CallError{Kind: uncertain, Say: method + ": reading the reply: " + b.redact(err.Error())}
	}

	var r apiReply
	if err := json.Unmarshal(data, &r); err != nil {
		if resp.StatusCode >= 500 {
			return &CallError{Kind: uncertain, Say: fmt.Sprintf("%s: HTTP %d", method, resp.StatusCode)}
		}

		return &CallError{Kind: uncertain, Say: fmt.Sprintf("%s: HTTP %d, a reply that is not JSON", method, resp.StatusCode)}
	}

	if !r.OK {
		say := fmt.Sprintf("%s: %d %s", method, r.ErrorCode, b.redact(r.Description))

		switch {
		case r.ErrorCode == 429:
			after := 30 * time.Second
			if r.Parameters != nil && r.Parameters.RetryAfter > 0 {
				after = time.Duration(r.Parameters.RetryAfter) * time.Second
			}

			return &CallError{Kind: notSent, After: after, Say: say, Code: 429}
		case r.ErrorCode >= 500 || r.ErrorCode == 0:
			return &CallError{Kind: uncertain, Say: say, Code: r.ErrorCode}
		default:
			return &CallError{Kind: refused, Say: say, Code: r.ErrorCode}
		}
	}

	if out != nil {
		if err := json.Unmarshal(r.Result, out); err != nil {
			return &CallError{Kind: uncertain, Say: method + ": result: " + err.Error()}
		}
	}

	return nil
}

// transportKind: a request that never left (no route, refused, a name that does not resolve) was not sent; any other
// failure may have reached Telegram.
func transportKind(err error) string {
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" {
		return notSent
	}

	var dns *net.DNSError
	if errors.As(err, &dns) {
		return notSent
	}

	return uncertain
}

// transportSay is the error without the URL (which holds the token).
func transportSay(err error) string {
	var ue interface{ Unwrap() error }
	if errors.As(err, &ue) {
		if inner := ue.Unwrap(); inner != nil {
			return inner.Error()
		}
	}

	return "request failed"
}

// redact takes the token out of a text.
func (b *apiBot) redact(s string) string {
	if b.token == "" {
		return s
	}

	return strings.ReplaceAll(s, b.token, "<token>")
}

func (b *apiBot) Updates(ctx context.Context, offset int64, wait time.Duration) ([]Update, error) {
	var ups []Update

	err := b.call(ctx, "getUpdates", map[string]any{"offset": offset, "timeout": int(wait.Seconds()),
		"allowed_updates": []string{"message", "callback_query"}}, &ups)

	return ups, err
}

type markup struct {
	Rows [][]Button `json:"inline_keyboard"`
}

func (m Message) markup() markup {
	rows := m.Rows
	if rows == nil {
		rows = [][]Button{}
	}

	return markup{Rows: rows}
}

// parseRefused is Telegram refusing a text for its markup: it did nothing, so the same text bare may go.
func parseRefused(err error) bool {
	var ce *CallError

	return errors.As(err, &ce) && ce.Kind == refused && ce.Code == 400 && strings.Contains(ce.Say, "can't parse entities")
}

// bare is a message's HTML as plain text: its tags gone, its entities read. The hub's HTML has its own tags only, and
// every text in it escaped, so nothing of a text is taken for a tag.
func bare(h string) string { return html.UnescapeString(tagRe.ReplaceAllString(h, "")) }

var tagRe = regexp.MustCompile(`<[^>]*>`)

// Send sends m; when Telegram refuses its markup, the same text bare (it did nothing the first time, so it is not twice).
func (b *apiBot) Send(ctx context.Context, chat int64, m Message) (int64, error) {
	var got struct {
		ID int64 `json:"message_id"`
	}

	p := map[string]any{"chat_id": chat, "text": m.HTML, "parse_mode": "HTML", "disable_notification": m.Silent,
		"link_preview_options": map[string]bool{"is_disabled": true}}
	if len(m.Rows) > 0 {
		p["reply_markup"] = m.markup()
	}

	if m.ReplyTo > 0 {
		p["reply_parameters"] = map[string]any{"message_id": m.ReplyTo, "allow_sending_without_reply": true}
	}

	err := b.call(ctx, "sendMessage", p, &got)
	if parseRefused(err) {
		p["text"] = bare(m.HTML)
		delete(p, "parse_mode")
		err = b.call(ctx, "sendMessage", p, &got)
	}

	if err != nil {
		return 0, err
	}

	if got.ID <= 0 {
		return 0, &CallError{Kind: uncertain, Say: "sendMessage: no message id in the reply"}
	}

	return got.ID, nil
}

func (b *apiBot) Edit(ctx context.Context, chat, msg int64, m Message) error {
	p := map[string]any{"chat_id": chat, "message_id": msg, "text": m.HTML, "parse_mode": "HTML",
		"link_preview_options": map[string]bool{"is_disabled": true}, "reply_markup": m.markup()}

	err := b.call(ctx, "editMessageText", p, nil)
	if parseRefused(err) {
		p["text"] = bare(m.HTML)
		delete(p, "parse_mode")
		err = b.call(ctx, "editMessageText", p, nil)
	}

	var ce *CallError
	if errors.As(err, &ce) && strings.Contains(ce.Say, "message is not modified") {
		return nil
	}

	return err
}

func (b *apiBot) AnswerPress(ctx context.Context, id, text string) error {
	return b.call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": id, "text": cutRunes(text, 190)}, nil)
}
