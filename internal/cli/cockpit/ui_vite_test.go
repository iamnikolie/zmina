package cockpit

import (
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTheViteAddressStaysOnThisMachine(t *testing.T) {
	for _, ok := range []string{"http://127.0.0.1:5173", "http://localhost:5173/", "http://[::1]:5173"} {
		_, err := uiViteTarget(ok)
		assert.NoError(t, err, ok)
	}

	for _, bad := range []string{"", "127.0.0.1:5173", "https://127.0.0.1:5173", "http://example.com", "http://box.lan:5173"} {
		_, err := uiViteTarget(bad)
		assert.Error(t, err, bad)
	}
}

func TestViteServesTheBoardPageAndNothingElse(t *testing.T) {
	var seen *http.Request

	vite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r
		_, _ = io.WriteString(w, "vite "+r.URL.Path)
	}))
	t.Cleanup(vite.Close)

	target, err := url.Parse(vite.URL)
	require.NoError(t, err)

	files := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "built "+r.URL.Path) })
	h := uiVite(target, files)

	call := func(path string) string {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Host = "127.0.0.1:7517"
		r.AddCookie(&http.Cookie{Name: uiCookie, Value: "signed-in"})
		r.Header.Set("Authorization", "Bearer s3cret")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)

		return w.Body.String()
	}

	for _, p := range []string{"/", "/index.html", "/@vite/client", "/src/main.tsx", "/node_modules/.vite/deps/react.js"} {
		seen = nil
		require.Equal(t, "vite "+p, call(p))
		require.NotNil(t, seen)
		assert.Empty(t, seen.Header.Get("Cookie"), "the sign-in stays with zmina")
		assert.Empty(t, seen.Header.Get("Authorization"))
		assert.Equal(t, target.Host, seen.Host)
	}

	for _, p := range []string{"/chat.html", "/vendor/xterm.js", "/assets/mark.svg"} {
		assert.Equal(t, "built "+p, call(p))
	}

	// Vite not running: the page built in.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	gone := &url.URL{Scheme: "http", Host: ln.Addr().String()}
	require.NoError(t, ln.Close())

	w := httptest.NewRecorder()
	uiVite(gone, files).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.Equal(t, "built /", w.Body.String())
}

func TestViteKeepsThePolicyAndAllowsOnlyItsPreamble(t *testing.T) {
	const pre = "import x from '/@react-refresh'"

	vite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<html><script type="module">`+pre+`</script><script type="module" src="/src/main.tsx"></script></html>`)

			return
		}

		w.Header().Set("Content-Type", "text/javascript")
		_, _ = io.WriteString(w, "export {}")
	}))
	t.Cleanup(vite.Close)

	target, err := url.Parse(vite.URL)
	require.NoError(t, err)

	const policy = "default-src 'self'; frame-ancestors 'none'"
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", policy)
		uiVite(target, http.NotFoundHandler()).ServeHTTP(w, r)
	})

	call := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))

		return w
	}

	page := call("/")
	sum := sha256.Sum256([]byte(pre))
	require.Equal(t, []string{policy + "; script-src 'self' 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"},
		page.Result().Header.Values("Content-Security-Policy"), "one policy, the preamble's hash added")
	assert.Contains(t, page.Body.String(), pre)

	assert.Equal(t, []string{policy}, call("/src/main.tsx").Result().Header.Values("Content-Security-Policy"))
}
