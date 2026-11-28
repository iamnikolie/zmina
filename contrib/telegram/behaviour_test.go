package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/plugin"
)

func TestADecideGoesAsItsOwnMessageWithItsAnswers(t *testing.T) {
	w := newWorld(t)
	w.tell(w.acme, w.ask(w.acme, "A-1", "decide", "blue", "blue", "red"))
	w.pass()

	if len(w.bot.sent) != 1 {
		t.Fatalf("sent %d", len(w.bot.sent))
	}

	m := w.bot.sent[0]
	for _, want := range []string{"Решить · acme · A-1 · dev", "Pick a region", "Рекомендация: <b>blue</b>", "1. blue", "2. red", "ответом на это сообщение"} {
		if !strings.Contains(m.HTML, want) {
			t.Fatalf("no %q in\n%s", want, m.HTML)
		}
	}

	if got := buttons(m); !slices.Equal(got, []string{"Да: blue", "1. blue", "2. red"}) {
		t.Fatalf("buttons %v", got)
	}

	if len(w.spool(w.acme)) != 0 {
		t.Fatal("the spool keeps it")
	}
}

func TestALookGoesOnlyToTheDigest(t *testing.T) {
	w := newWorld(t)
	w.tell(w.acme, w.ask(w.acme, "A-2", "look", "yes"))
	w.pass()

	if len(w.bot.sent) != 0 {
		t.Fatal("a look was sent")
	}

	if _, ok := w.card(w.acme, "A-2"); !ok {
		t.Fatal("no card")
	}

	// Made a decide: told at once.
	w.tell(w.acme, w.ask(w.acme, "A-2", "decide", "yes"))
	w.pass()

	if len(w.bot.sent) != 1 || !strings.Contains(w.bot.sent[0].HTML, "Решить") {
		t.Fatalf("sent %v", w.bot.sent)
	}
}

func TestEverythingButALookGoesAtOnce(t *testing.T) {
	w := newWorld(t)
	b := w.builder(w.acme)

	w.tell(w.acme, b.Item(plugin.Ask, plugin.Item{ID: "A-3", Title: "An ask of an older zmina", Rec: "ok", Opened: w.clock}))
	w.tell(w.acme, b.Item(plugin.Reminder, plugin.Item{ID: "A-4", Title: "Call the bank", Check: true, Reminder: true, Opened: w.clock}))
	w.tell(w.acme, b.Item(plugin.Blocking, plugin.Item{ID: "T-5", Title: "A task waits", Blocking: true, Opened: w.clock}))
	w.tell(w.acme, b.Dialog(plugin.DialogFacts{Role: "dev", ID: "abcd", Nonce: "n1", Question: "Do you want to proceed?", Prompt: "permission",
		Tool: "Bash", Subject: "make test", SubjectChecked: true, Options: []plugin.Option{{N: 1, Text: "Yes"}, {N: 2, Text: "No"}}}))
	w.pass()

	if len(w.bot.sent) != 4 {
		t.Fatalf("sent %d", len(w.bot.sent))
	}

	if got := buttons(w.bot.sent[3]); !slices.Equal(got, []string{"1. Yes", "2. No"}) {
		t.Fatalf("dialog buttons %v", got)
	}

	// A look that comes to hold a role up goes then.
	w.tell(w.acme, w.ask(w.acme, "A-6", "look", "x"))
	w.pass()

	ev := w.ask(w.acme, "A-6", "look", "x")
	ev.Event = plugin.Blocking
	w.tell(w.acme, ev)
	w.pass()

	if len(w.bot.sent) != 5 || !strings.Contains(w.bot.sent[4].HTML, "Держит роль") {
		t.Fatalf("sent %d", len(w.bot.sent))
	}
}

func TestDecidesPastTheDaysCapWaitFirstInTheDigest(t *testing.T) {
	w := newWorld(t)

	for i := 1; i <= 4; i++ {
		w.tell(w.acme, w.ask(w.acme, fmt.Sprintf("A-%d", i), "decide", "yes"))
	}

	w.pass()

	if len(w.bot.sent) != 3 {
		t.Fatalf("sent %d, want the cap 3", len(w.bot.sent))
	}

	// A look older than all of them is behind the held decide in the digest.
	w.run.todo[w.acme.Crew] = todoJSON(
		item{"A-9", "look item", false, time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)},
		item{"A-1", "d1", true, w.clock}, item{"A-2", "d2", true, w.clock}, item{"A-3", "d3", true, w.clock}, item{"A-4", "d4", true, w.clock})
	w.run.todo[w.site.Crew] = todoJSON()
	w.clock = time.Date(2026, 3, 2, 9, 1, 0, 0, time.UTC)
	w.s.digestStep(context.Background())

	d := w.bot.sent[len(w.bot.sent)-1].HTML
	if !strings.Contains(d, "1. acme·A-4") || !strings.Contains(d, "2. acme·A-9") || strings.Contains(d, "A-1 ") {
		t.Fatalf("digest:\n%s", d)
	}

	// The next day the cap starts again.
	w.clock = w.clock.Add(24 * time.Hour)
	w.tell(w.acme, w.ask(w.acme, "A-10", "decide", "yes"))
	n := len(w.bot.sent)
	w.pass()

	if len(w.bot.sent) != n+1 {
		t.Fatal("not sent the next day")
	}
}

func TestAnUnansweredDecideToldAgainIsShownAgain(t *testing.T) {
	w := newWorld(t)
	w.tell(w.acme, w.ask(w.acme, "A-1", "decide", "blue"))
	w.pass()

	ev := w.ask(w.acme, "A-1", "decide", "blue")
	ev.Repeat = 1
	w.tell(w.acme, ev)
	w.pass()

	if len(w.bot.sent) != 2 || !strings.Contains(w.bot.sent[1].HTML, "2-й раз") {
		t.Fatalf("sent %d", len(w.bot.sent))
	}

	// zmina's at-least-once: the same line again sends nothing.
	w.tell(w.acme, ev)
	w.pass()

	if len(w.bot.sent) != 2 {
		t.Fatal("a repeat told twice went twice")
	}

	// The first message's buttons still press: the content is the same.
	w.press(w.acme, "A-1", 101, "y")

	if len(w.run.answered()) != 1 {
		t.Fatal("the first message's yes did not run")
	}
}

func TestAClosedEventReplayedSendsNothing(t *testing.T) {
	w := newWorld(t)
	ev := w.ask(w.acme, "A-1", "decide", "blue")
	w.tell(w.acme, ev)
	w.pass()
	w.tell(w.acme, w.answeredEv(w.acme, "A-1", plugin.HowAnswered, "owner", "blue"))
	w.pass()

	if len(w.bot.edits) != 1 || !strings.Contains(w.bot.edits[101].HTML, "Отвечено тобой: blue") || len(w.bot.edits[101].Rows) != 0 {
		t.Fatalf("edits %v", w.bot.edits)
	}

	// Replayed, however long after: nothing.
	w.clock = w.clock.Add(3650 * 24 * time.Hour)
	w.tell(w.acme, ev)
	w.tell(w.acme, w.answeredEv(w.acme, "A-1", plugin.HowAnswered, "owner", "blue"))
	w.pass()

	if len(w.bot.sent) != 1 || len(w.bot.edits) != 1 {
		t.Fatalf("sent %d edits %d", len(w.bot.sent), len(w.bot.edits))
	}

	if c, _ := w.card(w.acme, "A-1"); c.Closed == nil {
		t.Fatal("reopened")
	}

	// A waiting task that waits again is opened later: that one is new.
	b := w.builder(w.acme)
	w.tell(w.acme, b.Item(plugin.Ask, plugin.Item{ID: "T-7", Title: "Waits", Opened: w.clock}))
	w.pass()
	w.tell(w.acme, w.answeredEv(w.acme, "T-7", plugin.HowAnswered, "owner", "go"))
	w.pass()
	w.tell(w.acme, b.Item(plugin.Ask, plugin.Item{ID: "T-7", Title: "Waits", Opened: w.clock.Add(time.Hour)}))
	w.pass()

	if len(w.bot.sent) != 3 {
		t.Fatalf("sent %d", len(w.bot.sent))
	}
}

