package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/plugin"
)

// A durable file that is well-formed JSON but not what the hub wrote takes the corrupt path before anything moves: the
// file stays byte for byte, nothing is sent or edited, the owner is told. The cases are the faults the first hub's
// reviews found (a field of the wrong type deep in a card, a send record with a broken time) and their neighbours; none
// of them is named in the code: the decoder, the byte-for-byte form and the card's check refuse them as they come.

// sentCard makes a decide of crew acme that went as a message, and returns the path of its card.
func sentCard(w *world) string {
	w.t.Helper()

	w.tell(w.acme, w.ask(w.acme, "A-1", "decide", "blue", "blue", "red"))
	w.pass()

	if len(w.bot.sent) != 1 {
		w.t.Fatalf("sent %d, want 1", len(w.bot.sent))
	}

	return w.cardFile(w.acme, "A-1")
}

func TestCorruptCardTakesTheCorruptPathBeforeAnything(t *testing.T) {
	cases := []struct {
		name     string
		old, new string
		sending  bool // the card is first marked as sending (a hub that stopped mid-send)
	}{
		// The reviews' reproducers.
		{name: "inflight at broken", old: `"sending":"2026-03-02T08:00:01Z"`, new: `"sending":"broken"`, sending: true},
		{name: "text an object", old: `"text":"Which region for the test box?"`, new: `"text":{"bad":"type"}`},
		// Their neighbours, every level of the card.
		{name: "message time broken", old: `"at":"2026-03-02T08:00:01Z"`, new: `"at":"broken"`},
		{name: "message id a string", old: `"id":101`, new: `"id":"101"`},
		{name: "options an object", old: `"options":[{"n":1,"text":"blue"},{"n":2,"text":"red"}]`, new: `"options":{"x":1}`},
		{name: "an answer's argv not strings", old: `"yes":["zmina"`, new: `"yes":[1`},
		{name: "unbound yes, the old form", old: `"--rec-sum","` + asks.RecSum("blue") + `",`, new: ``},
		{name: "a field it does not have", old: `"crew":"laptop/acme"`, new: `"crew":"laptop/acme","remote":{"bad":"type"}`},
		{name: "a field missing", old: `"crew":"laptop/acme",`, new: ``},
		{name: "another crew", old: `"crew":"laptop/acme"`, new: `"crew":"laptop/other"`},
		{name: "a recommendation edited by hand", old: `"recommendation":"blue"`, new: `"recommendation":"red"`},
		{name: "repeat a string", old: `"v":1,`, new: `"v":1,"repeat":"2",`},
		// A key the decoder would take in another case, or twice: the form the hub writes has each once, as named.
		{name: "a key in another case", old: `"crew":"laptop/acme"`, new: `"Crew":"laptop/acme"`},
		{name: "a key twice", old: `"crew":"laptop/acme"`, new: `"crew":"laptop/acme","crew":"laptop/acme"`},
		{name: "a key twice, once in another case", old: `"crew":"laptop/acme"`, new: `"crew":"laptop/acme","CREW":"laptop/acme"`},
		{name: "a key in another case, deep", old: `"recommendation":"blue"`, new: `"Recommendation":"blue"`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			path := sentCard(w)

			if tc.sending {
				c, _ := w.card(w.acme, "A-1")
				at := time.Date(2026, 3, 2, 8, 0, 1, 0, time.UTC)
				c.Sending = &at

				if err := w.s.writeCard(c); err != nil {
					t.Fatal(err)
				}
			}

			replaceIn(t, path, tc.old, tc.new)
			before := mustRead(t, path)

			_, _, err := w.s.readCard(key(w.acme.Label, "A-1"))

			var c *Corrupt
			if !errors.As(err, &c) {
				t.Fatalf("read: %v, want *Corrupt", err)
			}

			sent, edits := len(w.bot.sent), len(w.bot.edits)

			// Everything that touches the card: a repeat, its close, a press, the owner's words, the recovery at start.
			w.tell(w.acme, w.builder(w.acme).Item(plugin.Ask, plugin.Item{ID: "A-1", Role: "dev", Title: "Pick a region", Rec: "blue",
				Class: "decide", Repeat: 1, Opened: w.clock}))
			w.pass()
			w.tell(w.acme, w.answeredEv(w.acme, "A-1", plugin.HowAnswered, "owner", "blue"))
			w.pass()
			w.update(Update{ID: 900, Press: &Press{ID: "p", From: User{ID: owner}, Msg: &TgMsg{ID: 101, Chat: Chat{ID: owner, Type: "private"}},
				Data: "z:" + key(w.acme.Label, "A-1") + ":00000000:y"}})
			w.update(Update{ID: 901, Msg: &TgMsg{ID: 7, From: &User{ID: owner}, Chat: Chat{ID: owner, Type: "private"}, Text: "red",
				ReplyTo: &TgMsg{ID: 101}}})
			w.s.recover()
			w.s.editPass(context.Background())

			if got := mustRead(t, path); !bytes.Equal(got, before) {
				t.Fatalf("the card changed:\n%s\nwas\n%s", got, before)
			}

			// Nothing of the card went or changed on the phone: what went is the hub's replies, no card, no buttons.
			for _, m := range w.bot.sent[sent:] {
				if len(m.Rows) > 0 || strings.Contains(m.HTML, "Pick a region") {
					t.Fatalf("a card went: %s", m.HTML)
				}
			}

			if len(w.bot.edits) != edits {
				t.Fatalf("edits %d, was %d", len(w.bot.edits), edits)
			}

			if got := w.run.answered(); len(got) != 0 {
				t.Fatalf("an answer ran: %v", got)
			}

			// The events wait in the spool, not lost; the owner is told, once.
			if n := len(w.spool(w.acme)); n != 2 {
				t.Fatalf("spool holds %d, want the 2 events kept", n)
			}

			if !contains(w.bot.answers, "не читается") {
				t.Fatalf("the press was answered %v", w.bot.answers)
			}

			w.s.tellFaults(context.Background())
			told := 0

			for _, m := range w.bot.sent[sent:] {
				if strings.Contains(m.HTML, path) {
					told++
				}
			}

			if told != 1 {
				t.Fatalf("the owner was told %d times of %s", told, path)
			}

			after := len(w.bot.sent)
			w.s.pass(context.Background())
			w.s.recover()
			w.s.tellFaults(context.Background())

			if len(w.bot.sent) != after {
				t.Fatalf("told again")
			}
		})
	}
}

