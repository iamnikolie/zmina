package cmd

import (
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

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/doc"
)

var docT0 = time.Date(2026, 11, 26, 15, 0, 0, 0, time.UTC)

func writeMD(t *testing.T, text string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "doc.md")
	require.NoError(t, os.WriteFile(p, []byte(text), 0o600))

	return p
}

func TestDocSaveShowLogDiff(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	t.Setenv("ZMINA_ROLE", "dev")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "sess-1")

	out, _, err := zm(t, file, "task", "new", "dev", "write the plan")
	require.NoError(t, err)
	require.Contains(t, out, "T-1")

	out, _, err = zm(t, file, "doc", "save", "acme-plan", "--file", writeMD(t, "# Plan for acme\n\nfirst\n"))
	require.NoError(t, err)
	assert.Contains(t, out, "acme-plan r1 ")
	assert.Contains(t, out, "/doc/crew/acme-plan", "the cockpit page of the crew named by --crew")

	_, _, err = zm(t, file, "doc", "save", "acme-plan", "--file", writeMD(t, "# Plan for acme\n\nsecond\n"))
	require.ErrorContains(t, err, "--base")

	show, _, err := zm(t, file, "doc", "show", "acme-plan")
	require.NoError(t, err)
	assert.Contains(t, show, "acme-plan r1 ")
	assert.Contains(t, show, "dev · T-1", "the role's one active task is the revision's")
	assert.Contains(t, show, "first\n")

	r1, err := doc.Store{Dir: crew.Layout{Dir: filepath.Dir(file)}.Docs()}.Head("acme-plan")
	require.NoError(t, err)
	assert.Equal(t, "sess-1", r1.Session)

	out, _, err = zm(t, file, "doc", "save", "acme-plan", "--base", r1.Short(), "--note", "second pass",
		"--file", writeMD(t, "# Plan for acme\n\nsecond\n"))
	require.NoError(t, err)
	assert.Contains(t, out, "acme-plan r2 ")

	out, _, err = zm(t, file, "doc", "save", "acme-plan", "--base", "2", "--file", writeMD(t, "# Plan for acme\n\nsecond\n"))
	require.NoError(t, err)
	assert.Contains(t, out, "unchanged")

	raw, _, err := zm(t, file, "doc", "show", "acme-plan", "--rev", "1", "--raw")
	require.NoError(t, err)
	assert.Equal(t, "# Plan for acme\n\nfirst\n", raw)

	log, _, err := zm(t, file, "doc", "log", "acme-plan")
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(log), "\n")
	require.Len(t, lines, 2)
	assert.True(t, strings.HasPrefix(lines[0], "r2 "))
	assert.Contains(t, lines[0], "second pass")

	diff, _, err := zm(t, file, "doc", "diff", "acme-plan")
	require.NoError(t, err)
	assert.Contains(t, diff, "-first")
	assert.Contains(t, diff, "+second")

	ls, _, err := zm(t, file, "doc", "ls")
	require.NoError(t, err)
	assert.Contains(t, ls, "acme-plan")
	assert.Contains(t, ls, "unread")

	_, _, err = zm(t, file, "doc", "seen", "acme-plan")
	require.NoError(t, err)

	ls, _, err = zm(t, file, "doc", "ls", "--task", "T-1")
	require.NoError(t, err)
	assert.Contains(t, ls, " read ")

	ls, _, err = zm(t, file, "doc", "ls", "--task", "T-9")
	require.NoError(t, err)
	assert.Empty(t, ls)

	html, _, err := zm(t, file, "doc", "pdf", "acme-plan", "--html", "-o", filepath.Join(t.TempDir(), "p.html"))
	require.NoError(t, err)

	page, err := os.ReadFile(strings.TrimSpace(html))
	require.NoError(t, err)
	assert.Contains(t, string(page), "<p>second</p>")
}

func docCockpit(t *testing.T) (*httptest.Server, string, doc.Store) {
	t.Helper()

	file := testCrew(t, "  dev:\n")
	a := &app{out: io.Discard, err: io.Discard, crew: file}

	mux := http.NewServeMux()
	a.uiDocs(mux)

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	return srv, file, doc.Store{Dir: crew.Layout{Dir: filepath.Dir(file)}.Docs()}
}

func get(t *testing.T, url string) (int, string, http.Header) {
	t.Helper()

	resp, err := http.Get(url)
	require.NoError(t, err)

	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	return resp.StatusCode, string(body), resp.Header
}

