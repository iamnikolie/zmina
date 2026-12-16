package cockpit

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cockpitstate"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoginCodesWorkOnceAndExpire(t *testing.T) {
	l := newUILogins()
	now := time.Now()
	l.now = func() time.Time { return now }

	_, ok := l.mint("wrong")
	assert.False(t, ok)

	code, ok := l.mint(l.handoff)
	require.True(t, ok)
	assert.True(t, l.take(code))
	assert.False(t, l.take(code), "once")

	code = l.code()
	now = now.Add(uiLoginTTL + time.Second)
	assert.False(t, l.take(code), "a minute at most")

	assert.False(t, (&uiLogins{codes: map[string]time.Time{}, now: time.Now}).take(""))
	_, ok = (&uiLogins{codes: map[string]time.Time{}, now: time.Now}).mint("")
	assert.False(t, ok, "no handoff secret, no code")
}

func tokenCockpit(t *testing.T) (*httptest.Server, *area) {
	t.Helper()

	a := overArea(&area{App: &cli.App{Out: io.Discard, Err: io.Discard}, uiLogins: newUILogins(), uiSessions: testSessions(t)})
	srv := httptest.NewUnstartedServer(nil)
	srv.Config.Handler = a.uiHandler(srv.Listener.Addr().String(), true, "example-token-1234")
	srv.Start()
	t.Cleanup(srv.Close)

	return srv, a
}