func TestAYesIsOnlyToTheRecommendationShown(t *testing.T) {
	w := newWorld(t)
	w.s.cap = 10

	// The form of a zmina from before sums: its yes is unbound. No button, and the card is still of use.
	old := w.ask(w.acme, "A-1", "decide", "blue")
	old.Answer.Yes = []string{"zmina", "--crew", w.acme.Crew, "todo", "yes", "--by", "telegram", "--", "A-1"}
	w.tell(w.acme, old)

	// A sum of another recommendation: no button either.
	other := w.ask(w.acme, "A-2", "decide", "blue")
	other.Answer.Yes = []string{"zmina", "--crew", w.acme.Crew, "todo", "yes", "--by", "telegram", "--rec-sum", asks.RecSum("red"), "--", "A-2"}
	w.tell(w.acme, other)

	// Another crew file in the argv: no button.
	elsewhere := w.ask(w.acme, "A-3", "decide", "blue")
	elsewhere.Answer.Yes[2] = "/elsewhere/crew.yaml"
	w.tell(w.acme, elsewhere)
	w.pass()

	for i, m := range w.bot.sent {
		if contains(buttons(m), "Да") {
			t.Fatalf("message %d offers a yes: %v", i, buttons(m))
		}
	}

	if c, _ := w.card(w.acme, "A-1"); c.Event.Answer == nil || c.Event.Answer.Yes != nil || c.Event.Answer.Text == nil {
		t.Fatalf("card %+v", c.Event.Answer)
	}

	// A press of y on it finds no answer, and runs nothing.
	w.press(w.acme, "A-1", 101, "y")

	if len(w.run.answered()) != 0 || !contains(w.bot.answers, "Нет такого ответа") {
		t.Fatalf("ran %v, said %v", w.run.answered(), w.bot.answers)
	}

	// A recommendation edited after its card went: the old buttons no longer press, the new card does.
	w.tell(w.acme, w.ask(w.acme, "A-4", "decide", "blue"))
	w.pass()

	first := w.bot.next
	c, _ := w.card(w.acme, "A-4")
	stale := pressData(key(w.acme.Label, "A-4"), rev(c.Event), "y")

	w.tell(w.acme, w.ask(w.acme, "A-4", "decide", "red"))
	w.pass()

	// An update id past the press above: one below the journal's offset is a replay, passed over.
	w.update(Update{ID: w.clock.Unix(), Press: &Press{ID: "p", From: User{ID: owner}, Msg: &TgMsg{ID: first, Chat: Chat{ID: owner, Type: "private"}}, Data: stale}})

	if len(w.run.answered()) != 0 || !contains(w.bot.answers, "изменился") {
		t.Fatalf("a stale yes ran: %v %v", w.run.answered(), w.bot.answers)
	}

	w.press(w.acme, "A-4", w.bot.next, "y")

	got := w.run.answered()
	if len(got) != 1 || !slices.Contains(got[0], asks.RecSum("red")) {
		t.Fatalf("ran %v", got)
	}

	// And checkArgv, which the remote side runs too, refuses an unbound yes outright.
	if err := checkArgv(old.Answer.Yes, w.acme.Crew, "telegram"); err == nil {
		t.Fatal("checkArgv took an unbound yes")
	}
}

func TestAPressRunsTheAnswerAndClosesTheCard(t *testing.T) {
	w := newWorld(t)
	w.tell(w.acme, w.ask(w.acme, "A-1", "decide", "blue", "blue", "red"))
	w.pass()
	w.press(w.acme, "A-1", 101, "2")

	got := w.run.answered()
	want := []string{"zmina", "--crew", w.acme.Crew, "todo", "answer", "--by", "telegram", "--", "A-1", "red"}

	if len(got) != 1 || !slices.Equal(got[0], want) {
		t.Fatalf("ran %v", got)
	}

	if !contains(w.bot.answers, "Принято") || !strings.Contains(w.bot.edits[101].HTML, "Отвечено тобой: red") {
		t.Fatalf("answers %v edits %v", w.bot.answers, w.bot.edits)
	}

	// A second press: closed.
	w.press(w.acme, "A-1", 101, "1")

	if len(w.run.answered()) != 1 || !contains(w.bot.answers, "Уже закрыто") {
		t.Fatal("pressed twice")
	}
}

func TestAPressZminaRefusesLeavesTheCardOpen(t *testing.T) {
	w := newWorld(t)
	w.run.code, w.run.said = 1, "A-1: the recommendation changed since it was shown"
	w.tell(w.acme, w.ask(w.acme, "A-1", "decide", "blue"))
	w.pass()
	w.press(w.acme, "A-1", 101, "y")

	if c, _ := w.card(w.acme, "A-1"); c.Closed != nil {
		t.Fatal("closed")
	}

	if !contains(w.bot.answers, "Не принято: A-1: the recommendation changed") {
		t.Fatalf("answers %v", w.bot.answers)
	}
}

func TestOnlyTheOwnerInHisPrivateChatIsHeard(t *testing.T) {
	w := newWorld(t)
	w.tell(w.acme, w.ask(w.acme, "A-1", "decide", "blue"))
	w.pass()

	c, _ := w.card(w.acme, "A-1")
	data := pressData(key(w.acme.Label, "A-1"), rev(c.Event), "y")

	for i, p := range []*Press{
		{ID: "a", From: User{ID: 1}, Msg: &TgMsg{ID: 101, Chat: Chat{ID: owner, Type: "private"}}, Data: data},
		{ID: "b", From: User{ID: owner}, Msg: &TgMsg{ID: 101, Chat: Chat{ID: -5, Type: "group"}}, Data: data},
		{ID: "c", From: User{ID: owner}, Data: data},
	} {
		w.update(Update{ID: int64(10 + i), Press: p})
	}

	w.update(Update{ID: 20, Msg: &TgMsg{ID: 9, From: &User{ID: 1}, Chat: Chat{ID: 1, Type: "private"}, Text: "/todo"}})

	if len(w.run.answered()) != 0 || len(w.bot.answers) != 0 || len(w.bot.sent) != 1 {
		t.Fatalf("heard: %v %v %d", w.run.answered(), w.bot.answers, len(w.bot.sent))
	}

	// A press of a message that is not the card's.
	w.press(w.acme, "A-1", 555, "y")

	if len(w.run.answered()) != 0 || !contains(w.bot.answers, "устарела") {
		t.Fatal("a press from another message ran")
	}
}

