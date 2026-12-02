package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// relayWorld is a hub with a third crew, notebook/home, on a machine that keeps a line open to it: its side runs in process
// over the hub's socket (what relay-pipe joins the ssh to), with the world's programs.
type relayWorld struct {
	*world
	home   CrewConf
	cancel context.CancelFunc
	done   chan error
}

func newRelayWorld(t *testing.T) *relayWorld {
	t.Helper()

	// A unix socket's path is short: the state goes under /tmp, not the test's own long temporary directory.
	state, err := os.MkdirTemp("/tmp", "zg")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = os.RemoveAll(state) })

	w := newWorldWith(t, state, func(dir string) []CrewConf {
		return []CrewConf{{Label: "notebook/home", Crew: filepath.Join(dir, "notebook", "home", "crew.yaml"), Relay: "notebook"}}
	})

	rw := &relayWorld{world: w, home: w.s.crews["notebook/home"]}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	w.s.relay = newRelayHub(w.s.relayNodes(), w.s.logf)
	if err := w.s.relay.listen(ctx, w.s.relaySock()); err != nil {
		t.Fatal(err)
	}

	return rw
}

// connect starts the relayed machine's side, as node, serving the crew files crews, and waits until the hub has it.
func (rw *relayWorld) connect(node string, crews ...string) {
	rw.t.Helper()

	c, err := net.Dial("unix", rw.s.relaySock())
	if err != nil {
		rw.t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	rw.cancel = func() { cancel(); _ = c.Close() }
	rw.t.Cleanup(rw.cancel)

	done := make(chan error, 1)
	rw.done = done

	conf := RelayConfig{Node: node, SSH: []string{"ssh"}, Name: "telegram", Crews: crews}

	go func() { done <- relaySession(ctx, conf, c, c, rw.run.run, newRelayMemo()) }()

	rw.waitFor(func() bool { return rw.s.relay.connected(node) })
}

func (rw *relayWorld) waitFor(ok func() bool) {
	rw.t.Helper()

	for range 200 {
		if ok() {
			return
		}

		time.Sleep(10 * time.Millisecond)
	}

	rw.t.Fatal("waited in vain")
}

func TestARelayedCrewIsServedLikeOneOverSSH(t *testing.T) {
	rw := newRelayWorld(t)
	rw.connect("notebook", rw.home.Crew)

	// A decide of the notebook crew: its plugin keeps it in the spool there; the hub fetches it over the relay and sends its card.
	rw.tell(rw.home, rw.ask(rw.home, "A-3", "decide", "", "Lisbon", "Porto"))

	if err := rw.s.fetch(context.Background(), rw.home); err != nil {
		t.Fatal(err)
	}

	rw.s.pass(context.Background())

	if len(rw.bot.sent) != 1 || !strings.Contains(rw.bot.sent[0].HTML, "home · A-3") {
		t.Fatalf("sent %v", rw.bot.sent)
	}

	if n := len(rw.spool(rw.home)); n != 0 {
		t.Fatalf("the hub kept %d files of it", n)
	}

	if names, _ := spoolList(spoolDir(rw.home.Crew, "telegram")); len(names) != 0 {
		t.Fatalf("not acked there: %v", names)
	}

	// The press: the answer runs on the notebook, checked there again.
	rw.press(rw.home, "A-3", 101, "2")

	got := rw.run.answered()
	if len(got) != 1 || !slices.Equal(got[0], []string{"zmina", "--crew", rw.home.Crew, "todo", "answer", "--by", "telegram", "--", "A-3", "Porto"}) {
		t.Fatalf("answers %q", got)
	}

	if c, _ := rw.card(rw.home, "A-3"); c.Closed == nil {
		t.Fatal("the card is open")
	}

	// /status and /d reach it too.
	rw.run.ls[rw.home.Crew] = lsJSON(rw.world)
	n := len(rw.bot.sent)
	rw.say("/status home")

	if got := rw.sentSince(n); !strings.Contains(got, "<b>home</b> · поднято 2 из 3") {
		t.Fatalf("/status home: %s", got)
	}

	rw.say("/d notebook/home check the backup")

	if s := rw.sends(); len(s) != 1 || s[0][2] != rw.home.Crew || s[0][7] != "check the backup" {
		t.Fatalf("sends %q", s)
	}
}

// The notebook asleep: its crew waits, and says so; the crews of the server go on.
func TestARelayedMachineAsleepHoldsOnlyItsOwnCrews(t *testing.T) {
	rw := newRelayWorld(t)

	rw.tell(rw.site, rw.ask(rw.site, "A-1", "decide", "", "yes", "no"))
	rw.tell(rw.home, rw.ask(rw.home, "A-2", "decide", "", "yes", "no"))

	if err := rw.s.fetch(context.Background(), rw.home); err == nil || !strings.Contains(err.Error(), "нет связи с notebook") {
		t.Fatalf("fetch of a machine asleep: %v", err)
	}

	rw.pass()

	if len(rw.bot.sent) != 1 || !strings.Contains(rw.bot.sent[0].HTML, "site · A-1") {
		t.Fatalf("sent %v", rw.bot.sent)
	}

	rw.run.ls[rw.acme.Crew] = lsJSON(rw.world)
	rw.run.ls[rw.site.Crew] = lsJSON(rw.world)
	n := len(rw.bot.sent)
	rw.say("/status")

	got := rw.sentSince(n)
	if !strings.Contains(got, "<b>home</b> · нет ответа: нет связи с notebook") || !strings.Contains(got, "<b>site</b> · поднято 2") {
		t.Fatalf("/status: %s", got)
	}

	n = len(rw.bot.sent)
	rw.say("/d home hello")

	if got := rw.sentSince(n); !strings.Contains(got, "home: не передано: нет связи с notebook") {
		t.Fatalf("/d: %s", got)
	}

	// It wakes: what waited there comes.
	rw.connect("notebook", rw.home.Crew)

	if err := rw.s.fetch(context.Background(), rw.home); err != nil {
		t.Fatal(err)
	}

	rw.s.pass(context.Background())

	if len(rw.bot.sent) != n+2 || !strings.Contains(rw.bot.sent[n+1].HTML, "home · A-2") {
		t.Fatalf("sent %v", rw.sentSince(n))
	}
}

// A press on a card of a machine that went to sleep since is refused and the card stays open.
func TestAPressForAMachineAsleepIsRefused(t *testing.T) {
	rw := newRelayWorld(t)
	rw.connect("notebook", rw.home.Crew)
	rw.tell(rw.home, rw.ask(rw.home, "A-3", "decide", "", "yes", "no"))

	if err := rw.s.fetch(context.Background(), rw.home); err != nil {
		t.Fatal(err)
	}

	rw.s.pass(context.Background())
	rw.cancel()
	rw.waitFor(func() bool { return !rw.s.relay.connected("notebook") })

	rw.press(rw.home, "A-3", 101, "1")

	if len(rw.bot.answers) != 1 || !strings.Contains(rw.bot.answers[0], "Не принято: нет связи с notebook") {
		t.Fatalf("answers %v", rw.bot.answers)
	}

	if c, _ := rw.card(rw.home, "A-3"); c.Closed != nil {
		t.Fatal("closed")
	}
}

// The relayed side serves only the crews of its own config, only remoteMain's ops, only under its plugin's name, and an
// answer's argv is checked there again.
func TestTheRelayedSideRunsOnlyWhatItsConfigAllows(t *testing.T) {
	rw := newRelayWorld(t)
	rw.connect("notebook", rw.home.Crew)

	for _, c := range []struct {
		req  relayReq
		want string
	}{
		{relayReq{Crew: rw.acme.Crew, Name: "telegram", Op: "todo"}, "this crew is not relayed here"},
		{relayReq{Crew: rw.home.Crew + "/../crew.yaml", Name: "telegram", Op: "todo"}, "this crew is not relayed here"},
		{relayReq{Crew: rw.home.Crew, Name: "telegram", Op: "rm"}, "this op is not relayed"},
		{relayReq{Crew: rw.home.Crew, Name: "pager", Op: "todo"}, "this plugin's name is not the one relayed here"},
	} {
		if _, _, err := rw.s.relay.call(context.Background(), "notebook", c.req); err == nil || err.Error() != c.want {
			t.Fatalf("%+v: %v", c.req, err)
		}
	}

	in, _ := json.Marshal(map[string][]string{"argv": {"zmina", "--crew", rw.home.Crew, "task", "drop", "--by", "telegram", "--", "T-1"}})

	out, code, err := rw.s.relay.call(context.Background(), "notebook", relayReq{Crew: rw.home.Crew, Name: "telegram", Op: "answer", Stdin: in, Key: "answer:k"})
	if err != nil || code != 0 || !strings.Contains(string(out), `"ok":false`) {
		t.Fatalf("%s %d %v", out, code, err)
	}

	// A write with no key is not run at all: it could not be told from the same write again.
	if _, _, err := rw.s.relay.call(context.Background(), "notebook", relayReq{Crew: rw.home.Crew, Name: "telegram", Op: "d", Stdin: in}); err == nil ||
		!strings.Contains(err.Error(), "with no key") {
		t.Fatalf("a write with no key: %v", err)
	}

	if out, code, _ := rw.s.relay.call(context.Background(), "notebook", relayReq{Crew: rw.home.Crew, Name: "telegram", Op: "ack", Args: []string{"../../crew.yaml"}}); code == 0 {
		t.Fatalf("an ack of a path: %s", out)
	}

	if got := rw.run.answered(); len(got) != 0 {
		t.Fatalf("ran %q", got)
	}
}

// The hub takes a line only from a node its config names; a newer line of a node takes the place of the older.
func TestTheHubTakesOnlyItsNodes(t *testing.T) {
	rw := newRelayWorld(t)

	c, err := net.Dial("unix", rw.s.relaySock())
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = c.Close() }()

	_, _ = c.Write([]byte("Welcome to the box\n{\"hello\":\"other\",\"v\":1}\n"))

	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err == nil {
		t.Fatal("the line of a node not in the config stays open")
	}

	if rw.s.relay.connected("other") {
		t.Fatal("other is connected")
	}

	rw.connect("notebook", rw.home.Crew)
	first := rw.done
	rw.connect("notebook", rw.home.Crew)

	select {
	case err := <-first:
		_ = err // the line ended: how is not the point
	case <-time.After(5 * time.Second):
		t.Fatalf("the older line of notebook is still open: %s", rw.logbuf)
	}

	if _, _, err := rw.s.relay.call(context.Background(), "notebook", relayReq{Crew: rw.home.Crew, Name: "telegram", Op: "fetch"}); err != nil {
		t.Fatal(err)
	}
}

