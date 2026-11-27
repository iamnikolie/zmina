package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"time"
)

// The digest: once a day, one screen. Its first line says what changed since the last one (new, closed, waiting now and
// then); then the first three of what waits, each with its buttons, decides first, then what holds a role, then the
// oldest, leaving out what went as its own message in the last day; then how many more and /todo. What waits is each
// crew's own list (zmina todo ls --json), read whole or not at all: a crew that does not answer, or answers that its list
// is not complete, is a gap, and nothing of it counts as closed.

// Digest is digest.json: the day the last digest went, its message and the cards it showed buttons of, and what waited
// then by crew (the "was" of the next).
type Digest struct {
	Day     string              `json:"day"`
	Msg     int64               `json:"msg"`
	Keys    []string            `json:"keys"`
	Waiting map[string][]string `json:"waiting"`
}

var (
	dayRe = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
	keyRe = regexp.MustCompile(`^[0-9a-f]{16}$`)
)

func checkDigest(d Digest) error {
	if _, err := time.Parse(time.DateOnly, d.Day); err != nil || !dayRe.MatchString(d.Day) {
		return fmt.Errorf("day %q", d.Day)
	}

	if d.Msg < 0 {
		return errors.New("msg below 0")
	}

	if d.Keys == nil || d.Waiting == nil {
		return errors.New("keys and waiting are needed")
	}

	for _, k := range d.Keys {
		if !keyRe.MatchString(k) {
			return fmt.Errorf("keys: %q", k)
		}
	}

	for label, ids := range d.Waiting {
		if !labelRe.MatchString(label) {
			return fmt.Errorf("waiting: label %q", label)
		}

		for _, id := range ids {
			if !itemIDRe.MatchString(id) {
				return fmt.Errorf("waiting %s: id %q", label, id)
			}
		}
	}

	return nil
}

func (h *hub) digestPath() string { return filepath.Join(h.State, "digest.json") }

// readDigest reads digest.json: (digest, true, nil), none yet, or the error.
func (s *state) readDigest() (Digest, bool, error) {
	d, err := load(s.digestPath(), checkDigest)
	if missing(err) {
		return Digest{}, false, nil
	}

	if err != nil {
		return Digest{}, false, err
	}

	return d, true, nil
}

// inDigest says whether message id is the last digest and showed the buttons of card k.
func (s *state) inDigest(id int64, k string) bool {
	d, ok, err := s.readDigest()
	if err != nil {
		s.corrupt(err)

		return false
	}

	return ok && d.Msg == id && slices.Contains(d.Keys, k)
}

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

// digestStep sends the day's digest once it is due.
func (s *state) digestStep(ctx context.Context) {
	if s.digest < 0 {
		return
	}

	now := s.now().In(s.loc)
	if now.Hour()*60+now.Minute() < s.digest || now.Before(s.digestTry) {
		return
	}

	today := now.Format(time.DateOnly)

	prev, had, err := s.readDigest()
	if err != nil {
		s.corrupt(err)

		return
	}

	if (had && prev.Day >= today) || s.sentDay == today {
		return
	}

	good, bad, err := s.cards()
	if err != nil {
		s.fault("cards", "карточки не читаются: "+err.Error())

		return
	}

	for _, e := range bad {
		s.corrupt(e)
	}

	all := s.readAll(ctx)
	m, d, send := s.makeDigest(prev, had, all, good, now)
	d.Day = today

	if send {
		id, err := s.bot.Send(ctx, s.OwnerID, m)
		if err != nil {
			s.digestN++
			if s.digestN < 5 {
				s.digestTry = s.now().Add(time.Duration(s.digestN) * 5 * time.Minute)
				s.logf("digest: %v; again later", err)

				return
			}

			s.logf("digest: %v; given up for today", err)
		}

		d.Msg = id
	}

	// Gone (or given up): not again today, even if its record does not write.
	s.digestN, s.digestTry, s.sentDay = 0, time.Time{}, today

	if err := save(s.digestPath(), d, checkDigest); err != nil {
		s.fault("write digest", "digest.json не пишется: "+err.Error())
	}
}

// pick is one item the digest may show: of a crew, with its card when the hub has one.
type pick struct {
	label string
	item  TodoItem
	card  *Card
	holds bool
}

