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

// /todo and a question on a screen: a card here hides it only when the card asks that very question, in this wait. A
// card of another question of the role, of an earlier wait of the same one, or of a turn hides nothing, nor does one when
// the screen does not say which question it is; and the question's own card is not listed twice.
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
			name: "the question's own card",
			card: func(w *world, base time.Time) plugin.Event {
				return w.builder(w.acme).Dialog(question("aaaa", "n1", "question"))
			},
			screen: func(base time.Time) string { return screen("aaaa", base.Add(-time.Hour).Format(time.RFC3339Nano)) },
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

// The card's time and the screen's are of two machines: a relayed one's clock is taken as its hello said it. A card told
// on the hub a little before the far clock says the wait began is of this wait when the far clock runs ahead.
func TestTheScreenWaitIsComparedInTheFarMachinesTime(t *testing.T) {
	rw := newRelayWorld(t)
	shift := time.Hour
	r := rw.rawConnect(fmt.Sprintf(`{"hello":"notebook","v":%d,"now":%d}`, relayV, time.Now().Add(shift).UnixMilli()))
	rw.waitFor(func() bool { return rw.s.relay.connected("notebook") })

	defer func() { _ = r.c.Close() }()

	card := Card{Crew: rw.home.Label, Event: rw.builder(rw.home).Dialog(plugin.DialogFacts{Role: "dev", ID: "aaaa", Nonce: "n1", Prompt: "question",
		Question: "q", Options: []plugin.Option{{N: 1, Text: "yes"}}}), Msgs: []Msg{{ID: 1, At: rw.clock, Rev: "00000000"}}}
	st := RoleStatus{Role: "dev", State: "up", Prompt: true, Dialog: &RoleDialog{ID: "aaaa"}, Since: rw.clock.Add(shift - time.Minute)}

	if !sameDialog(card, rw.home.Label, st, rw.s.farSkew(rw.home.Label)) {
		t.Fatal("the card of this wait, in the far machine's time, is not its own")
	}

	if sameDialog(card, rw.home.Label, st, 0) {
		t.Fatal("test setup: without the skew the card is of an earlier wait")
	}
}