func TestTheOwnersWordsAnswerTheCardHeRepliedTo(t *testing.T) {
	w := newWorld(t)
	w.tell(w.acme, w.ask(w.acme, "A-1", "decide", "blue"))
	w.pass()
	w.update(Update{ID: 30, Msg: &TgMsg{ID: 9, From: &User{ID: owner}, Chat: Chat{ID: owner, Type: "private"}, Text: "--green, not blue",
		ReplyTo: &TgMsg{ID: 101}}})

	got := w.run.answered()
	want := []string{"zmina", "--crew", w.acme.Crew, "todo", "answer", "--by", "telegram", "--", "A-1", "--green, not blue"}

	if len(got) != 1 || !slices.Equal(got[0], want) {
		t.Fatalf("ran %v", got)
	}

	if !strings.Contains(w.bot.sent[1].HTML, "Принято: acme · A-1") {
		t.Fatalf("reply %s", w.bot.sent[1].HTML)
	}
}

func TestALapsedLookClosesItsCard(t *testing.T) {
	w := newWorld(t)
	w.tell(w.acme, w.ask(w.acme, "A-2", "look", "yes"))
	w.pass()

	// zmina lapses it (and commits the dispatcher's note before it clears its debt: cmd/todo_shown_test.go on main);
	// the hub hears the close and closes the card, with no message to edit.
	w.tell(w.acme, w.answeredEv(w.acme, "A-2", plugin.HowAnswered, "", "lapsed after 7d unanswered: the recommendation is taken"))
	w.pass()

	c, _ := w.card(w.acme, "A-2")
	if c.Closed == nil || !c.Closed.Edited || len(w.bot.sent) != 0 || len(w.bot.edits) != 0 {
		t.Fatalf("%+v", c.Closed)
	}
}

func TestACrewPushCardShowsTheDiffWholeAndAYesOnlyToIt(t *testing.T) {
	w := newWorld(t)
	sum := strings.Repeat("ab", 32)
	diff := "--- box\n+++ laptop\n-roles: {}\n+roles: {dev: {}}"

	b := plugin.Builder{Crew: w.acme.Crew, Plugin: "telegram"}
	ev := b.Item(plugin.Ask, plugin.Item{ID: "A-8", Title: "crew push acme to box", Text: "crew push acme to box", Opened: w.clock,
		Action: asks.ActionCrewPush, ActionSum: sum, Diff: diff, ActionOK: true})
	w.tell(w.acme, ev)

	// The same ask to a plugin not allowed it, or a diff that does not fit: no diff, no yes.
	ev2 := b.Item(plugin.Ask, plugin.Item{ID: "A-9", Title: "crew push acme to box", Opened: w.clock, Action: asks.ActionCrewPush,
		ActionSum: sum, Diff: diff})
	w.tell(w.acme, ev2)
	w.pass()

	if len(w.bot.sent) != 2 {
		t.Fatalf("sent %d", len(w.bot.sent))
	}

	m := w.bot.sent[0]
	if !strings.Contains(m.HTML, "<pre>--- box\n+++ laptop\n-roles: {}\n+roles: {dev: {}}</pre>") || !strings.Contains(m.HTML, "Push экипажа") {
		t.Fatalf("card\n%s", m.HTML)
	}

	if got := buttons(m); !slices.Equal(got, []string{"Да: push"}) {
		t.Fatalf("buttons %v", got)
	}

	if m2 := w.bot.sent[1]; len(m2.Rows) != 0 || strings.Contains(m2.HTML, "<pre>") || !strings.Contains(m2.HTML, "в терминале") {
		t.Fatalf("terminal card\n%s %v", m2.HTML, m2.Rows)
	}

	w.press(w.acme, "A-8", 101, "y")

	want := []string{"zmina", "--crew", w.acme.Crew, "todo", "yes", "--by", "telegram", "--action-sum", sum, "--", "A-8"}
	if got := w.run.answered(); len(got) != 1 || !slices.Equal(got[0], want) {
		t.Fatalf("ran %v", got)
	}

	// A yes whose sum is not the event's is not offered.
	bad := ev
	bad.ID = "A-10"
	bad.Answer = &plugin.Answer{Yes: []string{"zmina", "--crew", w.acme.Crew, "todo", "yes", "--by", "telegram", "--action-sum", strings.Repeat("cd", 32), "--", "A-10"}}

	if got, dropped := w.s.argvs(w.acme).bind(bad); got.Answer != nil || len(dropped) != 1 {
		t.Fatalf("bound %+v", got.Answer)
	}
}

func TestACardWhoseDiffDoesNotFitOffersNothing(t *testing.T) {
	w := newWorld(t)
	sum := strings.Repeat("ab", 32)
	ev := plugin.Builder{Crew: w.acme.Crew, Plugin: "telegram"}.Item(plugin.Ask, plugin.Item{ID: "A-8", Opened: w.clock,
		Action: asks.ActionCrewPush, ActionSum: sum, Diff: "x", ActionOK: true})
	ev.Diff = strings.Repeat("𝔁", 2100) // 4200 UTF-16 units: no message holds it whole

	c := Card{Crew: w.acme.Label, Event: ev}
	m := cardMessage(c, "acme", false)

	if len(m.Rows) != 0 || strings.Contains(m.HTML, "𝔁") {
		t.Fatalf("offered %v", m.Rows)
	}
}

func TestASendThatMayHaveGoneIsNotSentAgain(t *testing.T) {
	w := newWorld(t)
	w.bot.fail = []error{&CallError{Kind: uncertain, Say: "timeout"}}
	w.tell(w.acme, w.ask(w.acme, "A-1", "decide", "blue"))
	w.pass()
	w.pass()

	c, _ := w.card(w.acme, "A-1")
	if !c.Uncertain || len(w.bot.sent) != 0 || len(w.spool(w.acme)) != 0 {
		t.Fatalf("uncertain %v sent %d", c.Uncertain, len(w.bot.sent))
	}

	// The digest shows it, marked, though it is fresh.
	w.run.todo[w.acme.Crew] = todoJSON(item{"A-1", "Pick a region", true, w.clock})
	w.run.todo[w.site.Crew] = todoJSON()
	w.clock = time.Date(2026, 3, 2, 9, 1, 0, 0, time.UTC)
	w.s.digestStep(context.Background())

	if d := w.bot.sent[0].HTML; !strings.Contains(d, "acme·A-1") || !strings.Contains(d, "могло не дойти") {
		t.Fatalf("digest\n%s", d)
	}
}

func TestASendThatDidNotGoIsTriedAgain(t *testing.T) {
	w := newWorld(t)
	w.bot.fail = []error{&CallError{Kind: notSent, Say: "dial"}}
	w.tell(w.acme, w.ask(w.acme, "A-1", "decide", "blue"))
	w.pass()

	if _, ok := w.card(w.acme, "A-1"); ok || len(w.spool(w.acme)) != 1 {
		t.Fatal("the card was kept or the event lost")
	}

	w.pass() // held a minute

	if len(w.bot.sent) != 0 {
		t.Fatal("not held")
	}

	w.clock = w.clock.Add(2 * time.Minute)
	w.pass()

	if len(w.bot.sent) != 1 || len(w.spool(w.acme)) != 0 {
		t.Fatalf("sent %d", len(w.bot.sent))
	}
}

