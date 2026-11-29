package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/plugin"
)

// /todo and a question on a screen: a card here hides it only when the card provably is of that very wait, which only a
// long wait's card is (its id names the moment the wait began). An ordinary dialog card hides nothing, its own question's
// included (its id says the question, not the wait): a card of another question, of an earlier wait of the same one, of
// a turn, or one whose close never came, never hides what the role stands on now.
func TestAScreenQuestionIsHiddenOnlyByItsOwnCard(t *testing.T) {
	question := func(fp, nonce, prompt string) plugin.DialogFacts {
		return plugin.DialogFacts{Role: "dev", ID: fp, Nonce: nonce, Prompt: prompt, Question: "Card question " + fp,
			Options: []plugin.Option{{N: 1, Text: "yes"}, {N: 2, Text: "no"}}}
	}

	screen := func(id, since string) string {
		dialog := ""
		if id != "-" {
			dialog = `,"dialog":{"id":"` + id + `","question":"Screen question"}`
		}

		if since != "" {
			since = `,"since":"` + since + `"`
		}

		return `[{"role":"dev","state":"up","status":"waiting","prompt":true,"waiting_for":"question"` + since + dialog + `}]`
	}

	for _, c := range []struct {
		name   string
		card   func(w *world, base time.Time) plugin.Event
		screen func(base time.Time) string
		listed bool
	}{
		{
			name: "a card of another question, its close never came",
			card: func(w *world, base time.Time) plugin.Event {
				return w.builder(w.acme).Dialog(question("aaaa", "n1", "question"))
			},
			screen: func(base time.Time) string { return screen("bbbb", base.Add(time.Minute).Format(time.RFC3339Nano)) },
			listed: true,
		},
		{
			name: "a card of the same question in an earlier wait",
			card: func(w *world, base time.Time) plugin.Event {
				return w.builder(w.acme).Dialog(question("aaaa", "n1", "question"))
			},
			screen: func(base time.Time) string { return screen("aaaa", base.Add(time.Minute).Format(time.RFC3339Nano)) },
			listed: true,
		},
		{
			name: "a turn's card",
			card: func(w *world, base time.Time) plugin.Event {
				return w.builder(w.acme).Dialog(plugin.DialogFacts{Role: "dev", ID: "aaaa", Nonce: "n1", Prompt: plugin.PromptTurn, Question: "Turn question"})
			},
			screen: func(base time.Time) string { return screen("aaaa", base.Add(-time.Hour).Format(time.RFC3339Nano)) },
			listed: true,
		},
		{
			name: "a screen that does not say which question",
			card: func(w *world, base time.Time) plugin.Event {
				return w.builder(w.acme).Dialog(question("aaaa", "n1", "question"))
			},
			screen: func(base time.Time) string { return screen("-", base.Add(-time.Hour).Format(time.RFC3339Nano)) },
			listed: true,
		},
		{
			name: "a screen whose question id does not read",
			card: func(w *world, base time.Time) plugin.Event {
				return w.builder(w.acme).Dialog(question("aaaa", "n1", "question"))
			},
			screen: func(base time.Time) string { return screen("aaaa:n1", base.Add(-time.Hour).Format(time.RFC3339Nano)) },
			listed: true,
		},
		{
			name: "a screen with no moment its wait began",
			card: func(w *world, base time.Time) plugin.Event {
				return w.builder(w.acme).Dialog(question("aaaa", "n1", "question"))
			},
			screen: func(base time.Time) string { return screen("aaaa", "") },
			listed: true,
		},
		{
			name: "a card of a long wait that began at another moment",
			card: func(w *world, base time.Time) plugin.Event {
				return w.builder(w.acme).Dialog(waiting(base.Add(-2 * time.Hour)))
			},
			screen: func(base time.Time) string { return screen("aaaa", base.Add(-time.Hour).Format(time.RFC3339Nano)) },
			listed: true,
		},
		{
			name: "a card of the same question, told since the wait began: nothing says it is of this wait",
			card: func(w *world, base time.Time) plugin.Event {
				return w.builder(w.acme).Dialog(question("aaaa", "n1", "question"))
			},
			screen: func(base time.Time) string { return screen("aaaa", base.Add(-time.Hour).Format(time.RFC3339Nano)) },
			listed: true,
		},
		{
			name: "the card of this long wait",
			card: func(w *world, base time.Time) plugin.Event {
				return w.builder(w.acme).Dialog(waiting(base.Add(-time.Hour)))
			},
			screen: func(base time.Time) string { return screen("aaaa", base.Add(-time.Hour).Format(time.RFC3339Nano)) },
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			w.run.todo[w.acme.Crew] = todoJSON()
			w.run.todo[w.site.Crew] = todoJSON()

			// The wait and the card are of one moment, the hub's clock as the card was told.
			base := w.clock

			w.tell(w.acme, c.card(w, base))
			w.pass()

			if len(w.bot.sent) != 1 {
				t.Fatalf("the card was not sent: %v", w.bot.sent)
			}

			w.run.ls[w.acme.Crew] = c.screen(base)

			got := strings.Join(w.s.todoList(context.Background(), w.s.hub.order), "\n")
			if listed := strings.Contains(got, "zmina peek dev"); listed != c.listed {
				t.Fatalf("screen question listed %v, want %v: %s", listed, c.listed, got)
			}

			if c.listed && !strings.Contains(got, "Screen question") && !strings.Contains(got, "acme·dev  вопрос") {
				t.Fatalf("/todo: %s", got)
			}
		})
	}
}

// waiting is the facts of a role that has stood waiting on its screen since since: its id is that moment.
func waiting(since time.Time) plugin.DialogFacts {
	return plugin.DialogFacts{Role: "dev", ID: "wait-" + strconv.FormatInt(since.UnixMilli(), 10), Nonce: "n1", Prompt: plugin.PromptWaiting,
		Question: "Waits on its screen", Since: since}
}

// A dialog event of an earlier wait, held in the spool while the owner answered that wait in a terminal, is delivered
// after the role asked the same question again: its card is of the earlier wait (its one-shot mark cannot press this
// one), and the question the role stands on now stays listed.
func TestADelayedCardOfAnEarlierWaitHidesNothing(t *testing.T) {
	w := newWorld(t)
	w.run.todo[w.acme.Crew] = todoJSON()
	w.run.todo[w.site.Crew] = todoJSON()

	w.tell(w.acme, w.builder(w.acme).Dialog(plugin.DialogFacts{Role: "dev", ID: "aaaa", Nonce: "1111111111111111", Prompt: "question",
		Question: "Repeat question", Since: w.clock.Add(-time.Minute), Options: []plugin.Option{{N: 1, Text: "yes"}}}))

	current := w.clock.Add(time.Minute)
	w.clock = current.Add(time.Minute)
	w.run.ls[w.acme.Crew] = fmt.Sprintf(`[{"role":"dev","state":"up","status":"waiting","prompt":true,"waiting_for":"question","since":%q,`+
		`"dialog":{"id":"aaaa","question":"Repeat question"}}]`, current.Format(time.RFC3339Nano))

	w.pass()

	if len(w.bot.sent) != 1 {
		t.Fatalf("the delayed card was not sent: %v", w.bot.sent)
	}

	if got := strings.Join(w.s.todoList(context.Background(), w.s.hub.order), "\n"); !strings.Contains(got, "acme·dev  Repeat question") ||
		!strings.Contains(got, "zmina peek dev") {
		t.Fatalf("the current wait is hidden behind a delayed card of an earlier one: %s", got)
	}
}
