package cmd

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/tmux"
)

// uiHome makes a home with two crews: the default one and ~/.zmina/ops, each with its own tmux server name.
func uiHome(t *testing.T) string {
	t.Helper()

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ZMINA_CREW", "")
	t.Setenv("ZMINA_ROLE", "")

	n := time.Now().UnixNano() % 1_000_000_000
	for _, c := range []struct{ dir, name string }{{".zmina", fmt.Sprintf("uid%d", n)}, {".zmina/ops", fmt.Sprintf("uio%d", n)}} {
		t.Cleanup(func() { tmux.KillServer("zmina-" + c.name) }) // a test that starts the crew's tmux leaves no socket
		dir := filepath.Join(home, c.dir)
		require.NoError(t, os.MkdirAll(dir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "crew.yaml"), []byte(fmt.Sprintf(
			"name: %s\nnamespace: %s\ndir: %s\nroles:\n  dispatcher:\n  dev:\n", c.name, filepath.Join(dir, "ns"), home)),
			0o600))
	}

	return home
}

func uiServer(t *testing.T, loopback bool, token string) (*httptest.Server, *app) {
	t.Helper()

	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard}, uiSessions: testSessions(t)}
	srv := httptest.NewUnstartedServer(nil)
	srv.Config.Handler = a.uiHandler(srv.Listener.Addr().String(), loopback, token)
	srv.Start()
	t.Cleanup(srv.Close)

	return srv, a
}

func TestUISnapshotShowsEveryCrew(t *testing.T) {
	uiHome(t)

	_, _, err := zm(t, crewPathOf(t, "default"), "todo", "add", "--rec", "yes", "ship v2?")
	require.NoError(t, err)
	_, _, err = zm(t, crewPathOf(t, "ops"), "todo", "add", "--blocks", "dev", "rotate the key")
	require.NoError(t, err)

	srv, _ := uiServer(t, true, "")

	resp, err := http.Get(srv.URL + "/api/state")
	require.NoError(t, err)

	defer func() { _ = resp.Body.Close() }()

	var snap board.Snapshot
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&snap))
	require.Len(t, snap.Crews, 2)
	assert.ElementsMatch(t, []string{"default", "ops"}, []string{snap.Crews[0].Key, snap.Crews[1].Key})
	require.Len(t, snap.Todo, 2)
	assert.Equal(t, "ops", snap.Todo[0].Crew, "blocking first, across crews")
	assert.Equal(t, "default", snap.Todo[1].Crew)
	assert.Len(t, snap.Crews[0].Roles, 2)
}