func TestACrewOnAnotherMachineIsServedOverSSH(t *testing.T) {
	w := newWorld(t)
	w.tell(w.site, w.ask(w.site, "A-1", "decide", "blue"))
	w.pass()

	if len(w.bot.sent) != 1 || !strings.Contains(w.bot.sent[0].HTML, "site · A-1") {
		t.Fatalf("sent %v", w.bot.sent)
	}

	// Its spool there is empty once kept here.
	if names, _ := spoolList(spoolDir(w.site.Crew, "telegram")); len(names) != 0 {
		t.Fatalf("left there: %v", names)
	}

	w.press(w.site, "A-1", 101, "y")

	got := w.run.answered()
	if len(got) != 1 || got[0][2] != w.site.Crew || !slices.Contains(got[0], asks.RecSum("blue")) {
		t.Fatalf("ran %v", got)
	}

	// Over ssh: the hub's argv carries the op, the remote side runs the answer.
	var sawSSH bool

	for _, a := range w.run.argvs {
		if a[0] == "ssh" && slices.Contains(a, "answer") {
			sawSSH = true
		}
	}

	if !sawSSH {
		t.Fatal("the answer did not go over ssh")
	}
}

func TestTheDigestSaysWhatChangedSinceYesterday(t *testing.T) {
	w := newWorld(t)
	day1 := time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)
	old := day1.Add(-96 * time.Hour)

	w.tell(w.acme, w.ask(w.acme, "A-1", "look", "yes"))
	w.pass()

	w.run.todo[w.acme.Crew] = todoJSON(item{"A-1", "Rotate the key", false, old}, item{"A-2", "Read the report", false, old})
	w.run.todo[w.site.Crew] = todoJSON(item{"A-7", "Box open to the world?", false, old})
	w.clock = day1
	w.s.digestStep(context.Background())

	d := w.bot.sent[0]
	if !strings.Contains(d.HTML, "Сводка · 2 мар</b> · ждёт 3") || !strings.Contains(d.HTML, "acme·A-1  Rotate the key, 4 дн") {
		t.Fatalf("first digest\n%s", d.HTML)
	}

	if got := buttons(d); !slices.Equal(got, []string{"1·Да"}) || !strings.Contains(d.HTML, "Рекомендация: <b>yes</b>") {
		t.Fatalf("buttons %v\n%s", got, d.HTML)
	}

	// Once a day.
	w.clock = day1.Add(time.Hour)
	w.s.digestStep(context.Background())

	if len(w.bot.sent) != 1 {
		t.Fatal("twice a day")
	}

	// Next day: A-2 closed, A-3 new, site does not answer (its A-7 is not counted closed).
	w.run.todo[w.acme.Crew] = todoJSON(item{"A-1", "Rotate the key", false, old}, item{"A-3", "New one", false, day1})
	w.run.todo[w.site.Crew] = `{"items":[],"complete":false,"problems":["asks/A-8.json does not read"]}`
	w.clock = day1.Add(24 * time.Hour)
	w.s.digestStep(context.Background())

	d = w.bot.sent[1]
	if !strings.Contains(d.HTML, "новое 1 · закрыто 1 · ждёт 3 (было 3)") || !strings.Contains(d.HTML, "Нет ответа: site") {
		t.Fatalf("second digest\n%s", d.HTML)
	}

	// A press of the digest's button runs the card's yes.
	c, _ := w.card(w.acme, "A-1")
	w.update(Update{ID: 70, Press: &Press{ID: "p", From: User{ID: owner}, Msg: &TgMsg{ID: w.bot.next, Chat: Chat{ID: owner, Type: "private"}},
		Data: pressData(key(w.acme.Label, "A-1"), rev(c.Event), "y")}})

	if got := w.run.answered(); len(got) != 1 || got[0][4] != "yes" {
		t.Fatalf("ran %v", got)
	}

	// Nothing waits and nothing changed: no digest.
	w.run.todo[w.acme.Crew] = todoJSON()
	w.run.todo[w.site.Crew] = todoJSON()
	w.clock = day1.Add(48 * time.Hour)
	w.s.digestStep(context.Background())
	n := len(w.bot.sent)
	w.clock = day1.Add(72 * time.Hour)
	w.s.digestStep(context.Background())

	if len(w.bot.sent) != n {
		t.Fatalf("an empty digest went:\n%s", w.bot.sent[n].HTML)
	}
}

func TestTodoListsEverythingThatWaits(t *testing.T) {
	w := newWorld(t)
	w.run.todo[w.acme.Crew] = todoJSON(item{"A-1", "Rotate the key", true, w.clock})
	w.run.todo[w.site.Crew] = todoJSON(item{"A-7", "Box open?", false, w.clock})
	w.update(Update{ID: 1, Msg: &TgMsg{ID: 9, From: &User{ID: owner}, Chat: Chat{ID: owner, Type: "private"}, Text: "/todo"}})

	if len(w.bot.sent) != 1 || !strings.Contains(w.bot.sent[0].HTML, "acme·A-1  Rotate the key") || !strings.Contains(w.bot.sent[0].HTML, "site·A-7") {
		t.Fatalf("sent %v", w.bot.sent)
	}
}

type item struct {
	id, title string
	decide    bool
	created   time.Time
}

func todoJSON(items ...item) string {
	var parts []string

	for _, it := range items {
		parts = append(parts, fmt.Sprintf(`{"id":%q,"kind":"decision","text":%q,"title":%q,"decide":%v,"rec":"yes","created":%q}`,
			it.id, it.title, it.title, it.decide, it.created.Format(time.RFC3339)))
	}

	return `{"items":[` + strings.Join(parts, ",") + `],"later":[],"complete":true}`
}

// Two options that differ only past where a button is cut: the digest shows each whole, numbered, and its button is the
// number; the card's buttons say only the number when the words are longer than a button holds.
func TestTheDigestOffersNoOptionWhoseWordsItDoesNotShow(t *testing.T) {
	w := newWorld(t)
	opts := []string{"Proceed with the proposed change and retain the backup", "Proceed with the proposed change and erase the backup"}
	ev := w.ask(w.acme, "A-1", "look", "", opts...)
	w.tell(w.acme, ev)
	w.pass()

	data, _ := json.Marshal(map[string]any{"items": []TodoItem{{ID: "A-1", Kind: "decision", Title: ev.Title, Text: ev.Text, Options: opts, Created: w.clock}},
		"complete": true})
	w.run.todo[w.acme.Crew] = string(data)
	w.run.todo[w.site.Crew] = todoJSON()
	w.clock = w.clock.Add(2 * time.Hour)
	w.s.digestStep(context.Background())

	m := w.bot.sent[0]
	for _, want := range []string{"1.1 " + opts[0], "1.2 " + opts[1]} {
		if !strings.Contains(m.HTML, want) {
			t.Fatalf("no %q in\n%s", want, m.HTML)
		}
	}

	if got := buttons(m); !slices.Equal(got, []string{"1.1", "1.2"}) {
		t.Fatalf("buttons %v", got)
	}

	w.press(w.acme, "A-1", w.bot.next, "2")

	if got := w.run.answered(); len(got) != 1 || got[0][len(got[0])-1] != opts[1] {
		t.Fatalf("ran %v", got)
	}

	// The card: whole words above, a button that says only which.
	c := Card{Crew: w.acme.Label, Event: w.ask(w.acme, "A-2", "decide", "", opts...)}
	if got := buttons(cardMessage(c, "acme", false)); !slices.Equal(got, []string{"Вариант 1", "Вариант 2"}) {
		t.Fatalf("card buttons %v", got)
	}

	for _, b := range buttons(cardMessage(c, "acme", false)) {
		if strings.Contains(b, "…") {
			t.Fatalf("a cut button %q", b)
		}
	}
}