func TestDigestStateCorruptStopsTheDigestAndKeepsTheFile(t *testing.T) {
	for _, tc := range []struct{ name, old, new string }{
		{"waiting ids an object", `"laptop/acme":[]`, `"laptop/acme":{"bad":"type"}`},
		{"day broken", `"day":"2026-03-02"`, `"day":"broken"`},
		{"keys missing", `"keys":[],`, ``},
		{"msg a string", `"msg":0`, `"msg":"0"`},
		{"waiting ids null", `"laptop/acme":[]`, `"laptop/acme":null`},
		{"keys null", `"keys":[]`, `"keys":null`},
		{"day in another case", `"day":"2026-03-02"`, `"Day":"2026-03-02"`},
		{"msg twice", `"msg":0`, `"msg":0,"msg":0`},
		{"msg twice, once in another case", `"msg":0`, `"msg":0,"MSG":0`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			w.run.todo[w.acme.Crew] = `{"items":[],"complete":true}`
			w.run.todo[w.site.Crew] = `{"items":[],"complete":true}`
			w.clock = time.Date(2026, 3, 2, 9, 30, 0, 0, time.UTC)
			w.s.digestStep(context.Background())

			path := w.s.digestPath()
			replaceIn(t, path, tc.old, tc.new)
			before := mustRead(t, path)

			w.clock = w.clock.Add(24 * time.Hour)
			sent := len(w.bot.sent)
			w.s.digestStep(context.Background())

			if !bytes.Equal(mustRead(t, path), before) || len(w.bot.sent) != sent {
				t.Fatal("the digest went or its state moved")
			}

			w.s.tellFaults(context.Background())

			if len(w.bot.sent) != sent+1 || !strings.Contains(w.bot.sent[sent].HTML, "digest.json") {
				t.Fatal("the owner was not told")
			}
		})
	}
}