// The page groups its map by the organization a crew file names: it reaches /api/state as written, and a crew that
// names none says none.
func TestUISnapshotCarriesTheOrganizationACrewNames(t *testing.T) {
	uiHome(t)

	f, err := os.OpenFile(crewPathOf(t, "ops"), os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f.WriteString("org: acme\n")
	require.NoError(t, err)
	require.NoError(t, f.Close())

	srv, _ := uiServer(t, true, "")

	resp, err := http.Get(srv.URL + "/api/state")
	require.NoError(t, err)

	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	var snap board.Snapshot
	require.NoError(t, json.Unmarshal(raw, &snap))

	orgs := map[string]string{}
	for _, c := range snap.Crews {
		orgs[c.Key] = c.Org
	}

	assert.Equal(t, map[string]string{"default": "", "ops": "acme"}, orgs)
	assert.Contains(t, string(raw), `"org":"acme"`, "under the name the page reads")
}

func TestUIWorkLeadsWithWhatNeedsTheOwner(t *testing.T) {
	uiHome(t)

	ops := crewPathOf(t, "ops")
	f, err := os.OpenFile(ops, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f.WriteString("projects:\n  site:\n    tint: p4\n")
	require.NoError(t, err)
	require.NoError(t, f.Close())

	_, _, err = zm(t, ops, "task", "new", "dev", "--title", "Landing — rework", "--project", "site", "--url",
		"https://example.com", "rework the landing for clients")
	require.NoError(t, err)
	_, _, err = zm(t, ops, "task", "new", "dev", "fix the login")
	require.NoError(t, err)
	_, _, err = zm(t, ops, "task", "set", "T-1", "--note", "hero and pricing done · left: copy")
	require.NoError(t, err)
	_, _, err = zm(t, ops, "todo", "add", "--task", "T-1", "--rec", "EN first", "which language first?")
	require.NoError(t, err)

	srv, _ := uiServer(t, true, "")

	resp, err := http.Get(srv.URL + "/api/state")
	require.NoError(t, err)

	defer func() { _ = resp.Body.Close() }()

	var snap board.Snapshot
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&snap))
	require.Len(t, snap.Work, 2)

	w := snap.Work[0]
	assert.Equal(t, "T-1", w.ID, "the work that needs the owner first")
	assert.Equal(t, "Landing — rework", w.Title)
	assert.Equal(t, "site", w.Project)
	assert.Equal(t, "https://example.com", w.URL)
	assert.Equal(t, "rework the landing for clients", w.Why)
	require.NotNil(t, w.Milestone)
	assert.Equal(t, "hero and pricing done · left: copy", w.Milestone.Text)
	require.NotNil(t, w.Needs)
	assert.Equal(t, "A-1", w.Needs.ID)
	assert.Equal(t, "fix the login", snap.Work[1].Title, "no title: the asked text")

	assert.Equal(t, board.LaneGo, w.Lane, "open work goes, though an ask is about it")
	assert.Equal(t, "site", w.Needs.Project, "the ask takes its task's project")
	assert.False(t, w.Needs.Holds, "an ask about open work holds nothing")
	assert.Equal(t, map[string]string{"site": "p4"}, snap.Tints, "the crew file pins the tint")

	require.NotEmpty(t, snap.Log)
	assert.Equal(t, "asked", snap.Log[0].Event.Event, "newest first")
	assert.Equal(t, "site", snap.Log[0].Project, "the event's task's project")
}

func crewPathOf(t *testing.T, key string) string {
	t.Helper()

	for _, c := range cli.LocalCrews("") {
		if c.Key == key {
			return c.Path
		}
	}

	t.Fatalf("no crew %s", key)

	return ""
}

func TestUIAnswerGoesToItsOwnCrew(t *testing.T) {
	uiHome(t)

	_, _, err := zm(t, crewPathOf(t, "ops"), "todo", "add", "--rec", "B", "pick A or B")
	require.NoError(t, err)

	srv, _ := uiServer(t, true, "")

	post := func(body string, header bool) *http.Response {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/todo", strings.NewReader(body))
		if header {
			req.Header.Set("X-Zmina", "1")
		}

		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()

		return resp
	}

	assert.Equal(t, http.StatusForbidden, post(`{"crew":"ops","id":"A-1","action":"yes"}`, false).StatusCode,
		"a write without X-Zmina is refused")
	assert.Equal(t, http.StatusConflict, post(`{"crew":"default","id":"A-1","action":"yes"}`, true).StatusCode,
		"the default crew has no A-1")
	assert.Equal(t, http.StatusConflict, post(`{"crew":"../x","id":"A-1","action":"yes"}`, true).StatusCode)
	assert.Equal(t, http.StatusBadRequest, post(`{"crew":"ops","id":"A-1","action":"keys"}`, true).StatusCode)
	assert.Equal(t, http.StatusConflict, post(`{"crew":"ops","id":"A-1","action":"yes","text":"A"}`, true).StatusCode, "a stale recommendation stays open")
	assert.Equal(t, http.StatusOK, post(`{"crew":"ops","id":"A-1","action":"yes","text":"B"}`, true).StatusCode)

	out, _, err := zm(t, crewPathOf(t, "ops"), "queue", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "ui: A-1 · yes: B — pick A or B")

	out, _, err = zm(t, crewPathOf(t, "default"), "queue", "ls")
	require.NoError(t, err)
	assert.NotContains(t, out, "A-1", "nothing reaches another crew's dispatcher")
}

