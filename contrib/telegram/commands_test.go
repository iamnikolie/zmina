package main

import (
	"html"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// say is the owner writing t in his private chat with the bot.
func (w *world) say(t string) {
	w.t.Helper()

	w.update(Update{ID: w.clock.Unix(), Msg: &TgMsg{ID: w.clock.Unix(), From: &User{ID: owner}, Chat: Chat{ID: owner, Type: "private"}, Text: t}})
}

// lastSent is the text of every message sent since n.
func (w *world) sentSince(n int) string {
	var out []string

	for _, m := range w.bot.sent[n:] {
		out = append(out, m.HTML)
	}

	return strings.Join(out, "\n---\n")
}

// sends are the argvs of zmina send the hub ran, here or on the far side.
func (w *world) sends() [][]string {
	w.run.mu.Lock()
	defer w.run.mu.Unlock()

	var out [][]string

	for _, a := range w.run.argvs {
		if len(a) > 3 && a[0] == "zmina" && a[3] == "send" {
			out = append(out, a)
		}
	}

	return out
}

func lsJSON(w *world) string {
	since := w.clock.Add(-3 * time.Minute).Format(time.RFC3339)

	return `[{"role":"lead","state":"up","status":"idle","since":"` + since + `","context":50000,"context_max":200000,"pid":7,"about":"x"},` +
		`{"role":"dev","state":"up","status":"busy","since":"` + since + `","context":10,"context_max":100,"tasks":["T-3"]},` +
		`{"role":"web","state":"down","context_max":100}]`
}

func TestStatusShowsEachCrewsUpRolesAndTicker(t *testing.T) {
	w := newWorld(t)
	w.run.ls[w.acme.Crew] = lsJSON(w)
	w.run.ls[w.site.Crew] = lsJSON(w)

	w.say("/status")

	got := w.sentSince(0)
	for _, want := range []string{"<b>acme</b> · поднято 2 из 3", "<b>site</b> · поднято 2 из 3", "<i>ticker: beat 5s ago · 1 up, 1 down</i>",
		"<code>lead  idle  3м  25%</code>", "<code>dev  busy  3м  10%  T-3</code>"} {
		if !strings.Contains(got, want) {
			t.Fatalf("/status lacks %q:\n%s", want, got)
		}
	}

	if strings.Contains(got, "web") {
		t.Fatalf("a role that is down is listed:\n%s", got)
	}

	// The far crew is asked over its ssh, by the remote side.
	if !slices.ContainsFunc(w.run.argvs, func(a []string) bool { return a[0] == "ssh" && slices.Contains(a, "status") }) {
		t.Fatalf("site was not asked over ssh: %v", w.run.argvs)
	}

	// One crew by its name; a crew that does not answer is a line that says so.
	n := len(w.bot.sent)
	delete(w.run.ls, w.site.Crew)
	w.say("/status sit")

	got = w.sentSince(n)
	if !strings.Contains(got, "<b>site</b> · нет ответа") || strings.Contains(got, "acme") {
		t.Fatalf("/status sit:\n%s", got)
	}

	n = len(w.bot.sent)
	w.say("/status nope")

	if got := w.sentSince(n); !strings.Contains(got, "Нет такой crew: «nope». Есть: laptop/acme, box/site.") {
		t.Fatalf("/status nope: %s", got)
	}
}

func TestDGivesTheOwnersLineToTheDispatcherAsOneArgument(t *testing.T) {
	w := newWorld(t)

	w.say("/d acme  -rm -rf / ;\n$(reboot)  `id`")

	sends := w.sends()
	if len(sends) != 1 {
		t.Fatalf("sends %v", sends)
	}

	want := []string{"zmina", "--crew", w.acme.Crew, "send", "--when-idle", "--", "lead", "-rm -rf / ; $(reboot) `id`"}
	if !slices.Equal(sends[0], want) {
		t.Fatalf("argv %q, want %q", sends[0], want)
	}

	if got := w.sentSince(0); !strings.Contains(got, "acme: передано диспетчеру · delivered to lead") {
		t.Fatalf("reply %s", got)
	}

	// A far crew: the text goes on the ssh's stdin, never as a word of its command line; the far side builds the argv.
	w.say("/d box/site check the box")

	for _, a := range w.run.argvs {
		if a[0] == "ssh" && slices.ContainsFunc(a, func(s string) bool { return strings.Contains(s, "check the box") }) {
			t.Fatalf("the text is on the ssh command line: %q", a)
		}
	}

	sends = w.sends()
	if len(sends) != 2 || !slices.Equal(sends[1], []string{"zmina", "--crew", w.site.Crew, "send", "--when-idle", "--", "lead", "check the box"}) {
		t.Fatalf("sends %q", sends)
	}
}

func TestDIsRefusedWithoutAnExactCrewOrWithABadText(t *testing.T) {
	w := newWorld(t)

	for _, c := range []struct{ in, say string }{
		{"/d", "Формат: /d <crew> <текст>"},
		{"/d acme", "Формат: /d <crew> <текст>"},
		{"/d acme \n\t ", "Формат: /d <crew> <текст>"},
		{"/d ac hello", "Нет такой crew: «ac»"}, // a write is never guessed from a prefix
		{"/d acme " + strings.Repeat("я", 2001), "длиннее 2000 знаков"},
	} {
		n := len(w.bot.sent)
		w.say(c.in)

		if got := w.sentSince(n); !strings.Contains(got, html.EscapeString(c.say)) {
			t.Fatalf("%.30q: %s", c.in, got)
		}
	}

	if s := w.sends(); len(s) != 0 {
		t.Fatalf("sent %q", s)
	}

	// The far side checks the text again, whoever asks it.
	if _, err := crewDispatch(t.Context(), w.run.run, w.site.Crew, strings.Repeat("x", 2001)); err == nil {
		t.Fatal("the far side took a text over 2000")
	}
}

func TestDOnlyFromTheOwnerAndOnlyOnce(t *testing.T) {
	w := newWorld(t)

	u := Update{ID: 50, Msg: &TgMsg{ID: 5, From: &User{ID: owner + 1}, Chat: Chat{ID: owner + 1, Type: "private"}, Text: "/d acme go"}}
	w.update(u)

	u = Update{ID: 51, Msg: &TgMsg{ID: 6, From: &User{ID: owner}, Chat: Chat{ID: -100, Type: "group"}, Text: "/d acme go"}}
	w.update(u)

	if s := w.sends(); len(s) != 0 {
		t.Fatalf("a stranger's /d ran: %q", s)
	}

	u = Update{ID: 52, Msg: &TgMsg{ID: 7, From: &User{ID: owner}, Chat: Chat{ID: owner, Type: "private"}, Text: "/d acme go"}}
	w.update(u)
	w.update(u) // the same update again (a poll after a restart): claimed already

	if s := w.sends(); len(s) != 1 {
		t.Fatalf("sends %q", s)
	}
}

func TestTodoNamesOneCrewAndListsWhatWasDecided(t *testing.T) {
	w := newWorld(t)
	w.run.todo[w.acme.Crew] = `{"items":[{"id":"A-1","kind":"decision","title":"Rotate","created":"2026-03-02T07:00:00Z"},` +
		`{"id":"A-2","kind":"decided","title":"Took the cheaper box","created":"2026-03-02T06:00:00Z"}],"complete":true}`
	w.run.todo[w.site.Crew] = todoJSON(item{"A-7", "Box open?", false, w.clock})

	w.say("/todo acme")

	got := w.sentSince(0)
	for _, want := range []string{"acme·A-1  Rotate, 1 ч", "acme · решено без тебя: 1", "A-2  Took the cheaper box, 2 ч"} {
		if !strings.Contains(got, want) {
			t.Fatalf("/todo acme lacks %q:\n%s", want, got)
		}
	}

	if strings.Contains(got, "A-7") || strings.Contains(got, "A-2  Took the cheaper box, 2 ч · решить") {
		t.Fatalf("/todo acme:\n%s", got)
	}

	// Two crews start alike: the start alone is no answer.
	n := len(w.bot.sent)
	w.say("/todo s")

	if got := w.sentSince(n); !strings.Contains(got, "site·A-7") {
		t.Fatalf("/todo s: %s", got)
	}
}

func TestPickRefusesWhatNamesTwoCrews(t *testing.T) {
	w := newWorld(t)
	w.s.hub.order = append(w.s.hub.order, "box/sitex")

	if _, why := w.s.pick("si", true); !strings.Contains(why, "подходит к нескольким") {
		t.Fatalf("si: %q", why)
	}

	if l, why := w.s.pick("SITE", false); why != "" || !slices.Equal(l, []string{"box/site"}) {
		t.Fatalf("SITE: %v %q", l, why)
	}
}

func TestHelpListsTheCommands(t *testing.T) {
	w := newWorld(t)
	w.say("/help@zbot")

	got := w.sentSince(0)
	for _, want := range []string{"/status", "/todo", "/d &lt;crew&gt; &lt;текст&gt;", "/help"} {
		if !strings.Contains(got, want) {
			t.Fatalf("/help lacks %q: %s", want, got)
		}
	}

	n := len(w.bot.sent)
	w.say("/frobnicate")

	if got := w.sentSince(n); !strings.Contains(got, "Не знаю такой команды: /frobnicate") {
		t.Fatalf("%s", got)
	}
}

// What the hub runs never inherits a role's name, a plugin's, or a crew: every argv names its crew, and an answer is the
// owner's.
func TestTheRunnerDropsZminasOwnEnvironment(t *testing.T) {
	t.Setenv("ZMINA_ROLE", "dev")
	t.Setenv("ZMINA_PLUGIN", "telegram")
	t.Setenv("ZMINA_PLUGIN_EVENT", "ask")
	t.Setenv("ZMINA_CREW", "/x/crew.yaml")

	out, code, err := execRunner(t.Context(), []string{"/usr/bin/env"}, nil, []string{"ZMINA_PLUGIN=hub"})
	if err != nil || code != 0 {
		t.Fatal(code, err)
	}

	// Only these are dropped: another (ZMINA_IN_CHECK, set when a check runs these tests) goes through.
	for _, l := range strings.Split(string(out), "\n") {
		for _, k := range []string{"ZMINA_ROLE=", "ZMINA_PLUGIN", "ZMINA_CREW="} {
			if strings.HasPrefix(l, k) && l != "ZMINA_PLUGIN=hub" {
				t.Fatalf("the program got %s", l)
			}
		}
	}
}

func TestAProgramNotOnPathIsLookedForInTheUsersBin(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", "/nonexistent")

	bin := home + "/.local/bin/zmina"
	if err := os.MkdirAll(home+"/.local/bin", 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho hi\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	if got := lookProgram("zmina"); got != bin {
		t.Fatalf("lookProgram: %s", got)
	}

	if got := lookProgram("/abs/zmina"); got != "/abs/zmina" {
		t.Fatalf("a path: %s", got)
	}
}

// Every command is split at white space of any kind, as a phone writes it: a line break, a tab, CRLF, a no-break space.
// The command takes @botname and any case; the text of a /d is handed to checkDispatch as it was written after the crew.
func TestCommandsSplitAtAnyWhiteSpace(t *testing.T) {
	cases := []struct {
		line, crew, text string
	}{
		{"/d acme\ndo the operation", "acme", "do the operation"},
		{"/d\tacme\tsecond line", "acme", "second line"},
		{"/d acme\r\nfirst\r\nsecond", "acme", "first second"},
		{"/d acme no-break", "acme", "no-break"},
		{"/D@zmina_bot  acme \n\n  spaced   out\n", "acme", "spaced out"},
		{"/d ACME upper", "acme", "upper"},
		{"/d laptop/acme full label", "acme", "full label"},
	}

	for _, c := range cases {
		w := newWorld(t)
		w.say(c.line)

		sends := w.sends()
		if len(sends) != 1 || sends[0][len(sends[0])-1] != c.text || sends[0][2] != w.acme.Crew {
			t.Fatalf("%q: sends %q, said %s", c.line, sends, w.sentSince(0))
		}
	}

	// The body reaches the one gate whole: what it folds, it folds there, and a body of white space alone is no text.
	if got, _ := firstWord("acme\nline one\n\tline two"); got != "acme" {
		t.Fatalf("firstWord: %q", got)
	}

	if _, rest := firstWord("acme\nline one\n\tline two"); rest != "line one\n\tline two" {
		t.Fatalf("the body is not kept as written: %q", rest)
	}

	for _, line := range []string{"/d", "/d acme", "/d acme \n\t ", "/d\n"} {
		w := newWorld(t)
		w.say(line)

		if len(w.sends()) != 0 || !strings.Contains(w.sentSince(0), "Формат: /d &lt;crew&gt; &lt;текст&gt;") {
			t.Fatalf("%q: %s", line, w.sentSince(0))
		}
	}

	// A write names its crew whole: no start of a name, though a read takes one.
	w := newWorld(t)
	w.say("/d acm do it")

	if len(w.sends()) != 0 || !strings.Contains(w.sentSince(0), "Нет такой crew: «acm»") {
		t.Fatalf("/d acm: %s", w.sentSince(0))
	}

	w.run.ls[w.acme.Crew] = lsJSON(w)
	w.run.ls[w.site.Crew] = lsJSON(w)

	for _, line := range []string{"/status\nacm", "/STATUS@zmina_bot\tacm", "/status acm  extra words"} {
		n := len(w.bot.sent)
		w.say(line)

		if got := w.sentSince(n); !strings.Contains(got, "<b>acme</b>") || strings.Contains(got, "site") {
			t.Fatalf("%q: %s", line, got)
		}
	}

	for _, line := range []string{"/todo\nsite", "/todo@zmina_bot\r\nsite"} {
		w.run.todo[w.site.Crew] = todoJSON()
		n := len(w.bot.sent)
		w.say(line)

		if got := w.sentSince(n); strings.Contains(got, "acme") || strings.Contains(got, "Нет такой crew") {
			t.Fatalf("%q: %s", line, got)
		}
	}

	for _, line := range []string{"/help", "/HELP@zmina_bot", "/start\n"} {
		n := len(w.bot.sent)
		w.say(line)

		if got := w.sentSince(n); !strings.Contains(got, "/d &lt;crew&gt; &lt;текст&gt;") {
			t.Fatalf("%q: %s", line, got)
		}
	}
}
