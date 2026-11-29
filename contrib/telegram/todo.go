package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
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

// todo reads a crew's list, whole: a list that does not say it is complete is an error. It returns what waits on the
// owner and, apart, what a role decided by itself and left for his review.
func (s *state) todo(ctx context.Context, cc CrewConf) (items, decided []TodoItem, err error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	var (
		out  []byte
		code int
	)

	if cc.remote() {
		out, code, err = s.remoteCall(ctx, cc, "todo", nil, nil)
	} else {
		out, code, err = s.run(ctx, []string{"zmina", "--crew", cc.Crew, "todo", "ls", "--json"}, nil, nil)
	}

	if err != nil {
		return nil, nil, err
	}

	if code != 0 {
		return nil, nil, fmt.Errorf("exit %d: %s", code, firstLine(out))
	}

	var l TodoList

	dec := json.NewDecoder(bytes.NewReader(out))
	if err := dec.Decode(&l); err != nil {
		return nil, nil, fmt.Errorf("the list does not read: %w", err)
	}

	switch {
	case l.Complete == nil:
		return nil, nil, errors.New("this zmina does not say whether its list is whole: update it")
	case !*l.Complete:
		why := "not whole"
		if len(l.Problems) > 0 {
			why += ": " + l.Problems[0]
		}

		return nil, nil, errors.New(why)
	}

	for _, it := range l.Items {
		if !itemIDRe.MatchString(it.ID) {
			return nil, nil, fmt.Errorf("an item with id %q", it.ID)
		}

		if it.Kind == "decided" {
			decided = append(decided, it) // a role decided it: it waits on nobody, it is there for his review

			continue
		}

		items = append(items, it)
	}

	return items, decided, nil
}

// crewItems is one crew's list, or why it is not there.
type crewItems struct {
	label   string
	items   []TodoItem
	decided []TodoItem
	err     error
	// waiting are its roles that stand on a question on their screen; screens why they were not read.
	waiting []RoleStatus
	screens error
}

// readAll reads the lists of the crews of labels, side by side.
func (s *state) readAll(ctx context.Context, labels []string) []crewItems {
	all := make([]crewItems, len(labels))

	each(labels, func(i int, label string) {
		items, decided, err := s.todo(ctx, s.crews[label])
		all[i] = crewItems{label: label, items: items, decided: decided, err: err}

		if err != nil {
			return
		}

		st, serr := s.status(ctx, s.crews[label])
		all[i].screens = serr

		for _, r := range st.Roles {
			if r.waits() {
				all[i].waiting = append(all[i].waiting, r)
			}
		}
	})

	for _, c := range all {
		if c.err != nil {
			s.logf("%s: todo: %v", c.label, c.err)
		}
	}

	return all
}

