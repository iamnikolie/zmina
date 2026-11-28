package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/iamnikolie/zmina/internal/plugin"
)

// /todo: what waits, by crew, one line each. What waits is each crew's own list (zmina todo ls --json), read whole or not
// at all: a crew that does not answer, or answers that its list is not complete, is a line that says so. A dialog whose
// card may not have reached the owner is on no list: it is shown from its card until zmina closes it. The hub sends no
// overview of its own: /todo is read when the owner asks for it.

// TodoItem is what the hub reads of an item of zmina todo ls --json.
type TodoItem struct {
	ID       string    `json:"id"`
	Kind     string    `json:"kind"`
	Title    string    `json:"title"`
	Text     string    `json:"text"`
	Rec      string    `json:"rec"`
	Options  []string  `json:"options"`
	Blocks   string    `json:"blocks"`
	Security bool      `json:"security"`
	Decide   bool      `json:"decide"`
	Created  time.Time `json:"created"`
}

// TodoList is zmina todo ls --json.
type TodoList struct {
	Items    []TodoItem `json:"items"`
	Complete *bool      `json:"complete"`
	Problems []string   `json:"problems"`
}

// todo reads a crew's list, whole: a list that does not say it is complete is an error.
func (s *state) todo(ctx context.Context, cc CrewConf) ([]TodoItem, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	var (
		out  []byte
		code int
		err  error
	)

	if len(cc.SSH) > 0 {
		out, code, err = s.run(ctx, s.remoteArgv(cc, "todo"), nil, nil)
	} else {
		out, code, err = s.run(ctx, []string{"zmina", "--crew", cc.Crew, "todo", "ls", "--json"}, nil, nil)
	}

	if err != nil {
		return nil, err
	}

	if code != 0 {
		return nil, fmt.Errorf("exit %d: %s", code, firstLine(out))
	}

	var l TodoList

	dec := json.NewDecoder(bytes.NewReader(out))
	if err := dec.Decode(&l); err != nil {
		return nil, fmt.Errorf("the list does not read: %w", err)
	}

	switch {
	case l.Complete == nil:
		return nil, errors.New("this zmina does not say whether its list is whole: update it")
	case !*l.Complete:
		why := "not whole"
		if len(l.Problems) > 0 {
			why += ": " + l.Problems[0]
		}

		return nil, errors.New(why)
	}

	var items []TodoItem

	for _, it := range l.Items {
		if it.Kind == "decided" {
			continue // a role decided it; it waits on nobody
		}

		if !itemIDRe.MatchString(it.ID) {
			return nil, fmt.Errorf("an item with id %q", it.ID)
		}

		items = append(items, it)
	}

	return items, nil
}

// crewItems is one crew's list, or why it is not there.
type crewItems struct {
	label string
	items []TodoItem
	err   error
}

// readAll reads every crew's list.
func (s *state) readAll(ctx context.Context) []crewItems {
	all := make([]crewItems, len(s.hub.order))

	for i, label := range s.hub.order {
		items, err := s.todo(ctx, s.crews[label])
		all[i] = crewItems{label: label, items: items, err: err}

		if err != nil {
			s.logf("%s: todo: %v", label, err)
		}
	}

	return all
}

// lost are the dialogs whose card may not have reached the owner and that are not closed: they are on no list, so /todo
// shows them from the cards, until zmina's answered (or gone) closes them. A list that does not name them says nothing of
// them. Nothing brings them back on its own: they are seen when the owner asks for /todo.
func lost(cards []Card) []*Card {
	var out []*Card

	for i := range cards {
		if c := &cards[i]; c.Event.Event == plugin.Dialog && c.Closed == nil && c.Uncertain {
			out = append(out, c)
		}
	}

	return out
}

// dialogTitle is a dialog's line: its question, or what it is.
func dialogTitle(ev plugin.Event) string {
	return cmp.Or(ev.Question, ev.Subject, ev.Title, "вопрос на экране")
}

// todoList is /todo: everything that waits, by crew, one line each, in as many messages as it takes.
func (s *state) todoList(ctx context.Context) []string {
	now := s.now().In(s.loc)

	var (
		parts []string
		t     text
	)

	flush := func() {
		if t.html() != "" {
			parts = append(parts, t.html())
		}

		t = text{}
	}

	line := func(s string) {
		if u16(s)+1 > t.left() {
			flush()
		}

		if t.html() != "" {
			t.nl()
		}

		t.add(s)
	}

	n := 0

	good, bad, err := s.cards()
	if err != nil {
		line("карточки не читаются: " + cutRunes(err.Error(), 200))
	}

	for _, e := range bad {
		s.corrupt(e)
	}

	for _, c := range s.readAll(ctx) {
		if c.err != nil {
			line(shortLabel(c.label) + ": нет ответа (" + cutRunes(c.err.Error(), 200) + ")")

			continue
		}

		for _, it := range c.items {
			title := it.Title
			if title == "" {
				title = it.Text
			}

			l := shortLabel(c.label) + "·" + it.ID + "  " + cutRunes(title, 100) + ", " + age(it.Created, now)
			if it.Decide || it.Security {
				l += " · решить"
			}

			line(l)
			n++
		}
	}

	for _, c := range lost(good) {
		line(shortLabel(c.Crew) + "·" + c.Event.Role + "  " + cutRunes(dialogTitle(c.Event), 100) + " · вопрос на экране, могло не дойти; ответ — в терминале")
		n++
	}

	if len(bad) > 0 {
		line(fmt.Sprintf("Карточек не читается: %d (о каждой — отдельное сообщение).", len(bad)))
	}

	if n == 0 && len(bad) == 0 {
		line("Ничего не ждёт.")
	}

	flush()

	return parts
}