func TestUIGuard(t *testing.T) {
	uiHome(t)

	srv, _ := uiServer(t, true, "")

	get := func(url, host string) int {
		req, _ := http.NewRequest(http.MethodGet, url, nil)
		if host != "" {
			req.Host = host
		}

		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()

		return resp.StatusCode
	}

	assert.Equal(t, http.StatusOK, get(srv.URL+"/", ""))
	assert.Equal(t, http.StatusOK, get(srv.URL+"/api/ping", ""))
	assert.Equal(t, http.StatusForbidden, get(srv.URL+"/api/state", "attacker.example"), "DNS rebinding")

	tok, _ := uiServer(t, false, "s3cret")
	assert.Equal(t, http.StatusUnauthorized, get(tok.URL+"/api/state", "lan.example"))
	assert.Equal(t, http.StatusUnauthorized, get(tok.URL+"/api/state?token=s3cret", "lan.example"),
		"?token= signs a browser in on a page only")

	resp, err := noRedirect().Get(tok.URL + "/?token=s3cret")
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusSeeOther, resp.StatusCode)
	assert.Equal(t, "/", resp.Header.Get("Location"), "the token leaves the address")

	var cookie *http.Cookie

	for _, c := range resp.Cookies() {
		if c.Name == uiCookie {
			cookie = c
		}
	}

	require.NotNil(t, cookie, "the browser is given a cookie")
	assert.NotEqual(t, "s3cret", cookie.Value, "a session id, never the token")

	call := func(mod func(*http.Request)) int {
		req, _ := http.NewRequest(http.MethodGet, tok.URL+"/api/state", nil)
		mod(req)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()

		return resp.StatusCode
	}

	assert.Equal(t, http.StatusOK, call(func(r *http.Request) { r.AddCookie(cookie) }))
	assert.Equal(t, http.StatusOK, call(func(r *http.Request) { r.Header.Set("Authorization", "Bearer s3cret") }),
		"a script presents the token itself")
	assert.Equal(t, http.StatusUnauthorized, call(func(r *http.Request) { r.Header.Set("Authorization", "Bearer s3cre") }))
	assert.Equal(t, http.StatusUnauthorized, call(func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: uiCookie, Value: "s3cret"})
	}), "a cookie that carries the token, as an earlier cockpit set it, signs nobody in")
}

// TestUISnapshotCarriesTheVersionThatServesIt: the page compares it with the one it was loaded with and says when an
// update came (the new-version notice).
func TestUISnapshotCarriesTheVersionThatServesIt(t *testing.T) {
	uiHome(t)

	was := version
	version = "v-example"

	t.Cleanup(func() { version = was })

	srv, _ := uiServer(t, true, "")

	resp, err := http.Get(srv.URL + "/api/state")
	require.NoError(t, err)

	defer func() { _ = resp.Body.Close() }()

	var snap board.Snapshot
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&snap))
	assert.Equal(t, "v-example", snap.Version)
}

func TestUIRefusesAnOpenBindWithoutAToken(t *testing.T) {
	uiHome(t)

	var out, errb bytes.Buffer

	root := NewRoot(&out, &errb)
	root.SetArgs([]string{"ui", "--addr", "0.0.0.0:0", "--no-open"})
	require.ErrorContains(t, root.Execute(), "needs --token")
}

func TestRoleIcon(t *testing.T) {
	for role, want := range map[string]string{"dispatcher": "dispatcher", "dev": "developer", "dev2#3": "developer", "zmina-dev": "developer",
		"reviewer": "reviewer", "designer": "designer", "scribe": "generic"} {
		assert.Equal(t, want, board.RoleIcon(role), role)
	}
}

func TestUITaskIDIsNeverAPath(t *testing.T) {
	home := uiHome(t)
	require.NoError(t, os.WriteFile(filepath.Join(home, "secret.json"), []byte(`{"id":"../../secret"}`), 0o600))

	srv, _ := uiServer(t, true, "")

	for _, id := range []string{"../../secret", "T-1/../../../secret", "%2e%2e%2fsecret"} {
		resp, err := http.Get(srv.URL + "/api/task?crew=default&id=" + id)
		require.NoError(t, err)
		_ = resp.Body.Close()
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, id)
	}

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/todo",
		strings.NewReader(`{"crew":"default","id":"A-../../../secret","action":"done"}`))
	req.Header.Set("X-Zmina", "1")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusConflict, resp.StatusCode)
}