func TestCorruptSpoolEntryIsQuarantinedAndToldAndNeverTriedAgain(t *testing.T) {
	for _, tc := range []struct{ name, line string }{
		{"not JSON", "{\n"},
		{"title an object", `{"v":1,"event":"ask","id":"A-1","title":{"bad":"type"}}` + "\n"},
		{"id a number", `{"v":1,"event":"ask","id":1}` + "\n"},
		{"yes an object", `{"v":1,"event":"ask","id":"A-1","answer":{"yes":{"bad":"type"}}}` + "\n"},
		{"an event it does not know", `{"v":1,"event":"later","id":"A-1"}` + "\n"},
		{"a version it does not read", `{"v":2,"event":"ask","id":"A-1"}` + "\n"},
		{"class null", `{"v":1,"event":"ask","id":"A-1","class":null}` + "\n"},
		{"options null", `{"v":1,"event":"ask","id":"A-1","options":null}` + "\n"},
		{"a yes null, deep", `{"v":1,"event":"ask","id":"A-1","answer":{"yes":null}}` + "\n"},
		{"an option's argv null, deeper", `{"v":1,"event":"ask","id":"A-1","answer":{"options":[{"n":1,"argv":null}]}}` + "\n"},
		{"opened a word", `{"v":1,"event":"ask","id":"A-1","opened":"broken"}` + "\n"},
		{"lapses a word", `{"v":1,"event":"ask","id":"A-1","class":"look","lapses":"soon"}` + "\n"},
		{"answered without closed", `{"v":1,"event":"answered","id":"A-1","how":"answered"}` + "\n"},
		// encoding/json takes a key in any case as the field, and the last of two: the line says one thing to a reader of
		// its keys and another to the decoder.
		{"class null, upper case", `{"v":1,"event":"ask","id":"A-1","CLASS":null}` + "\n"},
		{"class in mixed case", `{"v":1,"event":"ask","id":"A-1","cLaSs":"look"}` + "\n"},
		{"class in a Unicode fold", `{"v":1,"event":"ask","id":"A-1","claſſ":"look"}` + "\n"},
		{"class twice", `{"v":1,"event":"ask","id":"A-1","class":"look","class":"decide"}` + "\n"},
		{"class twice, once in another case", `{"v":1,"event":"ask","id":"A-1","class":"look","Class":"decide"}` + "\n"},
		{"a yes in another case, deep", `{"v":1,"event":"ask","id":"A-1","answer":{"Yes":["zmina"]}}` + "\n"},
		{"a yes null in another case, deep", `{"v":1,"event":"ask","id":"A-1","answer":{"YES":null}}` + "\n"},
		{"an option's argv in another case, deeper", `{"v":1,"event":"ask","id":"A-1","answer":{"options":[{"n":1,"Argv":["zmina"]}]}}` + "\n"},
		{"an option's argv twice, deeper", `{"v":1,"event":"ask","id":"A-1","answer":{"options":[{"n":1,"argv":["a"],"argv":["b"]}]}}` + "\n"},
		{"an option's n twice in a list", `{"v":1,"event":"ask","id":"A-1","options":[{"n":1,"text":"a","N":2}]}` + "\n"},
		{"not UTF-8", "{\"v\":1,\"event\":\"ask\",\"id\":\"A-1\",\"title\":\"\xff\"}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			w.tellLine(w.acme, []byte(tc.line))
			w.pass()

			if len(w.bot.sent) != 0 {
				t.Fatal("sent")
			}

			if _, ok := w.card(w.acme, "A-1"); ok {
				t.Fatal("a card was made")
			}

			if n := len(w.spool(w.acme)); n != 0 {
				t.Fatalf("still in the spool: %d", n)
			}

			q, _ := filepath.Glob(filepath.Join(w.s.State, "quarantine", "*"))
			if len(q) != 1 || string(mustRead(t, q[0])) != tc.line {
				t.Fatalf("quarantine: %v", q)
			}

			w.s.tellFaults(context.Background())

			if len(w.bot.sent) != 1 || !strings.Contains(w.bot.sent[0].HTML, "quarantine") {
				t.Fatalf("not told: %v", w.bot.sent)
			}

			w.pass()
			w.s.tellFaults(context.Background())

			if len(w.bot.sent) != 1 {
				t.Fatal("tried or told again")
			}

			// The digest keeps it in sight.
			w.run.todo[w.acme.Crew] = `{"items":[],"complete":true}`
			w.run.todo[w.site.Crew] = `{"items":[],"complete":true}`
			w.clock = time.Date(2026, 3, 2, 9, 30, 0, 0, time.UTC)
			w.s.digestStep(context.Background())

			if len(w.bot.sent) != 2 || !strings.Contains(w.bot.sent[1].HTML, "В карантине событий: 1") {
				t.Fatalf("digest: %v", w.bot.sent[len(w.bot.sent)-1].HTML)
			}
		})
	}
}