// relay-pipe joins its stdin and stdout to the hub's socket, and ends when the line does.
func TestRelayPipeJoinsTheSessionToTheHub(t *testing.T) {
	rw := newRelayWorld(t)

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()

	go func() { _ = relayPipe(rw.s.relaySock(), inR, outW); _ = outW.Close() }()

	conf := RelayConfig{Node: "notebook", SSH: []string{"ssh"}, Name: "telegram", Crews: []string{rw.home.Crew}}

	done := make(chan error, 1)

	go func() { done <- relaySession(context.Background(), conf, outR, inW, rw.run.run, newRelayMemo()) }()

	rw.waitFor(func() bool { return rw.s.relay.connected("notebook") })

	rw.run.todo[rw.home.Crew] = todoJSON(item{"A-9", "Over the pipe", false, rw.clock})

	if l := strings.Join(rw.s.todoList(context.Background(), []string{"notebook/home"}), "\n"); !strings.Contains(l, "home·A-9  Over the pipe") {
		t.Fatalf("/todo %s", l)
	}

	_ = inW.Close()

	select {
	case err := <-done:
		_ = err
	case <-time.After(5 * time.Second):
		t.Fatal("the session did not end")
	}
}

// Whatever the relay brings goes through the checks of what ssh brings: a file whose bytes are not its name's sum is
// quarantined, not taken.
func TestWhatTheRelayBringsIsCheckedAsWhatSSHBrings(t *testing.T) {
	rw := newRelayWorld(t)
	rw.connect("notebook", rw.home.Crew)

	ev := rw.ask(rw.home, "A-4", "decide", "", "yes", "no")
	rw.tell(rw.home, ev)

	dir := spoolDir(rw.home.Crew, "telegram")
	names, _ := spoolList(dir)

	forged := bytes.Replace(ev.Line(), []byte("Pick a region"), []byte("Pick a regiom"), 1)
	if err := os.WriteFile(filepath.Join(dir, names[0]), forged, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := rw.s.fetch(context.Background(), rw.home); err != nil {
		t.Fatal(err)
	}

	rw.s.pass(context.Background())

	if len(rw.bot.sent) != 0 {
		t.Fatalf("sent %v", rw.bot.sent)
	}

	if !strings.Contains(rw.logbuf.String(), "не то, что названо в имени файла") {
		t.Fatalf("log %s", rw.logbuf)
	}
}

func TestRelayConfigIsCheckedWhole(t *testing.T) {
	dir := t.TempDir()

	for _, c := range []struct{ body, want string }{
		{`{"node":"notebook","ssh":["ssh","hub"],"crews":["/a/crew.yaml"]}`, ""},
		{`{"node":"Notebook","ssh":["ssh"],"crews":["/a/crew.yaml"]}`, "node"},
		{`{"node":"notebook","ssh":[],"crews":["/a/crew.yaml"]}`, "ssh"},
		{`{"node":"notebook","ssh":["ssh"],"crews":["a/crew.yaml"]}`, "clean absolute"},
		{`{"node":"notebook","ssh":["ssh"],"crews":["/a/../crew.yaml"]}`, "clean absolute"},
		{`{"node":"notebook","ssh":["ssh"],"crews":[]}`, "at least one"},
		{`{"node":"notebook","ssh":["ssh"],"crews":["/a"],"extra":1}`, "unknown field"},
	} {
		p := filepath.Join(dir, "relay.json")
		if err := os.WriteFile(p, []byte(c.body), 0o600); err != nil {
			t.Fatal(err)
		}

		_, err := readRelayConfig(p)
		if (c.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Fatalf("%s: %v", c.body, err)
		}
	}
}

func TestACrewIsReachedOneWayAndByWordsAShellTakesWhole(t *testing.T) {
	base := Config{OwnerID: 1, TokenFile: "/t"}

	for _, c := range []struct {
		cc   CrewConf
		want string
	}{
		{CrewConf{Label: "notebook/a", Crew: "/a/crew.yaml", Relay: "notebook"}, ""},
		{CrewConf{Label: "box/a", Crew: "/srv/a/crew.yaml", SSH: []string{"sudo", "-n", "-iu", "a"}}, ""},
		{CrewConf{Label: "notebook/a", Crew: "/a/crew.yaml", Relay: "notebook", SSH: []string{"ssh", "x"}}, "relay or ssh"},
		{CrewConf{Label: "notebook/a", Crew: "/a/crew.yaml", Relay: "Note Book"}, "a node's name"},
		{CrewConf{Label: "box/a", Crew: "/srv/a b/crew.yaml", SSH: []string{"ssh", "box"}}, "as a shell there takes it whole"},
		{CrewConf{Label: "box/a", Crew: "/srv/$(id)/crew.yaml", SSH: []string{"ssh", "box"}}, "as a shell there takes it whole"},
		{CrewConf{Label: "box/a", Crew: "/srv/a/crew.yaml", SSH: []string{"ssh", "box"}, Bin: "/opt/z;id"}, "as a shell there takes it whole"},
		{CrewConf{Label: "here/a", Crew: "/srv/a b/crew.yaml"}, ""}, // run here: no shell
	} {
		c2 := base
		c2.Crews = []CrewConf{c.cc}

		_, err := prepare(c2, "/")
		if (c.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Fatalf("%+v: %v", c.cc, err)
		}
	}
}

// check --reach asks every crew once, waiting for a relayed machine; with a hub running it says so and asks nothing.
func TestCheckReachAsksEveryCrew(t *testing.T) {
	state, err := os.MkdirTemp("/tmp", "zg")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = os.RemoveAll(state) })

	w := newWorldWith(t, state, func(dir string) []CrewConf {
		return []CrewConf{{Label: "notebook/home", Crew: filepath.Join(dir, "notebook", "home", "crew.yaml"), Relay: "notebook"}}
	})
	w.run.ls[w.acme.Crew] = lsJSON(w)
	w.run.ls[w.site.Crew] = lsJSON(w)

	var out bytes.Buffer

	err = checkReach(context.Background(), w.s.hub, w.run.run, &out, 300*time.Millisecond)
	if err == nil || !strings.Contains(out.String(), "laptop/acme") || !strings.Contains(out.String(), "notebook/home        FAIL  нет связи с notebook") {
		t.Fatalf("%v\n%s", err, out.String())
	}

	if !strings.Contains(out.String(), "ok    2 of 3 up; ticker: beat 5s ago") {
		t.Fatalf("%s", out.String())
	}

	unlock, err := lockFile(filepath.Join(state, "hub.lock"))
	if err != nil {
		t.Fatal(err)
	}

	defer unlock()

	if err := checkReach(context.Background(), w.s.hub, w.run.run, io.Discard, time.Millisecond); err == nil || !strings.Contains(err.Error(), "a hub runs") {
		t.Fatalf("with a hub running: %v", err)
	}
}