func TestOptionsTooLongForTheDigestGetNoButton(t *testing.T) {
	w := newWorld(t)
	opts := []string{strings.Repeat("a", 2500) + " keep", strings.Repeat("a", 2500) + " drop"}
	w.tell(w.acme, w.ask(w.acme, "A-1", "look", "", opts...))
	w.pass()

	data, _ := json.Marshal(map[string]any{"items": []TodoItem{{ID: "A-1", Kind: "decision", Title: "Pick", Options: opts, Created: w.clock}}, "complete": true})
	w.run.todo[w.acme.Crew] = string(data)
	w.run.todo[w.site.Crew] = todoJSON()
	w.clock = w.clock.Add(2 * time.Hour)
	w.s.digestStep(context.Background())

	m := w.bot.sent[0]
	if len(m.Rows) != 0 || strings.Contains(m.HTML, "aaaa") || !strings.Contains(m.HTML, "acme·A-1") {
		t.Fatalf("buttons %v\n%s", buttons(m), m.HTML)
	}
}

// A dialog is on no list: one whose card may not have arrived is shown from its card, in the digest and in /todo, until
// zmina closes it.
func TestAnUncertainDialogStaysInSightUntilClosed(t *testing.T) {
	w := newWorld(t)
	ev := w.builder(w.acme).Dialog(plugin.DialogFacts{Role: "dev", ID: "abcdef", Nonce: "n1", Prompt: "question", Question: "Which region?",
		Options: []plugin.Option{{N: 1, Text: "blue"}, {N: 2, Text: "red"}}})
	w.bot.fail = []error{&CallError{Kind: uncertain, Say: "timeout"}}
	w.tell(w.acme, ev)
	w.pass()

	if c, have := w.card(w.acme, ev.ID); !have || !c.Uncertain || len(w.spool(w.acme)) != 0 {
		t.Fatalf("card %v %+v", have, c)
	}

	w.run.todo[w.acme.Crew] = todoJSON()
	w.run.todo[w.site.Crew] = todoJSON()
	w.clock = w.clock.Add(2 * time.Hour)
	w.s.digestStep(context.Background())

	if len(w.bot.sent) != 1 {
		t.Fatalf("sent %d", len(w.bot.sent))
	}

	d := w.bot.sent[0]
	for _, want := range []string{"acme·dev  Which region?", "могло не дойти", "1.1 blue", "1.2 red"} {
		if !strings.Contains(d.HTML, want) {
			t.Fatalf("no %q in\n%s", want, d.HTML)
		}
	}

	if got := buttons(d); !slices.Equal(got, []string{"1.1", "1.2"}) {
		t.Fatalf("buttons %v", got)
	}

	if l := strings.Join(w.s.todoList(context.Background()), "\n"); !strings.Contains(l, "acme·dev  Which region?") || strings.Contains(l, "Ничего не ждёт") {
		t.Fatalf("/todo %s", l)
	}

	// Its digest button chooses on the role's screen, as the card's would.
	w.press(w.acme, ev.ID, w.bot.next, "2")

	if got := w.run.answered(); len(got) != 1 || !slices.Contains(got[0], "choose") || !slices.Contains(got[0], "2") {
		t.Fatalf("ran %v", got)
	}
}

func TestAnUncertainDialogLeavesSightOnlyWhenZminaClosesIt(t *testing.T) {
	w := newWorld(t)
	ev := w.builder(w.acme).Dialog(plugin.DialogFacts{Role: "dev", ID: "abcdef", Nonce: "n1", Prompt: "turn", Question: "Ship it?"})
	w.bot.fail = []error{&CallError{Kind: uncertain, Say: "timeout"}}
	w.tell(w.acme, ev)
	w.pass()

	w.run.todo[w.acme.Crew] = todoJSON()
	w.run.todo[w.site.Crew] = todoJSON()

	// Not on the list says nothing of it.
	if l := strings.Join(w.s.todoList(context.Background()), "\n"); !strings.Contains(l, "Ship it?") || !strings.Contains(l, "в терминале") {
		t.Fatalf("/todo %s", l)
	}

	w.tell(w.acme, w.builder(w.acme).Answered(plugin.Closure{ID: ev.ID, For: plugin.Dialog, How: plugin.HowGone, At: w.clock}))
	w.pass()

	if l := strings.Join(w.s.todoList(context.Background()), "\n"); l != "Ничего не ждёт." {
		t.Fatalf("/todo %s", l)
	}
}

// A digest that did not go is not recorded: the next still compares with the last the owner saw, and it is tried again.
func TestAFailedDigestLeavesTheLastDeliveredAsItWas(t *testing.T) {
	w := newWorld(t)
	w.run.todo[w.acme.Crew] = todoJSON(item{"A-1", "Old question", false, w.clock})
	w.run.todo[w.site.Crew] = todoJSON()
	w.clock = w.clock.Add(2 * time.Hour)
	w.s.digestStep(context.Background())

	before := mustRead(t, w.s.digestPath())
	w.run.todo[w.acme.Crew] = todoJSON(item{"A-2", "New question", false, w.clock})
	w.clock = w.clock.Add(24 * time.Hour)

	for range 5 {
		w.bot.fail = append(w.bot.fail, &CallError{Kind: notSent, Say: "offline"})
	}

	for range 5 {
		w.s.digestStep(context.Background())
		w.clock = w.clock.Add(30 * time.Minute)
	}

	if !bytes.Equal(before, mustRead(t, w.s.digestPath())) {
		t.Fatalf("digest.json moved:\n%s", mustRead(t, w.s.digestPath()))
	}

	// Telegram is back: the day's digest goes, against the one the owner saw.
	w.s.digestStep(context.Background())

	if len(w.bot.sent) != 2 || !strings.Contains(w.bot.sent[1].HTML, "новое 1 · закрыто 1 · ждёт 1 (было 1)") {
		t.Fatalf("sent %d: %s", len(w.bot.sent), w.bot.sent[len(w.bot.sent)-1].HTML)
	}

	if d, _, _ := w.s.readDigest(); d.Day != "2026-03-03" || d.Msg != w.bot.next {
		t.Fatalf("digest.json %+v", d)
	}
}

func TestADigestThatMayHaveGoneIsNotRecordedNorSentAgainThatDay(t *testing.T) {
	w := newWorld(t)
	w.run.todo[w.acme.Crew] = todoJSON(item{"A-1", "A question", false, w.clock})
	w.run.todo[w.site.Crew] = todoJSON()
	w.tell(w.acme, w.ask(w.acme, "A-1", "look", "yes"))
	w.pass()

	w.bot.fail = []error{&CallError{Kind: uncertain, Say: "timeout"}}
	w.clock = w.clock.Add(2 * time.Hour)
	w.s.digestStep(context.Background())

	// Not recorded as delivered; only its attempt is, so it is not sent again that day. The owner is not told yet: the
	// attempt says so until the message that tells him goes.
	if d, had, err := w.s.readDigest(); err != nil || had || d.Attempt == nil || d.Attempt.Day != "2026-03-02" || d.Attempt.Told {
		t.Fatalf("recorded: %+v %v %v", d, had, err)
	}

	w.clock = w.clock.Add(time.Hour)
	w.s.digestStep(context.Background())

	if len(w.bot.sent) != 0 {
		t.Fatal("sent again blindly")
	}

	w.s.tellFaults(context.Background())

	if len(w.bot.sent) != 1 || !strings.Contains(w.bot.sent[0].HTML, "могла не дойти") {
		t.Fatalf("not told: %v", w.bot.sent)
	}

	// Its buttons press nothing: it is not the digest on record.
	w.press(w.acme, "A-1", 101, "y")

	if len(w.run.answered()) != 0 || !contains(w.bot.answers, "устарела") {
		t.Fatalf("ran %v said %v", w.run.answered(), w.bot.answers)
	}

	w.clock = w.clock.Add(24 * time.Hour)
	w.s.digestStep(context.Background())

	if len(w.bot.sent) != 2 || !strings.Contains(w.bot.sent[1].HTML, "Сводка") {
		t.Fatalf("the next day's digest did not go: %d", len(w.bot.sent))
	}
}