func TestUIBrowserLanguage(t *testing.T) {
	uiHome(t)

	srv, _ := uiServer(t, true, "")

	body := func(path string) string {
		resp, err := http.Get(srv.URL + path)
		require.NoError(t, err)

		defer func() { _ = resp.Body.Close() }()

		b, err := io.ReadAll(resp.Body)
		require.NoError(t, err)

		return string(b)
	}

	page, js := body("/"), body("/app/board.js")
	require.Contains(t, page, `src="./app/board.js"`, "the cockpit opens on the board")
	require.Contains(t, js, "api/board/stream")
	require.Contains(t, body("/board.html"), "location.replace", "the board's old address leads to it")
	assert.NotContains(t, page, `id="langs"`, "the header has no language switch")
	assert.NotContains(t, js, `get("lang")`, "no ?lang= override")
	assert.NotContains(t, js, `getItem("zmina.lang")`, "a remembered language is not read")
	assert.Contains(t, page, `lang="en"`, "English is the default")
	assert.Contains(t, js, "zmina.ui.lang", "UI language is browser-local")
	assert.Contains(t, js, "Interface language")
	assert.NotContains(t, body("/api/state"), `"lang"`)

	_, _, err := zm(t, "", "ui", "--lang", "ru", "--no-open")
	require.ErrorContains(t, err, "unknown flag: --lang")
}

func TestUILanes(t *testing.T) {
	uiHome(t)

	ops := crewPathOf(t, "ops")
	for _, args := range [][]string{
		{"task", "new", "dev", "--title", "close the month", "month close"},
		{"task", "set", "T-1", "waiting", "--on", "alex", "--note", "asked about the spec"},
		{"task", "new", "dev", "--title", "landing", "build the landing"},
		{"task", "set", "T-2", "waiting", "--on", "dispatcher"},
		{"task", "new", "dev", "--title", "pick a name", "name the product"},
		{"task", "set", "T-3", "waiting", "--note", "three names ready"},
		{"todo", "add", "--project", "infra", "--blocks", "dev", "--rec", "yes", "rotate the key?"},
	} {
		_, _, err := zm(t, ops, args...)
		require.NoError(t, err, args)
	}

	_, _, err := zm(t, ops, "task", "set", "T-1", "open", "--on", "x")
	require.Error(t, err, "--on goes with waiting")

	srv, _ := uiServer(t, true, "")

	resp, err := http.Get(srv.URL + "/api/state")
	require.NoError(t, err)

	defer func() { _ = resp.Body.Close() }()

	var snap board.Snapshot
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&snap))

	lanes := map[string]string{}
	for _, w := range snap.Work {
		lanes[w.ID] = w.Lane + " " + w.On
	}

	assert.Equal(t, map[string]string{"T-1": "others alex", "T-2": "go dispatcher", "T-3": "you "}, lanes)

	holds := map[string]bool{}
	for _, it := range snap.Todo {
		holds[it.ID] = it.Holds
	}

	assert.Equal(t, map[string]bool{"T-3": true, "A-1": true}, holds, "only the owner's: T-1 and T-2 wait on others")

	for _, it := range snap.Todo {
		if it.ID == "A-1" {
			assert.Equal(t, "infra", it.Project)
		}
	}
}

func TestUITakeBack(t *testing.T) {
	uiHome(t)

	ops := crewPathOf(t, "ops")
	for _, args := range [][]string{
		{"task", "new", "dev", "--title", "close the month", "month close"},
		{"task", "set", "T-1", "waiting", "--on", "alex"},
		{"task", "new", "dev", "--title", "landing", "build the landing"},
		{"task", "new", "dev", "--title", "pick a name", "name the product"},
		{"task", "set", "T-3", "waiting", "--note", "three names ready"},
		{"todo", "ignore", "T-3"},
	} {
		_, _, err := zm(t, ops, args...)
		require.NoError(t, err, args)
	}

	srv, _ := uiServer(t, true, "")

	post := func(id string) int {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/todo",
			strings.NewReader(`{"crew":"ops","id":"`+id+`","action":"mine"}`))
		req.Header.Set("X-Zmina", "1")

		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()

		return resp.StatusCode
	}

	assert.Equal(t, http.StatusConflict, post("T-2"), "an open task is not waiting: nothing to take back")
	assert.Equal(t, http.StatusConflict, post("T-9"))
	out, _, err := zm(t, ops, "todo", "ls")
	require.NoError(t, err)
	assert.NotContains(t, out, "T-1")
	assert.NotContains(t, out, "T-3")

	assert.Equal(t, http.StatusOK, post("T-1"), "waiting on a person")
	assert.Equal(t, http.StatusOK, post("t-3"), "set aside by the owner")

	out, _, err = zm(t, ops, "task", "show", "T-1", "--json")
	require.NoError(t, err)
	assert.Contains(t, out, `"state": "waiting"`)
	assert.NotContains(t, out, `"on":`, "it waits on the owner again")

	out, _, err = zm(t, ops, "todo", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "T-1", "back on the owner's todo")
	assert.Contains(t, out, "T-3")
}

