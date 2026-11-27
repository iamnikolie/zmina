package main

import (
	"context"
	"fmt"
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

	w.update(Update{ID: 50, Press: &Press{ID: "p", From: User{ID: owner}, Msg: &TgMsg{ID: first, Chat: Chat{ID: owner, Type: "private"}}, Data: stale}})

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
