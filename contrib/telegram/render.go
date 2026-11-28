package main

import (
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/iamnikolie/zmina/internal/plugin"
)

// msgMax is the most of a message's text (after its markup) Telegram takes, in UTF-16 units.
const msgMax = 4096

// text builds a message in Telegram's HTML and counts the text it shows, as Telegram counts it.
type text struct {
	b     strings.Builder
	shown int
}

func (t *text) raw(html, plain string) {
	t.b.WriteString(html)
	t.shown += u16(plain)
}

func (t *text) add(s string)  { t.raw(html.EscapeString(s), s) }
func (t *text) bold(s string) { t.raw("<b>"+html.EscapeString(s)+"</b>", s) }
func (t *text) ital(s string) { t.raw("<i>"+html.EscapeString(s)+"</i>", s) }
func (t *text) pre(s string)  { t.raw("<pre>"+html.EscapeString(s)+"</pre>", s) }
func (t *text) code(s string) { t.raw("<code>"+html.EscapeString(s)+"</code>", s) }

// quoteFold is how long a quoted text is before it goes folded (Telegram shows its start, a tap the rest).
const quoteFold = 500

// quote quotes s, folded when it is long; a role's own **bold** in it, in pairs, is bold.
func (t *text) quote(s string) {
	open := "<blockquote>"
	if utf8.RuneCountInString(s) > quoteFold {
		open = "<blockquote expandable>"
	}

	t.raw(open+boldPairs(s)+"</blockquote>", s) // counted with its asterisks: never less than it shows
}

// boldPairs is s escaped, each **…** pair in it bold; a ** without its pair stays as it is.
func boldPairs(s string) string {
	parts := strings.Split(s, "**")

	var b strings.Builder

	for i, p := range parts {
		switch {
		case i%2 == 1 && i < len(parts)-1 && p != "":
			b.WriteString("<b>" + html.EscapeString(p) + "</b>")
		case i%2 == 1:
			b.WriteString(html.EscapeString("**" + p))
		default:
			b.WriteString(html.EscapeString(p))
		}
	}

	return b.String()
}
func (t *text) nl()          { t.add("\n") }
func (t *text) html() string { return t.b.String() }
func (t *text) fits() bool   { return t.shown <= msgMax }
func (t *text) left() int    { return msgMax - t.shown }
func u16(s string) int       { return len(utf16.Encode([]rune(s))) }
func cutRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}

	r := []rune(s)

	return string(r[:n-1]) + "…"
}

// head is the first line of a card: what it is, the crew, the id, the role.
func head(c Card, short string) string {
	ev := c.Event

	var what string

	switch {
	case ev.Test:
		what = "Проверка"
	case ev.Action != "":
		what = "Push экипажа"
	case ev.Event == plugin.Dialog && ev.Prompt == "permission":
		what = "Запрос прав"
	case ev.Event == plugin.Dialog && ev.Prompt == "turn":
		what = "Ждёт твоего ответа"
	case ev.Event == plugin.Dialog:
		what = "Вопрос на экране"
	case ev.Event == plugin.Blocking:
		what = "Держит роль"
	case ev.Event == plugin.Reminder:
		what = "Напоминание"
	case ev.Class == "decide":
		what = "Решить"
	default:
		what = "Вопрос"
	}

	s := what + " · " + short + " · " + ev.ID
	if ev.Event == plugin.Dialog {
		s = what + " · " + short
	}

	if ev.Role != "" {
		s += " · " + ev.Role
	}

	if ev.Repeat > 0 {
		s += " · " + strconv.Itoa(ev.Repeat+1) + "-й раз"
	}

	return s
}

// card is a card's message: its text and buttons. Every field is whole, or it is cut and nothing it binds is offered:
// a yes only beside its whole recommendation, a crew push's yes only beside its whole diff, an option only with its whole
// words; a button's own label is never cut. closed adds how it ended and takes the buttons away.
func cardMessage(c Card, short string, closed bool) Message {
	ev := c.Event
	r := rev(ev)
	k := key(c.Crew, ev.ID)

	// The texts that can be cut, longest first given room; what a button binds is never cut.
	for _, room := range []int{2000, 1000, 400, 100, 0} {
		t, rows := cardText(c, short, room, closed, k, r)
		if t.fits() {
			return Message{HTML: t.html(), Rows: rows}
		}
	}

	// Even so too long: say so, offer nothing.
	var t text

	t.bold(head(c, short))
	t.nl()
	t.add("Не помещается в сообщение: ответь в терминале (zmina todo).")

	return Message{HTML: t.html()}
}