func TestUICost(t *testing.T) {
	home := uiHome(t)
	crewFile := crewPathOf(t, "default")

	_, _, err := zm(t, crewFile, "task", "new", "dev", "fix", "the", "login")
	require.NoError(t, err)

	// The reply's time carries its fraction, as Claude Code's does: it is after the task's, whatever second the task began in.
	name := strings.TrimPrefix(strings.SplitN(string(mustRead(t, crewFile)), "\n", 2)[0], "name: ")
	proj := filepath.Join(home, ".zmina", "ns", "projects", "-work")
	require.NoError(t, os.MkdirAll(proj, 0o700))
	body := `{"type":"agent-name","agentName":"` + name + `-dev"}` + "\n" + `{"type":"assistant","timestamp":"` +
		time.Now().UTC().Format(time.RFC3339Nano) + `","cwd":"/work","message":{"id":"m1","model":"claude-opus-5-5",` +
		`"usage":{"input_tokens":0,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,` +
		`"output_tokens":100000}}}` + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(proj, "s1.jsonl"), []byte(body), 0o600))

	srv, _ := uiServer(t, true, "")

	var got board.Cost

	require.Eventually(t, func() bool {
		resp, err := http.Get(srv.URL + "/api/cost")
		require.NoError(t, err)

		defer func() { _ = resp.Body.Close() }()

		require.NoError(t, json.NewDecoder(resp.Body).Decode(&got))

		return got.Ready
	}, 5*time.Second, 50*time.Millisecond, "the first read runs in the background")

	assert.InDelta(t, 2, got.Today, 1e-9, "100k output at $20 a million")
	assert.InDelta(t, 2, got.Week, 1e-9)
	assert.InDelta(t, 2, got.Crews["default"].Today, 1e-9)
	assert.InDelta(t, 2, got.Roles["default/dev"], 1e-9)
	assert.InDelta(t, 2, got.Tasks["default/T-1"], 1e-9, "the role held the one task")
	assert.Equal(t, cost.Builtin().Date, got.Prices)

	resp, err := http.Get(srv.URL + "/api/task?crew=default&id=T-1")
	require.NoError(t, err)

	defer func() { _ = resp.Body.Close() }()

	var task struct{ Cost string }
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&task))
	assert.Equal(t, "$2.00 API-equivalent · 1 turns · opus-5.5 100% · by window", task.Cost)
}

func TestUIAlarms(t *testing.T) {
	uiHome(t)

	ops := crewPathOf(t, "ops")
	_, _, err := zm(t, ops, "later", "add", "the one-pager", "--until", "+3h")
	require.NoError(t, err)

	srv, a := uiServer(t, true, "")

	post := func(body string) (int, string) {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/alarm", strings.NewReader(body))
		req.Header.Set("X-Zmina", "1")

		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)

		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()

		return resp.StatusCode, string(raw)
	}

	code, body := post(`{"crew":"ops","action":"set","when":"+2h","text":"call the bank"}`)
	require.Equal(t, http.StatusOK, code, body)
	assert.Contains(t, body, "R-2 · you")

	code, _ = post(`{"crew":"ops","action":"set","when":"whenever","text":"x"}`)
	assert.Equal(t, http.StatusConflict, code)

	snap := a.uiSnapshot()
	require.Len(t, snap.Alarms, 2)
	assert.Equal(t, "R-2", snap.Alarms[0].ID, "soonest first")
	assert.Equal(t, "you", snap.Alarms[0].For)
	assert.Equal(t, "L-1", snap.Alarms[1].Later)

	code, body = post(`{"crew":"ops","id":"R-2","action":"move","when":"+5h"}`)
	require.Equal(t, http.StatusOK, code, body)
	assert.Equal(t, "R-1", a.uiSnapshot().Alarms[0].ID)

	code, _ = post(`{"crew":"ops","id":"R-1","action":"off"}`)
	require.Equal(t, http.StatusOK, code)

	// A parked item dealt with meanwhile: its alarm is not shown.
	_, _, err = zm(t, ops, "later", "drop", "L-1")
	require.NoError(t, err)
	snap = a.uiSnapshot()
	require.Len(t, snap.Alarms, 1)
	assert.Equal(t, "R-2", snap.Alarms[0].ID)
}

