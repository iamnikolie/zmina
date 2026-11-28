package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"github.com/iamnikolie/zmina/internal/plugin"
)

// runner runs a program: argv, what goes on its stdin, environment additions. It returns what it printed (stdout and
// stderr together) and its exit code; err only when it could not be run. The hub's is execRunner; the tests' a fake.
type runner func(ctx context.Context, argv []string, stdin []byte, env []string) ([]byte, int, error)

// state is the hub at work: the config, the bot, the runner, the clock, and what it owes the owner to tell.
type state struct {
	*hub
	bot  Bot
	run  runner
	now  func() time.Time
	logf func(format string, args ...any)

	// faults are what the owner is to be told of a file that does not read or write, by a key; told those that went.
	faults map[string]string
	told   map[string]bool
	order  []string
	// settle is what to record once a fault's message went (or may have): a debt kept on disk until then.
	settle map[string]func()

	// wait holds a spool file back until a time (a send that did not go); digestTry the digest's next try.
	wait      map[string]time.Time
	digestTry time.Time
	digestN   int
	sentDay   string
	editTry   time.Time
}

func newState(h *hub, bot Bot, run runner, logw io.Writer) *state {
	logger := log.New(logw, "", log.LstdFlags)

	return &state{hub: h, bot: bot, run: run, now: time.Now, logf: logger.Printf, faults: map[string]string{}, told: map[string]bool{},
		wait: map[string]time.Time{}, settle: map[string]func(){}}
}

// fault queues one message for the owner about what does not work, once per key while the hub runs.
func (s *state) fault(k, msg string) {
	s.logf("fault: %s", msg)

	if s.told[k] {
		return
	}

	if _, ok := s.faults[k]; !ok {
		s.order = append(s.order, k)
	}

	s.faults[k] = msg
}

// tellFaults sends what is queued for the owner; what does not go waits for the next pass.
func (s *state) tellFaults(ctx context.Context) {
	for len(s.order) > 0 {
		k := s.order[0]

		var t text

		t.bold("zmina-telegram: что-то не так")
		t.nl()
		t.add(s.faults[k])

		if _, err := s.bot.Send(ctx, s.OwnerID, Message{HTML: t.html()}); err != nil && failKind(err) == notSent {
			return
		}

		s.told[k] = true
		delete(s.faults, k)
		s.order = s.order[1:]

		if f := s.settle[k]; f != nil {
			delete(s.settle, k)
			f()
		}
	}
}

// corrupt says a file does not read, and that it was left as it is.
func (s *state) corrupt(err error) {
	var c *Corrupt
	if errors.As(err, &c) {
		s.fault("corrupt "+c.Path, fmt.Sprintf("файл не читается (%s), оставлен как есть: %s. Пока он такой, всё, что от него зависит, стоит.", c.Why, c.Path))

		return
	}

	s.fault("io "+err.Error(), "ошибка файла: "+err.Error())
}

// step is what came of one spool file.
type step int

const (
	stepDone step = iota // done: the file goes
	stepHold             // it stays for a later pass; the files after it of the same card wait too
	stepStop             // Telegram cannot be reached now: the pass stops
)

// pass takes every crew's spool once.
func (s *state) pass(ctx context.Context) {
	for _, label := range s.hub.order {
		if s.passCrew(ctx, s.crews[label]) == stepStop {
			return
		}
	}
}