// The outbox entry of the first hub carried its routing as fields, and one of them as an object sent, contaminated a
// card and retried for ever. Here an entry is routed by the spool it is in: a field that claims another place is a field
// the event does not have, and nothing routes by it; a known field of the wrong type quarantines the entry.
func TestASpoolEntryIsRoutedByItsSpoolNotByItsFields(t *testing.T) {
	w := newWorld(t)

	line := strings.Replace(string(w.ask(w.site, "A-5", "decide", "blue").Line()), `{"v":1,`, `{"v":1,"remote":{"bad":"type"},"crew":"laptop/acme",`, 1)
	w.tellLine(w.site, []byte(line))
	w.pass()

	if _, ok := w.card(w.site, "A-5"); !ok {
		t.Fatal("no card of the crew whose spool it came in")
	}

	if _, ok := w.card(w.acme, "A-5"); ok {
		t.Fatal("routed by a field")
	}

	if len(w.bot.sent) != 1 || !strings.Contains(w.bot.sent[0].HTML, "site") {
		t.Fatalf("sent %v", w.bot.sent)
	}
}

func TestACommandIsRefusedWhenItsJournalCannotBeWritten(t *testing.T) {
	w := newWorld(t)
	sentCard(w)

	// updates.json cannot be written: a directory stands where it goes.
	if err := os.MkdirAll(w.s.offsetPath(), 0o700); err != nil {
		t.Fatal(err)
	}

	c, _ := w.card(w.acme, "A-1")
	u := Update{ID: 77, Press: &Press{ID: "p", From: User{ID: owner}, Msg: &TgMsg{ID: 101, Chat: Chat{ID: owner, Type: "private"}},
		Data: pressData(key(w.acme.Label, "A-1"), rev(c.Event), "y")}}

	// Telegram gives the same update again until the hub takes it.
	w.update(u)
	w.update(u)

	if got := w.run.answered(); len(got) != 0 {
		t.Fatalf("ran without its claim: %v", got)
	}

	if len(w.bot.answers) != 1 || !strings.Contains(w.bot.answers[0], "журнал") {
		t.Fatalf("press answers %v", w.bot.answers)
	}

	if c, _ = w.card(w.acme, "A-1"); c.Closed != nil {
		t.Fatal("closed")
	}

	w.s.tellFaults(context.Background())

	if !strings.Contains(w.bot.sent[len(w.bot.sent)-1].HTML, "журнал команд не пишется") {
		t.Fatal("the owner was not told")
	}

	// Once it writes, the same press runs, once.
	if err := os.Remove(w.s.offsetPath()); err != nil {
		t.Fatal(err)
	}

	w.update(u)

	if got := w.run.answered(); len(got) != 1 {
		t.Fatalf("ran %d", len(got))
	}
}

func TestAJournalThatDoesNotReadStopsTheUpdates(t *testing.T) {
	w := newWorld(t)

	if err := save(w.s.offsetPath(), Offset{Next: 5}, checkOffset); err != nil {
		t.Fatal(err)
	}

	replaceIn(t, w.s.offsetPath(), `"next":5`, `"next":"5"`)

	if _, err := w.s.readOffset(); !errors.As(err, new(*Corrupt)) {
		t.Fatalf("read: %v", err)
	}

	replaceIn(t, w.s.offsetPath(), `"next":"5"`, `"next":-1`)

	if _, err := w.s.readOffset(); !errors.As(err, new(*Corrupt)) {
		t.Fatalf("read: %v", err)
	}
}

func TestAHubThatStoppedMidSendNeverSendsAgainBlindly(t *testing.T) {
	w := newWorld(t)
	sentCard(w)

	c, _ := w.card(w.acme, "A-1")
	at := w.clock
	c.Sending = &at
	c.Msgs = []Msg{}

	if err := w.s.writeCard(c); err != nil {
		t.Fatal(err)
	}

	w.s.recover()

	c, _ = w.card(w.acme, "A-1")
	if c.Sending != nil || !c.Uncertain {
		t.Fatalf("%+v", c)
	}

	// The same event again sends nothing; the digest shows it, marked.
	w.tell(w.acme, w.ask(w.acme, "A-1", "decide", "blue", "blue", "red"))
	w.pass()

	if len(w.bot.sent) != 1 {
		t.Fatalf("sent again: %d", len(w.bot.sent))
	}
}