// Words are to the question the message showed: a reply to a message of a question since asked in other words is refused,
// as its stale buttons are.
func TestAReplyToASupersededQuestionIsRefused(t *testing.T) {
	w := newWorld(t)
	first := w.ask(w.acme, "A-1", "decide", "blue")
	first.Title = "Choose region for staging"
	w.tell(w.acme, first)
	w.pass()

	oldMsg := w.bot.next
	next := first
	next.Title, next.Text = "Choose region for production", "This now changes production"
	w.tell(w.acme, next)
	w.pass()

	w.update(Update{ID: 10, Msg: &TgMsg{ID: 10, From: &User{ID: owner}, Chat: Chat{ID: owner, Type: "private"}, Text: "blue", ReplyTo: &TgMsg{ID: oldMsg}}})

	if got := w.run.answered(); len(got) != 0 {
		t.Fatalf("ran %v", got)
	}

	if m := w.bot.sent[len(w.bot.sent)-1].HTML; !strings.Contains(m, "изменился") {
		t.Fatalf("reply %s", m)
	}

	// The message of the question as it is now takes words.
	w.update(Update{ID: 11, Msg: &TgMsg{ID: 11, From: &User{ID: owner}, Chat: Chat{ID: owner, Type: "private"}, Text: "blue", ReplyTo: &TgMsg{ID: w.bot.next - 1}}})

	if got := w.run.answered(); len(got) != 1 || got[0][len(got[0])-1] != "blue" {
		t.Fatalf("ran %v", got)
	}
}

// A close told again after the item was opened anew is of the earlier wait: the new one stays open.
func TestAnOldClosureDoesNotCloseAReopenedWait(t *testing.T) {
	w := newWorld(t)
	w.tell(w.acme, w.builder(w.acme).Item(plugin.Ask, plugin.Item{ID: "T-7", Title: "First wait", Opened: w.clock}))
	w.pass()

	oldClose := w.answeredEv(w.acme, "T-7", plugin.HowAnswered, "owner", "go")
	w.tell(w.acme, oldClose)
	w.pass()

	w.clock = w.clock.Add(time.Hour)
	w.tell(w.acme, w.builder(w.acme).Item(plugin.Ask, plugin.Item{ID: "T-7", Title: "Second wait", Opened: w.clock}))
	w.pass()

	edits := len(w.bot.edits)

	// Told again (zmina's retry of the first close, or its line found again): a different line, the same close.
	oldClose.By = "role dev"
	w.tell(w.acme, oldClose)
	w.pass()

	c, _ := w.card(w.acme, "T-7")
	if c.Closed != nil || c.Event.Title != "Second wait" || len(w.bot.edits) != edits || len(w.spool(w.acme)) != 0 {
		t.Fatalf("closed %+v edits %d", c.Closed, len(w.bot.edits))
	}

	// Its own close closes it.
	w.tell(w.acme, w.answeredEv(w.acme, "T-7", plugin.HowAnswered, "owner", "again"))
	w.pass()

	if c, _ = w.card(w.acme, "T-7"); c.Closed == nil || c.Closed.Text != "again" {
		t.Fatalf("closed %+v", c.Closed)
	}
}

// failAck makes the acks of the hub's fetches fail, as a connection that drops after the files came; undo puts it back.
func failAck(w *world) (undo func()) {
	run := w.s.run
	w.s.run = func(ctx context.Context, argv []string, stdin []byte, env []string) ([]byte, int, error) {
		if slices.Contains(argv, "ack") {
			return []byte("connection closed"), 255, nil
		}

		return run(ctx, argv, stdin, env)
	}

	return func() { w.s.run = run }
}

// remoteSpool are the files a remote crew's spool holds there.
func remoteSpool(w *world) []string {
	w.t.Helper()

	names, err := spoolList(spoolDir(w.site.Crew, "telegram"))
	if err != nil {
		w.t.Fatal(err)
	}

	return names
}

// A file kept here that does not read is never written over by a fetch of the same name: its bytes stay for the pass to
// quarantine, the owner is told, nothing goes on its account, and the remote one stays there until the name is free.
func TestAFetchNeverGoesOverAFileKeptHere(t *testing.T) {
	w := newWorld(t)
	ev := w.ask(w.site, "A-1", "decide", "blue")
	w.tell(w.site, ev)

	names := remoteSpool(w)
	if len(names) != 1 {
		t.Fatal(names)
	}

	local := filepath.Join(w.s.inDir(w.site.Label), names[0])
	bad := bytes.Replace(ev.Line(), []byte(`"text":"Which region for the test box?"`), []byte(`"text":{}`), 1)

	if bytes.Equal(bad, ev.Line()) {
		t.Fatal("fixture")
	}

	if err := writeFile(local, bad); err != nil {
		t.Fatal(err)
	}

	w.pass()

	q, _ := filepath.Glob(filepath.Join(w.s.State, "quarantine", "*"))
	if len(w.bot.sent) != 0 || len(q) != 1 || !bytes.Equal(mustRead(t, q[0]), bad) {
		t.Fatalf("sent %d quarantine %v", len(w.bot.sent), q)
	}

	if got := remoteSpool(w); len(got) != 1 {
		t.Fatalf("removed there: %v", got)
	}

	w.s.tellFaults(context.Background())

	if len(w.bot.sent) != 2 || !strings.Contains(w.bot.sent[0].HTML, "под тем же именем другое") || !strings.Contains(w.bot.sent[1].HTML, "quarantine") {
		t.Fatalf("not told: %v", w.bot.sent)
	}

	// The name is free here now: the remote file, the line zmina told, comes and goes, once.
	w.pass()

	if len(w.bot.sent) != 3 || !strings.Contains(w.bot.sent[2].HTML, "site · A-1") || len(remoteSpool(w)) != 0 {
		t.Fatalf("sent %d, there %v", len(w.bot.sent), remoteSpool(w))
	}
}

// An ack that did not go leaves the remote file there, and a fetch brings it again: after the pass took it, it is acked,
// not taken a second time (a test event, which no card dedupes, would go twice).
func TestAFetchAfterAFailedAckTakesNothingTwice(t *testing.T) {
	w := newWorld(t)

	ev, _ := w.builder(w.site).Sample(plugin.Ask, w.clock)
	w.tell(w.site, ev)

	undo := failAck(w)
	if err := w.s.fetch(context.Background(), w.site); err == nil {
		t.Fatal("the ack did not fail")
	}

	undo()
	w.s.pass(context.Background())

	if len(w.bot.sent) != 1 || len(remoteSpool(w)) != 1 {
		t.Fatalf("sent %d, there %v", len(w.bot.sent), remoteSpool(w))
	}

	w.pass()
	w.pass()

	if len(w.bot.sent) != 1 {
		t.Fatalf("taken again: sent %d", len(w.bot.sent))
	}

	if len(remoteSpool(w)) != 0 {
		t.Fatalf("not acked: %v", remoteSpool(w))
	}

	// Once the remote spool no longer has it, nothing of it is kept here.
	if taken, _ := spoolList(w.s.takenDir(w.site.Label)); len(taken) != 0 {
		t.Fatalf("taken/ keeps %v", taken)
	}
}