func (s *state) passCrew(ctx context.Context, cc CrewConf) step {
	dir := s.crewSpool(cc)

	names, err := spoolList(dir)
	if err != nil {
		s.fault("spool "+dir, "spool не читается: "+err.Error())

		return stepHold
	}

	held := map[string]bool{}
	now := s.now()

	for _, name := range names {
		path := filepath.Join(dir, name)

		if t, ok := s.wait[path]; ok && now.Before(t) {
			return stepHold
		}

		line, err := os.ReadFile(path)
		if err != nil {
			s.fault("spool "+path, "spool не читается: "+err.Error())

			continue
		}

		fits := nameFits(name, line)

		ev, err := decodeEvent(line)
		if !fits {
			err = errors.New("не та строка, сумма которой в имени файла")
		}

		if err != nil {
			dst, qerr := s.quarantine(cc.Label, path)
			if qerr != nil {
				s.fault("quarantine "+path, fmt.Sprintf("событие из %s не читается (%v) и не переносится в quarantine (%v): %s", shortLabel(cc.Label), err, qerr, path))

				continue
			}

			if fits {
				// The remote spool holds these same bytes: a fetch that brings them again is acked, not quarantined twice.
				s.taken(cc, path, line, false)
			}

			s.fault("quarantine "+dst, fmt.Sprintf("событие из %s не читается (%v): отложено как есть в %s и повторяться не будет. Что там было, смотри в zmina todo.", shortLabel(cc.Label), err, dst))

			continue
		}

		k := key(cc.Label, ev.ID)
		if held[k] {
			continue
		}

		switch st := s.apply(ctx, cc, ev); st {
		case stepDone:
			delete(s.wait, path)
			s.taken(cc, path, nil, true)
		case stepHold:
			held[k] = true
		case stepStop:
			s.wait[path] = now.Add(time.Minute)

			return stepStop
		}
	}

	return stepDone
}

// taken is a spool file done with: removed, or, of a crew fetched over ssh, kept in taken/ under its name as its receipt,
// the bytes taken (moved there when move, else data written there: the file itself went to quarantine), until the remote
// spool no longer has it.
func (s *state) taken(cc CrewConf, path string, data []byte, move bool) {
	var err error

	switch {
	case len(cc.SSH) == 0:
		if move {
			err = os.Remove(path)
		}
	case move:
		dir := s.takenDir(cc.Label)
		if err = os.MkdirAll(dir, 0o700); err == nil {
			err = os.Rename(path, filepath.Join(dir, filepath.Base(path)))
		}
	default:
		err = writeFile(filepath.Join(s.takenDir(cc.Label), filepath.Base(path)), data)
	}

	if err != nil && !missing(err) {
		s.fault("spool "+path, "spool-файл не удаляется: "+err.Error())
	}
}

// apply does what one event says, for the crew cc.
func (s *state) apply(ctx context.Context, cc CrewConf, ev plugin.Event) step {
	if ev.Test {
		return s.applyTest(ctx, cc, ev)
	}

	k := key(cc.Label, ev.ID)

	card, have, err := s.readCard(k)
	if err != nil {
		s.corrupt(err)

		return stepHold
	}

	if ev.Event == plugin.Answered {
		// checkEvent took only a close whose time reads.
		at, _ := time.Parse(time.RFC3339, ev.Closed)

		// Never shown, closed already, or a close of a wait before the one the card is of (told again after the item was
		// opened anew): nothing to close.
		if !have || card.Closed != nil || at.Before(opened(card.Event)) {
			return stepDone
		}

		card.Closed = &Closed{At: at.UTC(), How: ev.How, By: ev.By, Text: ev.Text}

		return s.close(ctx, card)
	}

	bound, dropped := s.argvs(cc).bind(ev)
	if len(dropped) > 0 {
		s.logf("%s %s: answers not offered, not as the hub builds them: %v", cc.Label, ev.ID, dropped)
	}

	next, send := s.plan(card, have, cc.Label, bound)
	if next == nil {
		return stepDone
	}

	if send && bound.Class == "decide" && bound.Event == plugin.Ask {
		n, err := s.decidesToday()
		if err != nil {
			s.corrupt(err)

			send = false
		} else if n >= s.cap {
			s.logf("%s %s: the day's %d decides went; it waits first in the digest", cc.Label, ev.ID, s.cap)

			send = false
		}
	}

	if !send {
		if err := s.writeCard(*next); err != nil {
			s.fault("write "+k, "карточка не пишется: "+err.Error())

			return stepHold
		}

		return stepDone
	}

	return s.send(ctx, card, have, *next)
}