func TestStoreWritesOnlyWhatItReads(t *testing.T) {
	w := newWorld(t)

	unbound := w.ask(w.acme, "A-2", "decide", "blue")
	unbound.Answer.Yes = []string{"zmina", "--crew", w.acme.Crew, "todo", "yes", "--by", "telegram", "--", "A-2"}

	if err := w.s.writeCard(Card{Crew: "laptop/acme", Event: unbound, Msgs: []Msg{}}); err == nil {
		t.Fatal("wrote a card with an unbound yes")
	}
}

// A null decodes as nothing, and nothing encodes back as an empty list or a field left out: a null class made a look a
// decide, a null message list dropped the buttons the close should take off, a null list of ids miscounted yesterday. The
// one boundary refuses a null anywhere, in the spool and in the hub's own files alike.
func TestASpoolNullClassIsQuarantined(t *testing.T) {
	w := newWorld(t)
	ev := w.ask(w.acme, "A-1", "look", "blue")
	w.tellLine(w.acme, bytes.Replace(ev.Line(), []byte(`"class":"look"`), []byte(`"class":null`), 1))
	w.pass()

	q, _ := filepath.Glob(filepath.Join(w.s.State, "quarantine", "*"))
	if _, have := w.card(w.acme, "A-1"); have || len(w.bot.sent) != 0 || len(q) != 1 {
		t.Fatalf("card %v sent %d quarantined %d", have, len(w.bot.sent), len(q))
	}
}

func TestAClosureWhoseTimeDoesNotReadIsQuarantinedNotTakenForNow(t *testing.T) {
	w := newWorld(t)
	path := sentCard(w)
	before := mustRead(t, path)

	ev := w.answeredEv(w.acme, "A-1", plugin.HowAnswered, "owner", "blue")
	ev.Closed = "broken"
	w.tell(w.acme, ev)
	w.pass()

	if c, _ := w.card(w.acme, "A-1"); c.Closed != nil || !bytes.Equal(before, mustRead(t, path)) || len(w.bot.edits) != 0 || w.s.quarantined() != 1 {
		t.Fatalf("closed %+v edits %d quarantined %d", c.Closed, len(w.bot.edits), w.s.quarantined())
	}
}

func TestACardWithNullMessagesTakesTheCorruptPath(t *testing.T) {
	w := newWorld(t)
	path := sentCard(w)

	c, _ := w.card(w.acme, "A-1")
	msgs, _ := encode(c.Msgs)
	replaceIn(t, path, `"msgs":`+strings.TrimSpace(string(msgs)), `"msgs":null`)
	before := mustRead(t, path)

	if _, _, err := w.s.readCard(key(w.acme.Label, "A-1")); !errors.As(err, new(*Corrupt)) {
		t.Fatalf("read: %v, want *Corrupt", err)
	}

	w.tell(w.acme, w.answeredEv(w.acme, "A-1", plugin.HowAnswered, "owner", "blue"))
	w.pass()

	if !bytes.Equal(before, mustRead(t, path)) || len(w.bot.edits) != 0 {
		t.Fatalf("the card changed, edits %d", len(w.bot.edits))
	}
}

func TestDigestStateWithNullIDsTakesTheCorruptPath(t *testing.T) {
	w := newWorld(t)
	w.run.todo[w.acme.Crew] = todoJSON(item{"A-1", "Wait", false, w.clock})
	w.run.todo[w.site.Crew] = todoJSON()
	w.clock = w.clock.Add(2 * time.Hour)
	w.s.digestStep(context.Background())

	replaceIn(t, w.s.digestPath(), `"laptop/acme":["A-1"]`, `"laptop/acme":null`)
	before := mustRead(t, w.s.digestPath())

	if _, _, err := w.s.readDigest(); !errors.As(err, new(*Corrupt)) {
		t.Fatalf("read: %v, want *Corrupt", err)
	}

	sent := len(w.bot.sent)
	w.clock = w.clock.Add(24 * time.Hour)
	w.s.digestStep(context.Background())

	if !bytes.Equal(before, mustRead(t, w.s.digestPath())) || len(w.bot.sent) != sent {
		t.Fatal("the digest went or its state moved")
	}
}