func TestCockpitShowsADocumentAndMarksWhatChanged(t *testing.T) {
	srv, _, st := docCockpit(t)

	_, _, err := st.Save("plan", "# Plan\n\nkept\n\nold\n", doc.SaveOpts{By: "dev", At: docT0})
	require.NoError(t, err)

	code, page, h := get(t, srv.URL+"/doc/crew/plan")
	require.Equal(t, http.StatusOK, code)
	assert.Contains(t, h.Get("Content-Security-Policy"), "default-src 'none'")
	assert.Contains(t, page, `class="docnav"`)
	assert.NotContains(t, page, `class="chg"`, "nothing was read before: nothing to compare with")

	seen, err := st.Seen("plan")
	require.NoError(t, err)
	assert.Equal(t, 1, seen.N, "opening the latest marks it read")

	_, _, err = st.Save("plan", "# Plan\n\nkept\n\nnew\n", doc.SaveOpts{Base: "1", By: "dev", At: docT0})
	require.NoError(t, err)

	_, page, _ = get(t, srv.URL+"/doc/crew/plan")
	assert.Contains(t, page, `<p class="chg">new</p>`)
	assert.Contains(t, page, "<p>kept</p>")
	assert.Contains(t, page, "changed since you read revision 1: 1 blocks")

	_, page, _ = get(t, srv.URL+"/doc/crew/plan")
	assert.NotContains(t, page, `class="chg"`, "read now: the marks are gone")

	_, page, _ = get(t, srv.URL+"/doc/crew/plan?since=1")
	assert.Contains(t, page, `<p class="chg">new</p>`, "?since marks against any revision")

	_, page, _ = get(t, srv.URL+"/doc/crew/plan?rev=1")
	assert.Contains(t, page, "<p>old</p>")

	code, list, _ := get(t, srv.URL+"/doc/crew/")
	require.Equal(t, http.StatusOK, code)
	assert.Contains(t, list, `href="/doc/crew/plan"`)

	code, _, _ = get(t, srv.URL+"/doc/crew/none")
	assert.Equal(t, http.StatusNotFound, code)

	code, _, _ = get(t, srv.URL+"/doc/crew/Bad..Name")
	assert.Equal(t, http.StatusBadRequest, code)

	code, _, _ = get(t, srv.URL+"/doc/elsewhere/plan")
	assert.Equal(t, http.StatusNotFound, code)

	code, _, h = get(t, srv.URL+docFontURL+"Inter-normal-latin.woff2")
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, "font/woff2", h.Get("Content-Type"))

	code, _, _ = get(t, srv.URL+docFontURL+"style.css")
	assert.Equal(t, http.StatusNotFound, code)
}

func TestCockpitPrintsARevisionOnce(t *testing.T) {
	srv, _, st := docCockpit(t)
	t.Setenv("TMPDIR", t.TempDir())

	r, _, err := st.Save("plan", "# Plan\n\ntext\n", doc.SaveOpts{By: "dev", At: docT0})
	require.NoError(t, err)

	prints := 0

	defer func(f func(*http.Request, string, string) error) { docPrint = f }(docPrint)

	docPrint = func(_ *http.Request, page, out string) error {
		prints++

		assert.Contains(t, page, "rev 1 · "+r.Short())
		require.NoError(t, os.MkdirAll(filepath.Dir(out), 0o700))

		return os.WriteFile(out, []byte("%PDF-1.7 test"), 0o600)
	}

	for range 2 {
		code, body, h := get(t, srv.URL+"/doc/crew/plan/pdf?rev=1")
		require.Equal(t, http.StatusOK, code)
		assert.Equal(t, "application/pdf", h.Get("Content-Type"))
		assert.Contains(t, h.Get("Content-Disposition"), "plan-r1.pdf")
		assert.Equal(t, "%PDF-1.7 test", body)
	}

	assert.Equal(t, 1, prints, "a revision never changes: its PDF is printed once")
}

func TestCockpitDocumentsNeedASignIn(t *testing.T) {
	uiHome(t)

	srv, _ := tokenCockpit(t)

	resp, err := noRedirect().Get(srv.URL + "/doc/default/")
	require.NoError(t, err)

	defer func() { _ = resp.Body.Close() }()

	assert.NotEqual(t, http.StatusOK, resp.StatusCode)
}