func cardText(c Card, short string, room int, closed bool, k, r string) (text, [][]Button) {
	ev := c.Event
	a := ev.Answer

	var t text

	t.bold(head(c, short))

	if ev.Title != "" {
		t.nl()
		t.bold(ev.Title)
	}

	if ev.Text != "" && room > 0 {
		t.nl()
		t.quote(cutRunes(ev.Text, room))
	}

	if ev.Question != "" {
		t.nl()
		t.quote(cutRunes(ev.Question, max(room, 300)))
	}

	if ev.Subject != "" {
		t.nl()
		t.pre(ev.Subject)
	}

	if ev.Note != "" && room > 0 {
		t.nl()
		t.add("Заметка: " + cutRunes(ev.Note, room))
	}

	if ev.Why != "" {
		t.nl()
		t.add("Держит: " + ev.Why)
	}

	if ev.Recommendation != "" {
		t.nl()
		t.add("Рекомендация: ")
		t.bold(ev.Recommendation)
	}

	if ev.Reason != "" {
		t.nl()
		t.add("Почему: " + ev.Reason)
	}

	for _, o := range ev.Options {
		t.nl()
		t.add(strconv.Itoa(o.N) + ". " + o.Text)
		if o.Detail != "" {
			t.add(" — " + o.Detail)
		}
	}

	if ev.Diff != "" {
		t.nl()
		t.pre(ev.Diff)
	}

	if ev.Lapses != "" {
		if at, err := time.Parse(time.RFC3339, ev.Lapses); err == nil {
			t.nl()
			if ev.Recommendation != "" {
				t.ital("Без ответа до " + at.Format("02.01") + " — рекомендация примется сама.")
			} else {
				t.ital("Без ответа до " + at.Format("02.01") + " — закроется сама.")
			}
		}
	}

	if closed {
		t.nl()
		t.nl()
		t.add("— " + closeLine(c.Closed))

		return t, nil
	}

	var rows [][]Button

	// A button's words are never cut: when they are longer than a button holds, it says only what it is (the number of an
	// option, a yes), and its words are above it whole.
	button := func(label, short, tap string) {
		if utf8.RuneCountInString(label) > 40 {
			label = short
		}

		rows = append(rows, []Button{{Text: label, Data: pressData(k, r, tap)}})
	}

	switch {
	case ev.Test:
		t.nl()
		t.ital("Проверка: кнопок нет.")
	case ev.NeedsTerminal || a == nil:
		t.nl()
		if ev.Action != "" {
			t.ital("Ответ — в терминале: diff целиком сюда не помещается (zmina crew push).")
		} else {
			t.ital("Ответ — в терминале.")
		}
	default:
		if a.Yes != nil {
			if ev.Action != "" {
				button("Да: push", "Да: push", "y")
			} else {
				button("Да: "+ev.Recommendation, "Да: рекомендация", "y")
			}
		}

		for _, o := range a.Options {
			n := strconv.Itoa(o.N)
			button(n+". "+optionText(ev, o.N), "Вариант "+n, n)
		}

		if a.Done != nil {
			button("Готово", "Готово", "d")
		}

		if a.Text != nil {
			t.nl()
			t.ital("Свой ответ — ответом на это сообщение.")
		}
	}

	return t, rows
}

func optionText(ev plugin.Event, n int) string {
	for _, o := range ev.Options {
		if o.N == n {
			return o.Text
		}
	}

	return ""
}

// pressData is a button's data: the card, the content it was shown with, the answer.
func pressData(k, r, tap string) string { return "z:" + k + ":" + r + ":" + tap }

// closeLine says how a card ended.
func closeLine(cl *Closed) string {
	if cl == nil {
		return ""
	}

	var s string

	switch cl.How {
	case plugin.HowDone:
		s = "Сделано"
	case plugin.HowDropped:
		s = "Отложено"
	case plugin.HowChosen:
		s = "Выбрано"
	case plugin.HowGone:
		s = "Вопрос снят"
	default:
		s = "Отвечено"
	}

	switch {
	case cl.By == "owner":
		s += " тобой"
	case strings.HasPrefix(cl.By, "plugin "):
		s += " с телефона"
	case strings.HasPrefix(cl.By, "role "):
		s += " ролью " + strings.TrimPrefix(cl.By, "role ")
	}

	if cl.Text != "" {
		s += ": " + cutRunes(cl.Text, 300)
	}

	return s
}

// age says how long ago, in /todo's words.
func age(since, now time.Time) string {
	d := now.Sub(since)

	switch {
	case d >= 48*time.Hour:
		return fmt.Sprintf("%d дн", int(d.Hours()/24))
	case d >= time.Hour:
		return fmt.Sprintf("%d ч", int(d.Hours()))
	default:
		return fmt.Sprintf("%d мин", max(int(d.Minutes()), 0))
	}
}