// makeDigest is the digest's message, the record it leaves, and whether there is anything to send.
func (s *state) makeDigest(prev Digest, had bool, all []crewItems, cards []Card, now time.Time) (Message, Digest, bool) {
	rec := Digest{Keys: []string{}, Waiting: map[string][]string{}}
	byKey := map[string]*Card{}

	for i := range cards {
		byKey[key(cards[i].Crew, cards[i].Event.ID)] = &cards[i]
	}

	var (
		picks          []pick
		gaps           []string
		added, closed  int
		waiting, was   int
		changedOrWaits bool
	)

	for _, ids := range prev.Waiting {
		was += len(ids)
	}

	for _, c := range all {
		if c.err != nil {
			gaps = append(gaps, shortLabel(c.label))
			if ids, ok := prev.Waiting[c.label]; ok {
				rec.Waiting[c.label] = ids // not read: carried, never counted closed
				waiting += len(ids)
			}

			continue
		}

		ids := []string{}
		before := prev.Waiting[c.label]
		_, known := prev.Waiting[c.label]

		for _, it := range c.items {
			ids = append(ids, it.ID)

			if known && !slices.Contains(before, it.ID) {
				added++
			}

			card := byKey[key(c.label, it.ID)]
			p := pick{label: c.label, item: it, card: card, holds: it.Blocks != ""}

			if card != nil && card.Event.Event == "blocking" && card.Closed == nil {
				p.holds = true
			}

			// What went as its own message in the last day is not shown again (unless it may not have reached him).
			if card != nil && card.Closed == nil && !card.Uncertain && now.Sub(card.lastSent()) < 24*time.Hour {
				continue
			}

			picks = append(picks, p)
		}

		for _, id := range before {
			if !slices.Contains(ids, id) {
				closed++
			}
		}

		sort.Strings(ids)
		rec.Waiting[c.label] = ids
		waiting += len(ids)
	}

	changedOrWaits = waiting > 0 || added > 0 || closed > 0 || len(gaps) > 0

	sort.SliceStable(picks, func(i, j int) bool {
		a, b := picks[i], picks[j]
		if da, db := a.item.Decide || a.item.Security, b.item.Decide || b.item.Security; da != db {
			return da
		}

		if a.holds != b.holds {
			return a.holds
		}

		return a.item.Created.Before(b.item.Created)
	})

	quarantined := s.quarantined()
	if !changedOrWaits && quarantined == 0 {
		return Message{}, rec, false
	}

	// Fewer recommendations shown, then none, until it fits.
	for _, withRec := range []bool{true, false} {
		m, keys := s.digestText(picks, gaps, had, added, closed, waiting, was, quarantined, withRec, now)
		if m.HTML != "" {
			if keys != nil {
				rec.Keys = keys
			}

			return m, rec, true
		}
	}

	var t text

	t.bold("Сводка · " + dateRu(now))
	t.nl()
	t.add(fmt.Sprintf("ждёт %d · /todo", waiting))

	return Message{HTML: t.html()}, rec, true
}

const digestTop = 3

func (s *state) digestText(picks []pick, gaps []string, had bool, added, closed, waiting, was, quarantined int, withRec bool, now time.Time) (Message, []string) {
	var (
		t    text
		rows [][]Button
		keys []string
	)

	t.bold("Сводка · " + dateRu(now))
	t.add(" · ")

	if had {
		t.add(fmt.Sprintf("новое %d · закрыто %d · ждёт %d (было %d)", added, closed, waiting, was))
	} else {
		t.add(fmt.Sprintf("ждёт %d", waiting))
	}

	for i, p := range picks {
		if i == digestTop {
			break
		}

		n := strconv.Itoa(i + 1)
		title := p.item.Title
		if title == "" {
			title = p.item.Text
		}

		t.nl()
		t.add(n + ". " + shortLabel(p.label) + "·" + p.item.ID + "  " + cutRunes(title, 80) + ", " + age(p.item.Created, now))

		if p.item.Decide || p.item.Security {
			t.add(" · решить")
		}

		if p.holds {
			t.add(" · держит роль")
		}

		if p.card != nil && p.card.Uncertain {
			t.add(" · могло не дойти")
		}

		row, showRec := s.digestButtons(p, n, withRec)
		if showRec {
			t.nl()
			t.add("   Рекомендация: ")
			t.bold(p.item.Rec)
		}

		if len(row) > 0 {
			rows = append(rows, row...)
			keys = append(keys, key(p.label, p.item.ID))
		}
	}

	if rest := len(picks) - min(len(picks), digestTop); rest > 0 {
		t.nl()
		t.add(fmt.Sprintf("Ещё %d · /todo", rest))
	}

	if len(gaps) > 0 {
		t.nl()
		t.add("Нет ответа: " + joinRu(gaps) + " (их пункты не считаются закрытыми)")
	}

	if quarantined > 0 {
		t.nl()
		t.add(fmt.Sprintf("В карантине событий: %d (state/quarantine)", quarantined))
	}

	if !t.fits() {
		return Message{}, nil
	}

	sort.Strings(keys)

	return Message{HTML: t.html(), Rows: rows}, keys
}

// digestButtons are an item's buttons in the digest, from its card, only while the card is open and shows what the list
// says now: a yes only when the recommendation is the card's and is shown whole beside it.
func (s *state) digestButtons(p pick, n string, withRec bool) ([][]Button, bool) {
	c := p.card
	if c == nil || c.Closed != nil || c.Event.Answer == nil || c.Event.NeedsTerminal || c.Event.Action != "" {
		return nil, false
	}

	ev := c.Event
	if ev.Recommendation != p.item.Rec || len(ev.Options) != len(p.item.Options) {
		return nil, false
	}

	for i, o := range ev.Options {
		if o.Text != p.item.Options[i] {
			return nil, false
		}
	}

	k, r := key(c.Crew, ev.ID), rev(ev)

	var (
		row     []Button
		rows    [][]Button
		showRec bool
	)

	push := func(label, tap string) {
		row = append(row, Button{Text: cutRunes(n+"·"+label, 32), Data: pressData(k, r, tap)})
		if len(row) == 2 {
			rows = append(rows, row)
			row = nil
		}
	}

	if ev.Answer.Yes != nil && withRec {
		push("Да", "y")

		showRec = true
	}

	for _, o := range ev.Answer.Options {
		push(optionText(ev, o.N), strconv.Itoa(o.N))
	}

	if ev.Answer.Done != nil {
		push("Готово", "d")
	}

	if row != nil {
		rows = append(rows, row)
	}

	return rows, showRec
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

	if n == 0 {
		line("Ничего не ждёт.")
	}

	flush()

	return parts
}

var monthsRu = []string{"янв", "фев", "мар", "апр", "мая", "июн", "июл", "авг", "сен", "окт", "ноя", "дек"}

func dateRu(t time.Time) string { return strconv.Itoa(t.Day()) + " " + monthsRu[t.Month()-1] }

func joinRu(xs []string) string {
	out := ""

	for i, x := range xs {
		if i > 0 {
			out += ", "
		}

		out += x
	}

	return out
}
