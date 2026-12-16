package cockpit

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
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
)

func uiServer(t *testing.T, loopback bool, token string) (*httptest.Server, *area) {
	t.Helper()

	a := overArea(&area{App: &cli.App{Out: io.Discard, Err: io.Discard}, uiSessions: testSessions(t)})
	srv := httptest.NewUnstartedServer(nil)
	srv.Config.Handler = a.uiHandler(srv.Listener.Addr().String(), loopback, token)
	srv.Start()
	t.Cleanup(srv.Close)

	return srv, a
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

	root := newRoot(over(&cli.App{Out: &out, Err: &errb}))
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
