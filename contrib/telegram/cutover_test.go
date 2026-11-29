package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/plugin"
)

// A cutover from an older hub: a dialog told to the older hub's plugin (its event in that hub's own spool file, which this
// hub never reads) is not told again by zmina, whose ledger of what it told is kept by the plugin's name. The role still
// stands on the question: /todo shows it from zmina's own reading of the screen, so it does not drop out of sight; and
// the older hub's file stays as it was, for a rollback.
func TestACutoverKeepsAnUndeliveredDialogInSight(t *testing.T) {
	w := newWorld(t)
	ev := w.builder(w.acme).Dialog(plugin.DialogFacts{Role: "dev", ID: "abcdef", Nonce: "n1", Prompt: "question", Question: "Which region?",
		Options: []plugin.Option{{N: 1, Text: "blue"}, {N: 2, Text: "red"}}})

	old := filepath.Join(filepath.Dir(spoolDir(w.acme.Crew, "telegram")), "spool.jsonl")
	if err := os.MkdirAll(filepath.Dir(old), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(old, ev.Line(), 0o600); err != nil {
		t.Fatal(err)
	}

	key := "dialog:dev:abcdef"
	opened := w.clock.Add(-time.Hour)
	st := &plugin.State{V: plugin.Version, Since: opened, Told: map[string]*plugin.Entry{key: {ID: ev.ID, Kind: plugin.Dialog, Role: "dev", Opened: opened, Told: opened}}}

	plan := plugin.Make(plugin.Inputs{Plugin: crew.Plugin{Name: "telegram", On: []string{plugin.Dialog, plugin.Answered}}, State: st, Now: w.clock,
		Things: []plugin.Thing{{Key: key, ID: ev.ID, Class: plugin.DialogThing, Role: "dev", Opened: opened}}})
	if len(plan.Send) != 0 {
		t.Fatalf("zmina tells it again: %+v", plan.Send)
	}

	since := w.clock.Add(-time.Hour).Format(time.RFC3339)
	w.run.todo[w.acme.Crew] = todoJSON()
	w.run.todo[w.site.Crew] = todoJSON()
	w.run.ls[w.acme.Crew] = `[{"role":"lead","state":"up","status":"idle","since":"` + since + `"},` +
		`{"role":"dev","state":"up","status":"waiting","since":"` + since + `","waiting_for":"input needed","prompt":true,` +
		`"dialog":{"question":"Which region?\nPick one.","options":[{"n":1,"text":"blue"},{"n":2,"text":"red"}],"id":"abcdef"}}]`

	w.s.pass(context.Background())

	got := strings.Join(w.s.todoList(context.Background(), w.s.hub.order), "\n")
	if !strings.Contains(got, "acme·dev  Which region? Pick one. · ждёт ответа на экране; ответ — в терминале (zmina peek dev)") {
		t.Fatalf("/todo: %s", got)
	}

	if strings.Contains(got, "lead") || len(w.bot.sent) != 0 {
		t.Fatalf("/todo lists a role that waits on nothing, or a card was sent: %s, %v", got, w.bot.sent)
	}

	if b, err := os.ReadFile(old); err != nil || string(b) != string(ev.Line()) {
		t.Fatalf("the older hub's spool was touched: %v", err)
	}

	// A card of this hub that asks the same question does not take it out of /todo: nothing in the card says it is of this
	// wait and not of an earlier one, so the role stays listed (twice, rather than hidden).
	w.tell(w.acme, w.builder(w.acme).Dialog(plugin.DialogFacts{Role: "dev", ID: "abcdef", Nonce: "n2", Prompt: "question", Question: "Which region?",
		Options: []plugin.Option{{N: 1, Text: "blue"}, {N: 2, Text: "red"}}}))
	w.pass()

	if got := strings.Join(w.s.todoList(context.Background(), w.s.hub.order), "\n"); !strings.Contains(got, "zmina peek dev") {
		t.Fatalf("/todo hides a screen question behind a card: %s", got)
	}

	// A crew whose screens do not read says so; its list still stands.
	w.run.ls[w.site.Crew] = "not json"

	if got := strings.Join(w.s.todoList(context.Background(), w.s.hub.order), "\n"); !strings.Contains(got, "site: экраны не прочитаны") {
		t.Fatalf("/todo: %s", got)
	}
}