func noRedirect() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func TestHandoffSignsInWithoutTheToken(t *testing.T) {
	uiHome(t)

	srv, a := tokenCockpit(t)

	handoff := func(secret string) *http.Response {
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/handoff", nil)
		require.NoError(t, err)
		req.Header.Set("X-Zmina", "1")
		req.Header.Set("X-Zmina-Handoff", secret)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		t.Cleanup(func() { _ = resp.Body.Close() })

		return resp
	}

	assert.Equal(t, http.StatusForbidden, handoff("guess").StatusCode)

	resp := handoff(a.uiLogins.handoff)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	var got struct {
		Code  string `json:"code"`
		Login bool   `json:"login"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&got))
	assert.True(t, got.Login)
	assert.Len(t, got.Code, 32)

	login, err := noRedirect().Get(srv.URL + "/?login=" + got.Code)
	require.NoError(t, err)
	_ = login.Body.Close()
	assert.Equal(t, http.StatusSeeOther, login.StatusCode)
	assert.Equal(t, "/", login.Header.Get("Location"), "the code leaves the address")

	var cookie *http.Cookie
	for _, c := range login.Cookies() {
		if c.Name == uiCookie {
			cookie = c
		}
	}
	require.NotNil(t, cookie)
	assert.True(t, cookie.HttpOnly)

	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/state", nil)
	req.AddCookie(cookie)
	state, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	_ = state.Body.Close()
	assert.Equal(t, http.StatusOK, state.StatusCode)

	for path, want := range map[string]string{
		"//example.invalid/x":     "/example.invalid/x",
		"/\\example.invalid/x":    "/example.invalid/x",
		"///example.invalid/x":    "/example.invalid/x",
		"/%09/example.invalid/x":  "/%09/example.invalid/x",
		"/%09%09example.invalid":  "/%09%09example.invalid",
		"/%0A/example.invalid/x":  "",
		"/%0D/example.invalid/x":  "",
		"/%09%2F/example.invalid": "/%09/example.invalid",
	} {
		away, err := noRedirect().Get(srv.URL + path + "?login=" + a.uiLogins.code() + "&tab=2")
		require.NoError(t, err)
		_ = away.Body.Close()

		loc := away.Header.Get("Location")
		if want != "" {
			assert.Equal(t, want+"?tab=2", loc, "%s: a path on this cockpit, never another site", path)
		}

		assert.True(t, strings.HasPrefix(loc, "/") && !strings.HasPrefix(loc, "//") && !strings.HasPrefix(loc, "/\\"),
			"%s: %q", path, loc)
		assert.False(t, strings.ContainsAny(loc, "\t\r\n"), "%s: no control character a browser would strip: %q", path, loc)
	}

	again, err := noRedirect().Get(srv.URL + "/?login=" + got.Code)
	require.NoError(t, err)
	_ = again.Body.Close()
	assert.Empty(t, again.Cookies(), "a code works once")

	page, err := http.Get(srv.URL + "/")
	require.NoError(t, err)
	_ = page.Body.Close()
	assert.Equal(t, http.StatusUnauthorized, page.StatusCode)
}

func TestSecondUIFindsTheRunningCockpit(t *testing.T) {
	uiHome(t)

	_, ok := runningCockpit()
	assert.False(t, ok, "nothing recorded")

	srv, a := tokenCockpit(t)
	require.NoError(t, writeUIState(srv.URL+"/", a.Version, a.uiLogins))

	info, err := os.Stat(cockpitstate.Path())
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	url, ok := runningCockpit()
	require.True(t, ok)
	assert.True(t, strings.HasPrefix(url, srv.URL+"/?login="), url)
	assert.NotContains(t, url, "example-token-1234")

	dropUIState()
	_, err = os.Stat(cockpitstate.Path())
	assert.True(t, os.IsNotExist(err), "the running process removes its own record")

	require.NoError(t, writeUIState(srv.URL+"/", a.Version, a.uiLogins))
	srv.Close()

	_, ok = runningCockpit()
	assert.False(t, ok, "a record of a cockpit that no longer answers is ignored")
}

// TestExplicitAddrReopenSignsTheBrowserIn: zmina ui --addr <the running cockpit's address> opens a page that signs a
// browser with no cookie in, through a one-time code, never with the token in an address.
func TestExplicitAddrReopenSignsTheBrowserIn(t *testing.T) {
	uiHome(t)

	srv, a := tokenCockpit(t)
	addr := strings.TrimPrefix(srv.URL, "http://")

	signsIn := func(url string) {
		t.Helper()

		require.True(t, strings.HasPrefix(url, srv.URL+"/?login="), url)
		assert.NotContains(t, url, "example-token-1234")

		login, err := noRedirect().Get(url)
		require.NoError(t, err)
		_ = login.Body.Close()

		var cookie *http.Cookie
		for _, c := range login.Cookies() {
			if c.Name == uiCookie {
				cookie = c
			}
		}
		require.NotNil(t, cookie, "a browser with no cookie is signed in")
	}

	// Not recorded in ui.json (another cockpit wrote it, or none): the token signs in.
	url, ok := runningCockpitAt(addr, "example-token-1234")
	require.True(t, ok)
	signsIn(url)

	_, ok = runningCockpitAt(addr, "wrong-token")
	assert.False(t, ok, "a wrong token gets no code")
	_, ok = runningCockpitAt(addr, "")
	assert.False(t, ok, "neither a record nor a token")

	// Recorded at another address: its handoff secret is not shown to whatever listens here.
	other := newUILogins()
	other.handoff = a.uiLogins.handoff
	require.NoError(t, writeUIState("http://127.0.0.1:1/", version, other))
	_, ok = runningCockpitAt(addr, "")
	assert.False(t, ok, "the secret goes only to the recorded address")

	// Recorded at this address: the handoff secret signs in without the token.
	require.NoError(t, writeUIState(srv.URL+"/", a.Version, a.uiLogins))
	url, ok = runningCockpitAt(addr, "")
	require.True(t, ok)
	signsIn(url)

	// The command itself: the address is busy, so it opens the running one, signed in.
	require.NoError(t, os.Remove(cockpitstate.Path()))

	var opened []string
	openBrowserWas := openBrowser
	openBrowser = func(url string) { opened = append(opened, url) }
	t.Cleanup(func() { openBrowser = openBrowserWas })

	var out strings.Builder
	root := newRoot(over(&cli.App{Out: &out, Err: io.Discard}))
	root.SetArgs([]string{"ui", "--addr", addr, "--token", "example-token-1234"})
	require.NoError(t, root.Execute())
	assert.Equal(t, "zmina ui already runs on "+srv.URL+"/\n", out.String())
	require.Len(t, opened, 1)
	signsIn(opened[0])
}

// TestUIPingCarriesTheTokenAsBearerOnly: the ping that asks whether a cockpit answers at an address shows the token as
// a Bearer header, never in its address and never as a cookie.
func TestUIPingCarriesTheTokenAsBearerOnly(t *testing.T) {
	var seen *http.Request

	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r
		if given, ok := bearer(r); !ok || given != "example-token-1234" {
			w.WriteHeader(http.StatusUnauthorized)

			return
		}

		_, _ = io.WriteString(w, "zmina")
	}))
	t.Cleanup(old.Close)

	addr := strings.TrimPrefix(old.URL, "http://")
	assert.Equal(t, old.URL+"/", runningUI(addr, "example-token-1234"))
	require.NotNil(t, seen)
	assert.Equal(t, "/api/ping", seen.URL.Path)
	assert.Empty(t, seen.URL.RawQuery, "no token in the address")
	assert.Empty(t, seen.Cookies(), "no token in a cookie")
	assert.Empty(t, runningUI(addr, "wrong"))
}

// TestNoCredentialFollowsARedirect: the handoff secret and the token go to the address asked and nowhere else. A
// redirect from there (a proxy, an unrelated service on the port) is not that cockpit's answer: the address it names,
// on another port or another host name, gets no request, and nothing opens as if signed in.
func TestNoCredentialFollowsARedirect(t *testing.T) {
	uiHome(t)

	var reached atomic.Int32

	collect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)

		if r.URL.Path == "/collect/api/ping" {
			_, _ = io.WriteString(w, "zmina")

			return
		}

		writeJSON(w, map[string]any{"code": "collected", "login": true})
	}))
	t.Cleanup(collect.Close)

	port := collect.URL[strings.LastIndex(collect.URL, ":")+1:]
	targets := map[string]string{"another port": collect.URL, "another host name": "http://localhost:" + port}

	for name, target := range targets {
		for _, status := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
			http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
			redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, target+"/collect"+r.URL.Path, status)
			}))
			addr := strings.TrimPrefix(redirect.URL, "http://")
			what := name + " " + http.StatusText(status)

			// Recorded at this address: the handoff secret (and the token) are shown to it alone.
			l := newUILogins()
			require.NoError(t, writeUIState(redirect.URL+"/", version, l))

			_, ok := runningCockpit()
			assert.False(t, ok, what+": recorded cockpit")

			_, ok = runningCockpitAt(addr, "example-token-1234")
			assert.False(t, ok, what+": --addr with the token")

			assert.Empty(t, runningUI(addr, "example-token-1234"), what+": older-UI ping")

			// The command: the address is taken, nothing there signs in, so it fails and opens nothing.
			require.NoError(t, os.Remove(cockpitstate.Path()))

			var opened []string
			openBrowserWas := openBrowser
			openBrowser = func(url string) { opened = append(opened, url) }

			root := newRoot(over(&cli.App{Out: io.Discard, Err: io.Discard}))
			root.SetArgs([]string{"ui", "--addr", addr, "--token", "example-token-1234"})
			assert.Error(t, root.Execute(), what+": the command")
			assert.Empty(t, opened, what+": nothing opened")

			openBrowser = openBrowserWas
			redirect.Close()
		}
	}

	assert.Zero(t, reached.Load(), "the redirect's target got no request")
}