// The same file fetched twice before the pass (its ack did not go) is the file kept: the same bytes, one send.
func TestAFileFetchedTwiceBeforeThePassGoesOnce(t *testing.T) {
	w := newWorld(t)
	w.tell(w.site, w.ask(w.site, "A-1", "decide", "blue"))

	undo := failAck(w)
	if err := w.s.fetch(context.Background(), w.site); err == nil {
		t.Fatal("the ack did not fail")
	}

	undo()
	w.pass()
	w.pass()

	if len(w.bot.sent) != 1 || len(remoteSpool(w)) != 0 || len(w.s.faults) != 0 {
		t.Fatalf("sent %d, there %v, faults %v", len(w.bot.sent), remoteSpool(w), w.s.faults)
	}
}

// A spool file's name carries the sum of its line: a file whose bytes are not that line is not the plugin's, here or
// fetched from a remote crew. It is quarantined as it is and never taken.
func TestASpoolFileThatIsNotItsNameIsQuarantined(t *testing.T) {
	for _, remote := range []bool{false, true} {
		t.Run(fmt.Sprintf("remote %v", remote), func(t *testing.T) {
			w := newWorld(t)

			cc := w.acme
			if remote {
				cc = w.site
			}

			good := w.ask(cc, "A-1", "decide", "blue").Line()
			other := w.ask(cc, "A-2", "decide", "red").Line()
			sum := sha256.Sum256(good)
			name := fmt.Sprintf("%020d-%s.json", w.clock.UnixNano(), hex.EncodeToString(sum[:8]))

			if err := writeFile(filepath.Join(spoolDir(cc.Crew, "telegram"), name), other); err != nil {
				t.Fatal(err)
			}

			w.pass()

			q, _ := filepath.Glob(filepath.Join(w.s.State, "quarantine", "*"))
			if len(w.bot.sent) != 0 || len(q) != 1 || !bytes.Equal(mustRead(t, q[0]), other) {
				t.Fatalf("sent %d quarantine %v", len(w.bot.sent), q)
			}

			if _, ok := w.card(cc, "A-2"); ok {
				t.Fatal("a card was made")
			}

			if len(w.spool(cc)) != 0 || len(remoteSpool(w)) != 0 {
				t.Fatalf("left: %v %v", w.spool(cc), remoteSpool(w))
			}

			w.s.tellFaults(context.Background())

			if len(w.bot.sent) != 1 || !strings.Contains(w.bot.sent[0].HTML, "quarantine") {
				t.Fatalf("not told: %v", w.bot.sent)
			}
		})
	}
}

// A second file of a name already in quarantine/ is kept beside the first, never over it.
func TestQuarantineNeverGoesOverAFile(t *testing.T) {
	w := newWorld(t)

	for _, data := range []string{"one\n", "two\n"} {
		if _, err := w.s.quarantineBytes(w.site.Label, "00000000000000000001-0000000000000000.json", []byte(data)); err != nil {
			t.Fatal(err)
		}
	}

	q, _ := filepath.Glob(filepath.Join(w.s.State, "quarantine", "*"))
	if len(q) != 2 || string(mustRead(t, q[0])) != "one\n" || string(mustRead(t, q[1])) != "two\n" {
		t.Fatalf("quarantine %v", q)
	}
}

// A digest whose send may have gone is written down before it is sent: a hub started again over the same files does not
// send it again that day, nor tell the owner twice.
func TestAnUncertainDigestIsNotSentAgainAfterARestart(t *testing.T) {
	w := newWorld(t)
	w.run.todo[w.acme.Crew] = todoJSON(item{"A-1", "Question", false, w.clock})
	w.run.todo[w.site.Crew] = todoJSON()
	w.clock = w.clock.Add(2 * time.Hour)
	w.bot.fail = []error{&CallError{Kind: uncertain, Say: "timeout after sending"}}
	w.s.digestStep(context.Background())

	s := restart(w)
	s.digestStep(context.Background())
	s.tellFaults(context.Background())

	// The notice the first hub owed goes; the digest does not.
	if len(w.bot.sent) != 1 || !strings.Contains(w.bot.sent[0].HTML, "могла не дойти") {
		t.Fatalf("after a restart: %+v", w.bot.sent)
	}

	if d, _, _ := s.readDigest(); d.Attempt == nil || !d.Attempt.Told {
		t.Fatalf("not marked told: %+v", d.Attempt)
	}

	s = restart(w)
	s.digestStep(context.Background())
	s.tellFaults(context.Background())

	if len(w.bot.sent) != 1 {
		t.Fatalf("told twice or sent again: %d", len(w.bot.sent))
	}
}

// restart is a hub started again over w's files and clock.
func restart(w *world) *state {
	s := newState(w.s.hub, w.bot, w.run.run, w.logbuf)
	s.now = func() time.Time { return w.clock }
	s.recover()

	return s
}

// A hub that stopped after the digest went and before it was recorded leaves its attempt: started again, the hub does
// not send it again that day, tells the owner once, and the next day's digest goes against the last one on record.
func TestADigestCutOffBeforeItsRecordIsNotSentAgain(t *testing.T) {
	w := newWorld(t)
	w.run.todo[w.acme.Crew] = todoJSON(item{"A-1", "Question", false, w.clock})
	w.run.todo[w.site.Crew] = todoJSON()
	w.clock = w.clock.Add(2 * time.Hour)
	w.s.digestStep(context.Background())

	if len(w.bot.sent) != 1 {
		t.Fatal("fixture")
	}

	base, _, _ := w.s.readDigest()

	// The next day's digest went, and the hub stopped before its record: what is on disk is its attempt.
	w.clock = w.clock.Add(24 * time.Hour)
	tried := base
	tried.Attempt = &Attempt{Day: "2026-03-03", At: w.clock}

	if err := save(w.s.digestPath(), tried, checkDigest); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		s := restart(w)
		s.digestStep(context.Background())
		s.tellFaults(context.Background())
	}

	told := 0

	for _, m := range w.bot.sent[1:] {
		if strings.Contains(m.HTML, "Сводка") {
			t.Fatal("sent again")
		}

		if strings.Contains(m.HTML, "могла не дойти") {
			told++
		}
	}

	if told != 1 {
		t.Fatalf("told %d times", told)
	}

	d, _, err := w.s.readDigest()
	if err != nil || d.Day != base.Day || d.Msg != base.Msg || !d.Attempt.Told {
		t.Fatalf("digest.json %+v %v", d, err)
	}

	// The next day goes, against the last digest on record, and leaves no attempt.
	sent := len(w.bot.sent)
	w.clock = w.clock.Add(24 * time.Hour)
	s := restart(w)
	s.digestStep(context.Background())

	if len(w.bot.sent) != sent+1 || !strings.Contains(w.bot.sent[sent].HTML, "(было 1)") {
		t.Fatalf("sent %d: %s", len(w.bot.sent)-sent, w.bot.sent[len(w.bot.sent)-1].HTML)
	}

	if d, _, _ := s.readDigest(); d.Day != "2026-03-04" || d.Msg != w.bot.next || d.Attempt != nil {
		t.Fatalf("digest.json %+v", d)
	}
}