func TestTheHubNeverWritesANull(t *testing.T) {
	w := newWorld(t)

	if err := save(w.s.digestPath(), Digest{Day: "2026-03-02", Keys: []string{}, Waiting: map[string][]string{"laptop/acme": nil}}, checkDigest); err == nil {
		t.Fatal("wrote a null")
	}

	if _, err := os.Stat(w.s.digestPath()); !missing(err) {
		t.Fatalf("a file is there: %v", err)
	}
}

// An update below the journal's offset was claimed before: it is passed over, not acted on again.
func TestAnUpdateBelowTheJournalIsPassedOver(t *testing.T) {
	w := newWorld(t)
	sentCard(w)

	if err := save(w.s.offsetPath(), Offset{Next: 50}, checkOffset); err != nil {
		t.Fatal(err)
	}

	c, _ := w.card(w.acme, "A-1")
	w.update(Update{ID: 49, Press: &Press{ID: "p", From: User{ID: owner}, Msg: &TgMsg{ID: 101, Chat: Chat{ID: owner, Type: "private"}},
		Data: pressData(key(w.acme.Label, "A-1"), rev(c.Event), "y")}})

	if got := w.run.answered(); len(got) != 0 {
		t.Fatalf("ran %v", got)
	}

	if o, err := load(w.s.offsetPath(), checkOffset); err != nil || o.Next != 50 {
		t.Fatalf("offset %+v %v", o, err)
	}
}

// The plugin contract adds fields without moving v: a field the hub does not know is ignored, a null in it too, at the
// top and inside what it knows.
func TestANullInAFieldTheHubDoesNotKnowIsIgnored(t *testing.T) {
	w := newWorld(t)

	line := string(w.ask(w.acme, "A-1", "decide", "blue").Line())
	line = strings.Replace(line, `{"v":1,`, `{"v":1,"later":null,`, 1)
	line = strings.Replace(line, `"answer":{`, `"answer":{"later":null,`, 1)
	// A key the hub does not know in any case is not one of its fields: given twice, or in capitals, it is ignored too.
	line = strings.Replace(line, `{"v":1,`, `{"v":1,"Later":1,"later":2,"LATER":null,`, 1)

	if !strings.Contains(line, `{"v":1,"Later":1,"later":2,"LATER":null,"later":null,`) || !strings.Contains(line, `"answer":{"later":null,`) {
		t.Fatalf("the line is not as the test thinks: %s", line)
	}

	w.tellLine(w.acme, []byte(line))
	w.pass()

	if _, ok := w.card(w.acme, "A-1"); !ok || len(w.bot.sent) != 1 {
		t.Fatalf("not taken: %d sent", len(w.bot.sent))
	}
}

// The decoder takes "Class" as class: a null there must not read as a look with no class.
func TestAKnownFieldNullInAnotherCaseIsQuarantined(t *testing.T) {
	w := newWorld(t)
	ev := w.ask(w.acme, "A-1", "look", "blue")
	line := bytes.Replace(ev.Line(), []byte(`"class":"look"`), []byte(`"Class":null`), 1)
	w.tellLine(w.acme, line)
	w.pass()

	q, _ := filepath.Glob(filepath.Join(w.s.State, "quarantine", "*"))
	if _, have := w.card(w.acme, "A-1"); have || len(w.bot.sent) != 0 || len(q) != 1 || !bytes.Equal(mustRead(t, q[0]), line) {
		t.Fatalf("card %v sent %d quarantined %v", have, len(w.bot.sent), q)
	}

	if len(w.spool(w.acme)) != 0 {
		t.Fatal("left in the spool")
	}
}

func TestAJournalWithAKeyInAnotherCaseOrTwiceDoesNotRead(t *testing.T) {
	for _, tc := range []struct{ name, new string }{
		{"in another case", `"Next":5`},
		{"twice", `"next":5,"next":5`},
		{"twice, once in another case", `"next":5,"NEXT":6`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)

			if err := save(w.s.offsetPath(), Offset{Next: 5}, checkOffset); err != nil {
				t.Fatal(err)
			}

			replaceIn(t, w.s.offsetPath(), `"next":5`, tc.new)

			if _, err := w.s.readOffset(); !errors.As(err, new(*Corrupt)) {
				t.Fatalf("read: %v", err)
			}
		})
	}
}