// plan is what an event does to a card: the card as it will be (nil: nothing changes) and whether it goes as a message.
func (s *state) plan(card Card, have bool, label string, ev plugin.Event) (*Card, bool) {
	now := sendsNow(ev)

	if !have {
		return &Card{Crew: label, Event: ev}, now
	}

	prev := card.Event

	if card.Closed != nil {
		// A closed item comes back only as one opened after it: anything else is a replay of what was closed.
		if !opened(ev).After(opened(prev)) {
			return nil, false
		}

		return &Card{Crew: label, Event: ev}, now
	}

	next := card
	next.Event = ev

	switch {
	case ev.Class == "decide" && ev.Repeat > prev.Repeat:
		return &next, true // told again: show it again
	case ev.Event == plugin.Blocking && prev.Event != plugin.Blocking:
		return &next, true // it holds a role up now
	case prev.Class == "look" && ev.Class == "decide":
		return &next, true // made a decide
	case rev(ev) != rev(prev):
		return &next, now && len(card.Msgs) > 0 // its words changed: the old buttons no longer press
	case reflect.DeepEqual(ev, prev):
		return nil, false
	default:
		return &next, false
	}
}

// sendsNow says whether an event goes as its own message: everything but a look (which waits for the digest).
func sendsNow(ev plugin.Event) bool {
	return ev.Event != plugin.Ask || ev.Class != "look"
}

// send sends a card as a message: marked as sending first, so a hub that stops in between never sends it again blindly.
func (s *state) send(ctx context.Context, prev Card, had bool, next Card) step {
	at := s.now().UTC()
	next.Sending = &at

	if err := s.writeCard(next); err != nil {
		s.fault("write "+key(next.Crew, next.Event.ID), "карточка не пишется: "+err.Error())

		return stepHold
	}

	id, err := s.bot.Send(ctx, s.OwnerID, cardMessage(next, shortLabel(next.Crew), false))
	next.Sending = nil

	switch {
	case err == nil:
		next.Uncertain = false
		next.Msgs = append(next.Msgs, Msg{ID: id, At: at, Rev: rev(next.Event), Decide: next.Event.Class == "decide" && next.Event.Event == plugin.Ask})
	case failKind(err) == notSent:
		// It did not go: the card is as it was, and the event is tried again.
		s.logf("%s %s: not sent: %v", next.Crew, next.Event.ID, err)

		if had {
			err = s.writeCard(prev)
		} else {
			err = os.Remove(s.cardPath(key(next.Crew, next.Event.ID)))
		}

		if err != nil {
			s.fault("write "+key(next.Crew, next.Event.ID), "карточка не пишется: "+err.Error())
		}

		return stepStop
	default:
		// Refused, or it may have gone: never sent again blindly; the digest lists it as possibly not seen.
		s.logf("%s %s: %v", next.Crew, next.Event.ID, err)
		next.Uncertain = true
	}

	if err := s.writeCard(next); err != nil {
		s.fault("write "+key(next.Crew, next.Event.ID), "карточка не пишется: "+err.Error())
	}

	return stepDone
}

// close records a card's end and takes the buttons off its messages.
func (s *state) close(ctx context.Context, card Card) step {
	if len(card.Msgs) == 0 {
		card.Closed.Edited = true
	}

	if err := s.writeCard(card); err != nil {
		s.fault("write "+key(card.Crew, card.Event.ID), "карточка не пишется: "+err.Error())

		return stepHold
	}

	if !card.Closed.Edited {
		s.editClosed(ctx, card)
	}

	return stepDone
}