// each runs f for every label at once, and returns when all have: what it reads of a crew, never the state.
func each(labels []string, f func(i int, label string)) {
	var wg sync.WaitGroup

	for i, l := range labels {
		wg.Go(func() { f(i, l) })
	}

	wg.Wait()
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

// sameDialog says whether card c, open here, asks the very question role r of the crew of label stands on now: so that
// /todo does not list it twice. A dialog card of that crew and role, of no turn (a turn's question is on no screen), whose
// event names this wait: by the screen's fingerprint and told since this wait began (an earlier wait of the same
// question is another, whose card cannot answer it), or, a card that the role stood waiting a long while, by the moment
// this wait began. skew is the far machine's clock less the hub's. Whatever cannot be established is no: the screen's
// question is listed then, at worst beside its own card, never hidden by another's.
func sameDialog(c Card, label string, r RoleStatus, skew time.Duration) bool {
	if c.Crew != label || c.Closed != nil || c.Event.Event != plugin.Dialog || c.Event.Prompt == plugin.PromptTurn || c.Event.Role != r.Role ||
		r.Since.UnixMilli() <= 0 {
		return false
	}

	rest, ok := strings.CutPrefix(c.Event.ID, r.Role+":")
	if !ok {
		return false
	}

	fingerprint, _, _ := strings.Cut(rest, ":")

	if c.Event.Prompt == plugin.PromptWaiting {
		return fingerprint == "wait-"+strconv.FormatInt(r.Since.UnixMilli(), 10)
	}

	if r.Dialog == nil || r.Dialog.ID == "" || fingerprint != r.Dialog.ID {
		return false
	}

	told, ok := c.told()

	return ok && !told.Add(skew).Before(r.Since)
}

// told is when the card was first sent, or begun to be: false when nothing says.
func (c Card) told() (time.Time, bool) {
	if len(c.Msgs) > 0 {
		first := c.Msgs[0].At
		for _, m := range c.Msgs[1:] {
			if m.At.Before(first) {
				first = m.At
			}
		}

		return first, true
	}

	if c.Sending != nil {
		return *c.Sending, true
	}

	return time.Time{}, false
}

// farSkew is the clock of the machine of the crew of label less the hub's: a relayed machine's as its hello said; 0 for
// one reached over ssh or this machine (taken to keep the same time).
func (s *state) farSkew(label string) time.Duration {
	cc := s.crews[label]
	if cc.Relay == "" || s.relay == nil {
		return 0
	}

	skew, _ := s.relay.skew(cc.Relay)

	return skew
}

// dialogTitle is a dialog's line: its question, or what it is.
func dialogTitle(ev plugin.Event) string {
	return cmp.Or(ev.Question, ev.Subject, ev.Title, "вопрос на экране")
}

// decidedShown is how many decided items of a crew /todo lists.
const decidedShown = 8

// todoList is /todo: everything that waits in the crews of labels, by crew, one line each, in as many messages as it
// takes; then what roles decided without the owner, for his review.
func (s *state) todoList(ctx context.Context, labels []string) []string {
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

	lists := s.readAll(ctx, labels)

	for _, c := range lists {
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
		if !slices.Contains(labels, c.Crew) {
			continue
		}

		line(shortLabel(c.Crew) + "·" + c.Event.Role + "  " + cutRunes(dialogTitle(c.Event), 100) + " · вопрос на экране, могло не дойти; ответ — в терминале")
		n++
	}

	// What waits on a screen, as zmina reads it, whoever was told of it: a role whose very question has an open card here
	// is answered on that card and is not listed again (sameDialog); a card of another question of it hides nothing.
	for _, c := range lists {
		if c.screens != nil {
			line(shortLabel(c.label) + ": экраны не прочитаны (" + cutRunes(c.screens.Error(), 200) + ")")

			continue
		}

		for _, r := range c.waiting {
			skew := s.farSkew(c.label)
			if slices.ContainsFunc(good, func(card Card) bool { return sameDialog(card, c.label, r, skew) }) {
				continue
			}

			q := "вопрос"
			if r.Dialog != nil && r.Dialog.Question != "" {
				q = r.Dialog.Question
			}

			line(shortLabel(c.label) + "·" + r.Role + "  " + cutRunes(q, 100) + " · ждёт ответа на экране; ответ — в терминале (zmina peek " + r.Role + ")")
			n++
		}
	}

	if len(bad) > 0 {
		line(fmt.Sprintf("Карточек не читается: %d (о каждой — отдельное сообщение).", len(bad)))
	}

	if n == 0 && len(bad) == 0 {
		line("Ничего не ждёт.")
	}

	for _, c := range lists {
		if len(c.decided) == 0 {
			continue
		}

		line("")
		line(fmt.Sprintf("%s · решено без тебя: %d", shortLabel(c.label), len(c.decided)))

		for i, it := range c.decided {
			if i == decidedShown {
				line(fmt.Sprintf("… ещё %d: zmina todo ls", len(c.decided)-decidedShown))

				break
			}

			line(it.ID + "  " + cutRunes(cmp.Or(it.Title, it.Text), 100) + ", " + age(it.Created, now))
		}
	}

	flush()

	return parts
}