// An attempt in digest.json is read as strictly as the rest: one that does not read stops the digest, the file kept.
func TestADigestAttemptThatDoesNotReadTakesTheCorruptPath(t *testing.T) {
	for _, tc := range []struct{ name, old, new string }{
		{"day broken", `"attempt":{"day":"2026-03-03"`, `"attempt":{"day":"broken"`},
		{"time a word", `"at":"2026-03-03T09:00:00Z"`, `"at":"soon"`},
		{"time in another form", `"at":"2026-03-03T09:00:00Z"`, `"at":"2026-03-03T09:00:00+00:00"`},
		{"null", `"attempt":{"day":"2026-03-03","at":"2026-03-03T09:00:00Z"}`, `"attempt":null`},
		{"told false written out", `"at":"2026-03-03T09:00:00Z"`, `"at":"2026-03-03T09:00:00Z","told":false`},
		{"told a string", `"at":"2026-03-03T09:00:00Z"`, `"at":"2026-03-03T09:00:00Z","told":"yes"`},
		{"not after the digest", `"attempt":{"day":"2026-03-03"`, `"attempt":{"day":"2026-03-02"`},
		{"day in another case", `"attempt":{"day":"2026-03-03"`, `"attempt":{"Day":"2026-03-03"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			w.run.todo[w.acme.Crew] = todoJSON(item{"A-1", "Wait", false, w.clock})
			w.run.todo[w.site.Crew] = todoJSON()

			d := Digest{Day: "2026-03-02", Msg: 7, Keys: []string{}, Waiting: map[string][]string{},
				Attempt: &Attempt{Day: "2026-03-03", At: time.Date(2026, 3, 3, 9, 0, 0, 0, time.UTC)}}
			if err := save(w.s.digestPath(), d, checkDigest); err != nil {
				t.Fatal(err)
			}

			replaceIn(t, w.s.digestPath(), tc.old, tc.new)
			before := mustRead(t, w.s.digestPath())

			w.clock = time.Date(2026, 3, 4, 9, 30, 0, 0, time.UTC)
			w.s.recover()
			w.s.digestStep(context.Background())

			if !bytes.Equal(before, mustRead(t, w.s.digestPath())) || len(w.bot.sent) != 0 {
				t.Fatal("the digest went or its state moved")
			}

			w.s.tellFaults(context.Background())

			if len(w.bot.sent) != 1 || !strings.Contains(w.bot.sent[0].HTML, "digest.json") {
				t.Fatalf("the owner was not told: %v", w.bot.sent)
			}
		})
	}
}

// A file that holds no digest and no attempt is not one the hub writes.
func TestADigestFileWithNeitherDoesNotRead(t *testing.T) {
	if err := checkDigest(Digest{Keys: []string{}, Waiting: map[string][]string{}}); err == nil {
		t.Fatal("took an empty digest")
	}

	if err := checkDigest(Digest{Msg: 5, Keys: []string{}, Waiting: map[string][]string{},
		Attempt: &Attempt{Day: "2026-03-03", At: time.Date(2026, 3, 3, 9, 0, 0, 0, time.UTC)}}); err == nil {
		t.Fatal("took a message of no digest")
	}
}

// A value the hub does not know is read past in one loop: its cost grows with its bytes, not with its depth times them.
func TestADeepUnknownValueCostsAsItsBytes(t *testing.T) {
	w := newWorld(t)
	line := w.ask(w.acme, "A-1", "look", "blue").Line()

	perByte := func(depth int) float64 {
		k := strings.Repeat("x", 1800)
		b := append([]byte("{"+strings.Repeat(fmt.Sprintf("%q:{", k), depth)+`"end":null`+strings.Repeat("}", depth)+","), line[1:]...)

		runtime.GC()

		var before, after runtime.MemStats

		runtime.ReadMemStats(&before)

		if _, err := decodeEvent(b); err != nil {
			t.Fatal(err)
		}

		runtime.ReadMemStats(&after)

		return float64(after.TotalAlloc-before.TotalAlloc) / float64(len(b))
	}

	shallow, deep := perByte(32), perByte(512)
	if deep > 3*shallow {
		t.Fatalf("a byte at depth 512 costs %.1f, at depth 32 %.1f", deep, shallow)
	}
}
