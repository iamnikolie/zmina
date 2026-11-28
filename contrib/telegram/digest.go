package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/iamnikolie/zmina/internal/plugin"
)

// The digest: once a day, one screen. Its first line says what changed since the last one (new, closed, waiting now and
// then); then the first three of what waits, each with its buttons and, whole beside them, the words they stand for,
// decides first, then what holds a role, then the oldest, leaving out what went as its own message in the last day; then
// how many more and /todo. What waits is each crew's own list (zmina todo ls --json), read whole or not at all: a crew that
// does not answer, or answers that its list is not complete, is a gap, and nothing of it counts as closed. A dialog whose
// card may not have reached the owner is on no list: it is shown from its card until zmina closes it.

// Digest is digest.json: the last digest that reached the owner: its day, its message and the cards it showed buttons of,
// and what waited then by crew (the "was" of the next). A digest that did not go changes none of it. Attempt is a digest
// that went to Telegram and did not surely fail, written before it is sent: until it is known to have reached the owner
// (and then is the digest on record, in the same write) none is sent again that day, after a restart too. Before the
// first digest reaches the owner the file may hold an attempt alone, its day empty.
type Digest struct {
	Day     string              `json:"day"`
	Msg     int64               `json:"msg"`
	Keys    []string            `json:"keys"`
	Waiting map[string][]string `json:"waiting"`
	Attempt *Attempt            `json:"attempt,omitempty"`
}

// Attempt is a digest of day sent at At whose end is not known: Told once the message that tells the owner it may not
// have arrived (or that Telegram refused it) went, or may have; until then that message is owed, after a restart too.
type Attempt struct {
	Day  string    `json:"day"`
	At   time.Time `json:"at"`
	Told bool      `json:"told,omitempty"`
}

var (
	dayRe = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
	keyRe = regexp.MustCompile(`^[0-9a-f]{16}$`)
)

func checkDay(day string) error {
	if _, err := time.Parse(time.DateOnly, day); err != nil || !dayRe.MatchString(day) {
		return fmt.Errorf("day %q", day)
	}

	return nil
}