func TestUISessionCookieIsASessionNotTheToken(t *testing.T) {
	handler := testGuard(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }), "127.0.0.1:7518", true, "example-token-1234", "proxy.example")
	for _, tc := range []struct {
		name, remote, host, proto string
		tls, secure               bool
	}{
		{name: "plain HTTP", remote: "127.0.0.1:1234", host: "127.0.0.1:7518"},
		{name: "native TLS", remote: "192.0.2.1:1234", host: "127.0.0.1:7518", tls: true, secure: true},
		{name: "local HTTPS proxy", remote: "127.0.0.1:1234", host: "proxy.example", proto: "https", secure: true},
		{name: "untrusted forwarded header", remote: "192.0.2.1:1234", host: "proxy.example", proto: "https"},
		{name: "unconfigured proxy hostname", remote: "127.0.0.1:1234", host: "127.0.0.1:7518", proto: "https"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://"+tc.host+"/chat.html?token=example-token-1234", nil)
			req.RemoteAddr = tc.remote
			req.Header.Set("X-Forwarded-Proto", tc.proto)
			if tc.tls {
				req.TLS = &tls.ConnectionState{}
			}
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, req)
			require.Equal(t, http.StatusSeeOther, recorder.Code)
			require.Equal(t, "/chat.html", recorder.Header().Get("Location"), "the token leaves the address")
			cookies := recorder.Result().Cookies()
			require.Len(t, cookies, 1)
			cookie := cookies[0]
			require.Equal(t, uiCookie, cookie.Name)
			require.Len(t, cookie.Value, 64, "a 256-bit session id")
			require.NotContains(t, cookie.Value, "example-token")
			require.Equal(t, "/", cookie.Path)
			require.Equal(t, 90*24*60*60, cookie.MaxAge, "as long as a session may last at the most")
			require.WithinDuration(t, time.Now().Add(90*24*time.Hour), cookie.Expires, 2*time.Second)
			require.True(t, cookie.HttpOnly)
			require.Equal(t, http.SameSiteStrictMode, cookie.SameSite)
			require.Equal(t, tc.secure, cookie.Secure)

			// The session is what the server keeps alive: a page load with it sets no cookie.
			req = httptest.NewRequest(http.MethodGet, "http://"+tc.host+"/chat.html", nil)
			req.AddCookie(cookie)
			recorder = httptest.NewRecorder()
			handler.ServeHTTP(recorder, req)
			require.Equal(t, http.StatusOK, recorder.Code)
			require.Empty(t, recorder.Result().Cookies())
		})
	}
}

func TestUIMissingTokenReturnsUncachedHTMLHint(t *testing.T) {
	handler := testGuard(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("unauthenticated request reached app") }), "127.0.0.1:7518", true, "example-token-1234")
	for _, path := range []string{"/chat.html", "/chat.html?token=wrong"} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:7518"+path, nil))
		require.Equal(t, http.StatusUnauthorized, recorder.Code)
		require.Equal(t, "text/html; charset=utf-8", recorder.Header().Get("Content-Type"))
		require.Equal(t, "no-store", recorder.Header().Get("Cache-Control"))
		require.Empty(t, recorder.Header().Get("Content-Disposition"))
		require.Contains(t, recorder.Body.String(), "?token=")
		require.Contains(t, recorder.Body.String(), "once")
		require.NotContains(t, recorder.Body.String(), "example-token-1234")
		require.Empty(t, recorder.Result().Cookies())
	}
}