// Failures leave the baseline as it was: a refused or uncertain digest keeps the last delivered one's day, message and
// waiting set; a digest that surely did not go leaves no attempt and is tried again.
func TestADigestFailureNeverMovesTheBaseline(t *testing.T) {
	for _, tc := range []struct {
		name  string
		kind  string
		again bool
	}{
		{"not sent", notSent, true},
		{"uncertain", uncertain, false},
		{"refused", refused, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			w.run.todo[w.acme.Crew] = todoJSON(item{"A-1", "Question", false, w.clock})
			w.run.todo[w.site.Crew] = todoJSON()
			w.clock = w.clock.Add(2 * time.Hour)
			w.s.digestStep(context.Background())

			base, _, _ := w.s.readDigest()

			w.clock = w.clock.Add(24 * time.Hour)
			w.bot.fail = []error{&CallError{Kind: tc.kind, Say: "no"}}
			w.s.digestStep(context.Background())

			d, _, err := w.s.readDigest()
			if err != nil || d.Day != base.Day || d.Msg != base.Msg || !slices.Equal(d.Waiting["laptop/acme"], base.Waiting["laptop/acme"]) {
				t.Fatalf("baseline moved: %+v %v", d, err)
			}

			if tc.again != (d.Attempt == nil) {
				t.Fatalf("attempt %+v", d.Attempt)
			}

			sent := len(w.bot.sent)
			w.clock = w.clock.Add(time.Hour)
			s := restart(w)
			s.digestStep(context.Background())

			if went := len(w.bot.sent) > sent && strings.Contains(w.bot.sent[sent].HTML, "Сводка"); went != tc.again {
				t.Fatalf("tried again: %v", went)
			}
		})
	}
}

// A remote file whose bytes are not its name is quarantined once: its receipt is written before it is acked, so a fetch
// after an ack that did not go only acks it again, with no second copy and no second message.
func TestAFileNotItsNameIsQuarantinedOnceThoughItsAckFails(t *testing.T) {
	w := newWorld(t)
	w.tell(w.site, w.ask(w.site, "A-1", "decide", "blue"))

	names := remoteSpool(w)
	if err := os.WriteFile(filepath.Join(spoolDir(w.site.Crew, "telegram"), names[0]), []byte("corrupt bytes\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	undo := failAck(w)

	for range 3 {
		if err := w.s.fetch(context.Background(), w.site); err == nil {
			t.Fatal("the ack went")
		}

		w.s.pass(context.Background())
		w.s.tellFaults(context.Background())
	}

	undo()

	q, _ := filepath.Glob(filepath.Join(w.s.State, "quarantine", "*"))
	if len(q) != 1 || string(mustRead(t, q[0])) != "corrupt bytes\n" || len(w.bot.sent) != 1 {
		t.Fatalf("quarantine %v, %d messages", q, len(w.bot.sent))
	}

	// The ack goes at last: the remote file is gone, and so, on the next fetch, is its receipt.
	if err := w.s.fetch(context.Background(), w.site); err != nil {
		t.Fatal(err)
	}

	if err := w.s.fetch(context.Background(), w.site); err != nil {
		t.Fatal(err)
	}

	if n, _ := spoolList(w.s.takenDir(w.site.Label)); len(remoteSpool(w)) != 0 || len(n) != 0 {
		t.Fatalf("remote %v, receipts %v", remoteSpool(w), n)
	}
}

// Other bytes under a name the hub took already are not dropped as a refetch: they are kept in quarantine and reported,
// once, and nothing is sent on their account.
func TestOtherBytesUnderANameTakenAlreadyAreKeptAndReported(t *testing.T) {
	w := newWorld(t)
	w.tell(w.site, w.ask(w.site, "A-1", "decide", "blue"))

	undo := failAck(w)

	if err := w.s.fetch(context.Background(), w.site); err == nil {
		t.Fatal("the ack went")
	}

	w.s.pass(context.Background())

	if len(w.bot.sent) != 1 {
		t.Fatalf("the card: %d", len(w.bot.sent))
	}

	names := remoteSpool(w)
	if err := os.WriteFile(filepath.Join(spoolDir(w.site.Crew, "telegram"), names[0]), []byte("changed there\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		_ = w.s.fetch(context.Background(), w.site)
		w.s.pass(context.Background())
		w.s.tellFaults(context.Background())
	}

	undo()

	q, _ := filepath.Glob(filepath.Join(w.s.State, "quarantine", "*"))
	if len(q) != 1 || string(mustRead(t, q[0])) != "changed there\n" {
		t.Fatalf("quarantine %v", q)
	}

	if len(w.bot.sent) != 2 || !strings.Contains(w.bot.sent[1].HTML, "не тем, что уже взято") {
		t.Fatalf("messages %d", len(w.bot.sent))
	}
}

// The message that says a digest may not have arrived is owed until it goes: Telegram that surely did not take it, and a
// restart, do not lose it; once it went, a restart does not say it again.
func TestADigestNoticeThatDidNotGoIsOwedAcrossARestart(t *testing.T) {
	w := newWorld(t)
	w.run.todo[w.acme.Crew] = todoJSON(item{"A-1", "Question", false, w.clock})
	w.run.todo[w.site.Crew] = todoJSON()
	w.clock = w.clock.Add(2 * time.Hour)
	w.bot.fail = []error{&CallError{Kind: uncertain, Say: "timeout"}, &CallError{Kind: notSent, Say: "offline"}}

	w.s.digestStep(context.Background())
	w.s.tellFaults(context.Background())

	if d, _, _ := w.s.readDigest(); len(w.bot.sent) != 0 || d.Attempt == nil || d.Attempt.Told {
		t.Fatalf("sent %d, attempt %+v", len(w.bot.sent), d.Attempt)
	}

	// Started again while Telegram is still away, and again once it is back.
	s := restart(w)
	w.bot.fail = []error{&CallError{Kind: notSent, Say: "offline"}}
	s.tellFaults(context.Background())

	s = restart(w)
	s.digestStep(context.Background())
	s.tellFaults(context.Background())

	if len(w.bot.sent) != 1 || !strings.Contains(w.bot.sent[0].HTML, "могла не дойти") {
		t.Fatalf("messages %+v", w.bot.sent)
	}

	s = restart(w)
	s.digestStep(context.Background())
	s.tellFaults(context.Background())

	if d, _, _ := s.readDigest(); len(w.bot.sent) != 1 || !d.Attempt.Told {
		t.Fatalf("said again: %d, attempt %+v", len(w.bot.sent), d.Attempt)
	}
}

// A notice that may have gone counts as told: it is not said again after a restart.
func TestADigestNoticeThatMayHaveGoneIsNotSaidAgain(t *testing.T) {
	w := newWorld(t)
	w.run.todo[w.acme.Crew] = todoJSON(item{"A-1", "Question", false, w.clock})
	w.run.todo[w.site.Crew] = todoJSON()
	w.clock = w.clock.Add(2 * time.Hour)
	w.bot.fail = []error{&CallError{Kind: uncertain, Say: "timeout"}, &CallError{Kind: uncertain, Say: "timeout"}}

	w.s.digestStep(context.Background())
	w.s.tellFaults(context.Background())

	s := restart(w)
	s.digestStep(context.Background())
	s.tellFaults(context.Background())

	if d, _, _ := s.readDigest(); len(w.bot.sent) != 0 || d.Attempt == nil || !d.Attempt.Told {
		t.Fatalf("sent %d, attempt %+v", len(w.bot.sent), d.Attempt)
	}
}