func checkDigest(d Digest) error {
	if a := d.Attempt; a != nil {
		if err := checkDay(a.Day); err != nil {
			return fmt.Errorf("attempt: %w", err)
		}

		if a.At.IsZero() {
			return errors.New("attempt: no time")
		}

		if d.Day != "" && a.Day <= d.Day {
			return fmt.Errorf("attempt of %s: not after the digest of %s", a.Day, d.Day)
		}
	}

	if d.Day == "" {
		if d.Attempt == nil {
			return errors.New("no day and no attempt")
		}

		if d.Msg != 0 || len(d.Keys) > 0 || len(d.Waiting) > 0 {
			return errors.New("a digest with no day")
		}
	} else if err := checkDay(d.Day); err != nil {
		return err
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

// readDigest reads digest.json: what it holds, whether a digest reached the owner (its day is not empty), or the error.
// A file not there is an empty one.
func (s *state) readDigest() (Digest, bool, error) {
	d, err := load(s.digestPath(), checkDigest)
	if missing(err) {
		return Digest{Keys: []string{}, Waiting: map[string][]string{}}, false, nil
	}

	if err != nil {
		return Digest{}, false, err
	}

	return d, d.Day != "", nil
}

// writeDigest writes d, or removes the file when d holds neither a digest nor an attempt.
func (s *state) writeDigest(d Digest) error {
	if d.Day == "" && d.Attempt == nil {
		if err := os.Remove(s.digestPath()); err != nil && !missing(err) {
			return err
		}

		return nil
	}

	return save(s.digestPath(), d, checkDigest)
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

// digestStep sends the day's digest once it is due. digest.json is the last digest that reached the owner, and only that:
// a send that failed leaves it as it is, so the next one still says what changed since what he saw. A send is written
// down as an attempt first, so a digest that may have gone is never sent again that day, by this hub or one started
// after it stopped.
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

	if a := prev.Attempt; a != nil && a.Day >= today {
		// One went today and may have arrived: not again today.
		s.sentDay = today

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
		tried := prev
		tried.Attempt = &Attempt{Day: today, At: s.now().UTC()}

		if err := s.writeDigest(tried); err != nil {
			// Not written down, not sent.
			s.fault("write digest", "digest.json не пишется: "+err.Error())
			s.digestLater(err)

			return
		}

		id, err := s.bot.Send(ctx, s.OwnerID, m)
		if err != nil {
			s.digestFailed(today, prev, tried, err)

			return
		}

		d.Msg = id
	}

	// Gone: not again today, even if its record does not write (then its attempt stays, and says so after a restart).
	s.digestN, s.digestTry, s.sentDay = 0, time.Time{}, today

	if err := s.writeDigest(d); err != nil {
		s.fault("write digest", "digest.json не пишется: "+err.Error())
	}
}

// digestFailed is a digest that did not reach the owner: digest.json stays the last one that did. One that surely did not go
// is still due: its attempt is taken back and it is tried again later, as long as it takes. One refused, or that may have
// gone, keeps its attempt, is not sent again blindly today, and the owner is told (its buttons press nothing: it is not
// the digest on record).
func (s *state) digestFailed(today string, prev, tried Digest, err error) {
	if failKind(err) == notSent {
		if werr := s.writeDigest(prev); werr != nil {
			// The attempt stays: it is not sent again today.
			s.fault("write digest", "digest.json не пишется: "+werr.Error())
		}

		s.digestLater(err)

		return
	}

	s.digestN, s.digestTry, s.sentDay = 0, time.Time{}, today
	s.logf("digest: %v; not sent again today", err)

	why := "могла не дойти"
	if failKind(err) == refused {
		why = "не принята Telegram"
	}

	// The attempt is on disk, not told: the message below is owed until it goes.
	s.digestNotice(today, fmt.Sprintf("сводка за %s %s (%v). Она не записана как полученная: следующая скажет, что изменилось с последней дошедшей. Что ждёт — /todo.", today, why, err))
}

// digestNotice tells the owner a digest of day may not have reached him, and marks its attempt told only once that
// message went (or may have): one that surely did not go is owed still, and a restart tells it again (recoverDigest).
func (s *state) digestNotice(day, msg string) {
	k := "digest " + day

	s.settle[k] = func() { s.digestTold(day) }
	s.fault(k, msg)

	if s.told[k] {
		// Told already while this hub runs.
		delete(s.settle, k)
		s.digestTold(day)
	}
}

// digestTold records that the owner was told of day's attempt.
func (s *state) digestTold(day string) {
	d, _, err := s.readDigest()
	if err != nil {
		s.corrupt(err)

		return
	}

	if a := d.Attempt; a == nil || a.Day != day || a.Told {
		return
	}

	d.Attempt.Told = true
	if err := s.writeDigest(d); err != nil {
		s.fault("write digest", "digest.json не пишется: "+err.Error())
	}
}

// digestLater puts the digest's next try off, longer each time, or as long as Telegram asks.
func (s *state) digestLater(err error) {
	s.digestN++
	wait := time.Duration(min(s.digestN, 6)) * 5 * time.Minute

	var ce *CallError
	if errors.As(err, &ce) && ce.After > wait {
		wait = ce.After
	}

	s.digestTry = s.now().Add(wait)
	s.logf("digest: %v; again in %v", err, wait)
}

// recoverDigest settles a digest a hub that stopped was sending, or whose notice it still owed: it may have gone, so it is
// not sent again that day, and the owner is told, until that message goes.
func (s *state) recoverDigest() {
	d, _, err := s.readDigest()
	if err != nil {
		s.corrupt(err)

		return
	}

	a := d.Attempt
	if a == nil || a.Told {
		return
	}

	s.digestNotice(a.Day, fmt.Sprintf("сводка за %s могла не дойти. Она не записана как полученная и в тот день снова не отправляется. Что ждёт — /todo.", a.Day))
}

// pick is one item the digest may show: of a crew, with its card when the hub has one; or a dialog whose card may not
// have reached the owner (no item of the list: a question on a role's screen).
type pick struct {
	label string
	item  TodoItem
	card  *Card
	holds bool
}

func (p pick) dialog() bool { return p.card != nil && p.card.Event.Event == plugin.Dialog }

// lost are the dialogs whose card may not have reached the owner and that are not closed: they are on no list, so the
// digest and /todo show them from the cards, until zmina's answered (or gone) closes them. A list that does not name them
// says nothing of them.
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

	dialogs := lost(cards)
	for _, c := range dialogs {
		picks = append(picks, pick{label: c.Crew, item: TodoItem{ID: c.Event.Role, Title: dialogTitle(c.Event)}, card: c, holds: true})
	}

	changedOrWaits = waiting > 0 || added > 0 || closed > 0 || len(gaps) > 0 || len(dialogs) > 0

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

	// Fewer words shown, then fewer buttons, until it fits: a button only beside the whole words it stands for.
	for _, room := range []offerRoom{{rec: true, opts: true}, {opts: true}, {}} {
		m, keys := s.digestText(picks, gaps, had, added, closed, waiting, was, quarantined, room, now)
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

func (s *state) digestText(picks []pick, gaps []string, had bool, added, closed, waiting, was, quarantined int, room offerRoom, now time.Time) (Message, []string) {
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
		t.add(n + ". " + shortLabel(p.label) + "·" + p.item.ID + "  " + cutRunes(title, 80))

		if !p.item.Created.IsZero() {
			t.add(", " + age(p.item.Created, now))
		}

		if p.item.Decide || p.item.Security {
			t.add(" · решить")
		}

		if p.holds {
			t.add(" · держит роль")
		}

		if p.card != nil && p.card.Uncertain {
			t.add(" · могло не дойти")
		}

		o := s.digestOffer(p, n, room)
		o.show(&t, n)

		if len(o.rows) == 0 && p.dialog() {
			t.add(" · ответ — в терминале")
		}

		if len(o.rows) > 0 {
			rows = append(rows, o.rows...)
			keys = append(keys, o.key)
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

// offerRoom is what the digest has room to show whole: the recommendations (and so their yes), the options (and so their
// buttons).
type offerRoom struct{ rec, opts bool }

// offer is what the digest offers of one pick: its buttons, the card they press, and the words they stand for, each shown
// whole beside them: the recommendation a yes takes, every option a button names by number, a dialog's question and call.
type offer struct {
	rows     [][]Button
	key      string
	rec      string
	opts     []plugin.Option
	question string
	subject  string
}

// show puts an offer's words under the pick's line: a button is never cut, it is short (1·Да, 1.2, 1·Готово), and what it
// stands for is here whole.
func (o offer) show(t *text, n string) {
	if o.rec != "" {
		t.nl()
		t.add("   Рекомендация: ")
		t.bold(o.rec)
	}

	if o.question != "" {
		t.nl()
		t.quote(cutRunes(o.question, 300))
	}

	if o.subject != "" {
		t.nl()
		t.pre(o.subject)
	}

	for _, op := range o.opts {
		t.nl()
		t.add("   " + n + "." + strconv.Itoa(op.N) + " " + op.Text)

		if op.Detail != "" {
			t.add(" — " + op.Detail)
		}
	}
}

// digestOffer is a pick's offer in the digest, from its card, only while the card is open and, for an item, shows what the
// list says now: a yes only when the recommendation is the card's and room shows it whole, an option only when room shows
// its words whole. A dialog's buttons are its card's, its question and call shown with them.
func (s *state) digestOffer(p pick, n string, room offerRoom) offer {
	c := p.card
	if c == nil || c.Closed != nil || c.Event.Answer == nil || c.Event.NeedsTerminal || c.Event.Action != "" || c.Event.Test {
		return offer{}
	}

	ev := c.Event
	if !p.dialog() && !sameAsList(ev, p.item) {
		return offer{}
	}

	k, r := key(c.Crew, ev.ID), rev(ev)
	o := offer{key: k}

	var row []Button

	push := func(label, tap string) {
		row = append(row, Button{Text: label, Data: pressData(k, r, tap)})
		if len(row) == 2 {
			o.rows = append(o.rows, row)
			row = nil
		}
	}

	if ev.Answer.Yes != nil && room.rec {
		push(n+"·Да", "y")

		o.rec = ev.Recommendation
	}

	if room.opts {
		for _, a := range ev.Answer.Options {
			for _, op := range ev.Options {
				if op.N == a.N {
					push(n+"."+strconv.Itoa(a.N), strconv.Itoa(a.N))

					o.opts = append(o.opts, op)
				}
			}
		}
	}

	if ev.Answer.Done != nil {
		push(n+"·Готово", "d")
	}

	if row != nil {
		o.rows = append(o.rows, row)
	}

	if p.dialog() && len(o.rows) > 0 {
		o.question, o.subject = ev.Question, ev.Subject
	}

	return o
}

// sameAsList says whether a card shows what the list says of its item now: the same recommendation, the same options.
func sameAsList(ev plugin.Event, it TodoItem) bool {
	if ev.Recommendation != it.Rec || len(ev.Options) != len(it.Options) {
		return false
	}

	for i, o := range ev.Options {
		if o.Text != it.Options[i] {
			return false
		}
	}

	return true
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