// editClosed edits every message of a closed card to its end, without buttons; once all are, the card says so.
func (s *state) editClosed(ctx context.Context, card Card) {
	m := cardMessage(card, shortLabel(card.Crew), true)

	for _, msg := range card.Msgs {
		if err := s.bot.Edit(ctx, s.OwnerID, msg.ID, m); err != nil && failKind(err) != refused {
			s.logf("%s %s: closing message %d: %v", card.Crew, card.Event.ID, msg.ID, err)

			return
		}
	}

	card.Closed.Edited = true

	if err := s.writeCard(card); err != nil {
		s.fault("write "+key(card.Crew, card.Event.ID), "карточка не пишется: "+err.Error())
	}
}

// applyTest shows an event zmina plugin test made up: a message with no buttons, no card.
func (s *state) applyTest(ctx context.Context, cc CrewConf, ev plugin.Event) step {
	var t text

	t.bold("Проверка · " + shortLabel(cc.Label))
	t.nl()
	t.add("zmina plugin test: событие " + ev.Event + " " + ev.ID + " дошло. Кнопок нет.")

	if _, err := s.bot.Send(ctx, s.OwnerID, Message{HTML: t.html(), Silent: true}); err != nil && failKind(err) == notSent {
		return stepStop
	}

	return stepDone
}

// cards reads every card. A card that does not read is told, and is in bad.
func (s *state) cards() (good []Card, bad []error, err error) {
	ents, err := os.ReadDir(filepath.Join(s.State, "cards"))
	if missing(err) {
		return nil, nil, nil
	}

	if err != nil {
		return nil, nil, err
	}

	for _, e := range ents {
		name := e.Name()
		if !e.Type().IsRegular() || filepath.Ext(name) != ".json" {
			continue
		}

		c, ok, err := s.readCard(name[:len(name)-len(".json")])
		if err != nil {
			bad = append(bad, err)

			continue
		}

		if ok {
			good = append(good, c)
		}
	}

	return good, bad, nil
}

// decidesToday counts the decides sent as their own message today: by the cards, so no counter of its own can drift. A
// card that does not read makes the count unknown, and then nothing more goes (an error).
func (s *state) decidesToday() (int, error) {
	good, bad, err := s.cards()
	if err != nil {
		return 0, err
	}

	if len(bad) > 0 {
		return 0, bad[0]
	}

	y, m, d := s.now().In(s.loc).Date()
	n := 0

	for _, c := range good {
		for _, msg := range c.Msgs {
			if yy, mm, dd := msg.At.In(s.loc).Date(); msg.Decide && yy == y && mm == m && dd == d {
				n++
			}
		}
	}

	return n, nil
}

// recover settles what a hub that stopped left: a card marked sending may have gone, so it is uncertain, not sent again;
// so may a digest it was sending.
func (s *state) recover() {
	s.recoverDigest()

	good, bad, err := s.cards()
	if err != nil {
		s.fault("cards", "карточки не читаются: "+err.Error())

		return
	}

	for _, e := range bad {
		s.corrupt(e)
	}

	for _, c := range good {
		if c.Sending != nil {
			c.Sending, c.Uncertain = nil, true
			if err := s.writeCard(c); err != nil {
				s.fault("write "+key(c.Crew, c.Event.ID), "карточка не пишется: "+err.Error())
			}
		}
	}
}

// editPass retries closing the messages of closed cards whose edit did not go.
func (s *state) editPass(ctx context.Context) {
	if s.now().Before(s.editTry) {
		return
	}

	s.editTry = s.now().Add(5 * time.Minute)

	good, bad, err := s.cards()
	if err != nil {
		return
	}

	for _, e := range bad {
		s.corrupt(e)
	}

	for _, c := range good {
		if c.Closed != nil && !c.Closed.Edited {
			s.editClosed(ctx, c)
		}
	}
}

// msgIDs are the ids of a card's messages.
func (c Card) msgIDs() []int64 {
	ids := make([]int64, 0, len(c.Msgs))
	for _, m := range c.Msgs {
		ids = append(ids, m.ID)
	}

	return ids
}

func (c Card) hasMsg(id int64) bool { return slices.Contains(c.msgIDs(), id) }
