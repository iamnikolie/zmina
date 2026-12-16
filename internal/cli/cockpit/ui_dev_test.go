package cockpit

import (
	"github.com/iamnikolie/zmina/internal/cli"

	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type editOnBoot struct {
	*httptest.ResponseRecorder
	edit func()
}

func (w *editOnBoot) Flush() {
	w.ResponseRecorder.Flush()
	if w.edit != nil {
		w.edit()
		w.edit = nil
	}
}

// An editor can save a file as soon as the browser receives the boot event.
func TestUIDevReportsAnEditAtBoot(t *testing.T) {
	dir := t.TempDir()
	mux := http.NewServeMux()
	uiDevRoutes(mux, dir)

	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 3*uiDevPoll)
		defer cancel()
		w := &editOnBoot{ResponseRecorder: httptest.NewRecorder(), edit: func() {
			require.NoError(t, os.WriteFile(filepath.Join(dir, "map.css"), []byte("p{}"), 0o600))
		}}
		mux.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/dev", nil))
		assert.Contains(t, w.Body.String(), "event: change\ndata: map.css\n")
	})
}

func TestUIDevServesThePageFromDiskWithTheReloadScript(t *testing.T) {
	uiHome(t)

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html><body><p>map</p></body></html>"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "map.css"), []byte("p{}"), 0o600))

	a := overArea(&area{App: &cli.App{Out: io.Discard, Err: io.Discard}, uiSessions: testSessions(t), uiDev: dir})
	srv := httptest.NewUnstartedServer(nil)
	srv.Config.Handler = a.uiHandler(srv.Listener.Addr().String(), true, "")
	srv.Start()
	t.Cleanup(srv.Close)

	get := func(p string) string {
		resp, err := http.Get(srv.URL + p)
		require.NoError(t, err)

		defer func() { _ = resp.Body.Close() }()

		b, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, resp.StatusCode, p)

		return string(b)
	}

	assert.Equal(t, `<html><body><p>map</p><script src="dev.js"></script></body></html>`, get("/"))
	assert.Equal(t, "p{}", get("/map.css"), "a file is read as it is on disk")
	assert.Contains(t, get("/dev.js"), `EventSource("api/dev")`)

	resp, err := http.Get(srv.URL + "/api/dev")
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })

	lines := make(chan string)

	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}

		close(lines)
	}()

	next := func(prefix string) string {
		for {
			select {
			case l, ok := <-lines:
				require.True(t, ok, "the stream ended before %q", prefix)

				if strings.HasPrefix(l, prefix) {
					return strings.TrimPrefix(l, prefix)
				}
			case <-time.After(5 * time.Second):
				require.Fail(t, "nothing came", prefix)
			}
		}
	}

	assert.Equal(t, "boot", next("event: "), "the stream opens with the run it belongs to")
	next("data: ")

	later := time.Now().Add(time.Second)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "map.css"), []byte("p{color:red}"), 0o600))
	require.NoError(t, os.Chtimes(filepath.Join(dir, "map.css"), later, later))

	assert.Equal(t, "change", next("event: "))
	assert.Equal(t, "map.css", next("data: "))
	assert.Equal(t, "p{color:red}", get("/map.css"))
}

func TestUIWithoutDevServesTheBuiltInPage(t *testing.T) {
	uiHome(t)

	srv, _ := uiServer(t, true, "")

	resp, err := http.Get(srv.URL + "/dev.js")
	require.NoError(t, err)

	defer func() { _ = resp.Body.Close() }()

	b, _ := io.ReadAll(resp.Body)
	assert.NotContains(t, string(b), "EventSource", "the reload script is only there with --dev")
}
