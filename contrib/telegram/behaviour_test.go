package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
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

func TestALookIsNotSentButReadWithTodo(t *testing.T) {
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

func TestDecidesPastTheDaysCapAreReadWithTodo(t *testing.T) {
	w := newWorld(t)

	for i := 1; i <= 4; i++ {
		w.tell(w.acme, w.ask(w.acme, fmt.Sprintf("A-%d", i), "decide", "yes"))
	}

	w.pass()

	if len(w.bot.sent) != 3 {
		t.Fatalf("sent %d, want the cap 3", len(w.bot.sent))
	}

	// The held decide is not sent later on its own: /todo shows it, marked to decide, and nothing else goes.
	w.run.todo[w.acme.Crew] = todoJSON(
		item{"A-1", "d1", true, w.clock}, item{"A-2", "d2", true, w.clock}, item{"A-3", "d3", true, w.clock}, item{"A-4", "d4", true, w.clock})
	w.run.todo[w.site.Crew] = todoJSON()
	w.clock = time.Date(2026, 3, 2, 9, 1, 0, 0, time.UTC)
	w.pass()

	if len(w.bot.sent) != 3 {
		t.Fatalf("sent %d after the cap", len(w.bot.sent))
	}

	if l := strings.Join(w.s.todoList(context.Background(), w.s.hub.order), "\n"); !strings.Contains(l, "acme·A-4  d4, 1 ч · решить") {
		t.Fatalf("/todo:\n%s", l)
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

func TestTodoListsEverythingThatWaits(t *testing.T) {
	w := newWorld(t)
	w.run.todo[w.acme.Crew] = todoJSON(item{"A-1", "Rotate the key", true, w.clock})
	w.run.todo[w.site.Crew] = todoJSON(item{"A-7", "Box open?", false, w.clock})
	w.update(Update{ID: 1, Msg: &TgMsg{ID: 9, From: &User{ID: owner}, Chat: Chat{ID: owner, Type: "private"}, Text: "/todo"}})

	if len(w.bot.sent) != 1 || !strings.Contains(w.bot.sent[0].HTML, "acme·A-1  Rotate the key") || !strings.Contains(w.bot.sent[0].HTML, "site·A-7") {
		t.Fatalf("sent %v", w.bot.sent)
	}

	// A crew whose list is not whole is a line that says so; nothing of it is left out silently.
	w.run.todo[w.site.Crew] = `{"items":[],"complete":false,"problems":["asks/A-8.json does not read"]}`

	if l := strings.Join(w.s.todoList(context.Background(), w.s.hub.order), "\n"); !strings.Contains(l, "acme·A-1") || !strings.Contains(l, "site: нет ответа (not whole: asks/A-8.json does not read)") {
		t.Fatalf("/todo %s", l)
	}
}

func TestTodoKeepsQuietResultsOutOfWhatWaits(t *testing.T) {
	w := newWorld(t)
	w.run.todo[w.acme.Crew] = `{"complete":true,"items":[{"kind":"check","id":"A-1","quiet":true,"title":"Released"}]}`
	w.run.todo[w.site.Crew] = todoJSON()
	list := strings.Join(w.s.todoList(context.Background(), w.s.hub.order), "\n")
	if !strings.Contains(list, "Ничего не ждёт.") || !strings.Contains(list, "результаты") || !strings.Contains(list, "A-1  Released") {
		t.Fatalf("/todo %s", list)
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

// Two options that differ only past where a button is cut: the card shows the words whole above, and its buttons say only
// which.
func TestACardsButtonsSayOnlyWhichWhenTheWordsAreLong(t *testing.T) {
	w := newWorld(t)
	opts := []string{"Proceed with the proposed change and retain the backup", "Proceed with the proposed change and erase the backup"}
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

// A dialog is on no list: one whose card may not have arrived is shown from its card in /todo, until zmina closes it.
// Nothing sends it again on its own: not the next day, not a hub started again.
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
	w.clock = w.clock.Add(26 * time.Hour)
	s := restart(w)
	s.pass(context.Background())
	s.editPass(context.Background())
	s.tellFaults(context.Background())

	if len(w.bot.sent) != 0 {
		t.Fatalf("sent %d", len(w.bot.sent))
	}

	if l := strings.Join(s.todoList(context.Background(), s.hub.order), "\n"); !strings.Contains(l, "acme·dev  Which region?") || !strings.Contains(l, "могло не дойти") {
		t.Fatalf("/todo %s", l)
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
	if l := strings.Join(w.s.todoList(context.Background(), w.s.hub.order), "\n"); !strings.Contains(l, "Ship it?") || !strings.Contains(l, "в терминале") {
		t.Fatalf("/todo %s", l)
	}

	w.tell(w.acme, w.builder(w.acme).Answered(plugin.Closure{ID: ev.ID, For: plugin.Dialog, How: plugin.HowGone, At: w.clock}))
	w.pass()

	if l := strings.Join(w.s.todoList(context.Background(), w.s.hub.order), "\n"); l != "Ничего не ждёт." {
		t.Fatalf("/todo %s", l)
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

// restart is a hub started again over w's files and clock.
func restart(w *world) *state {
	s := newState(w.s.hub, w.bot, w.run.run, w.logbuf)
	s.now = func() time.Time { return w.clock }
	s.recover()

	return s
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
