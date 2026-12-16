package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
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

	return docCockpitWrapped(t, nil)
}

// docCockpitWrapped is docCockpit with the handler passed through wrap (a test that watches the requests); nil leaves it as it is.
func docCockpitWrapped(t *testing.T, wrap func(http.Handler) http.Handler) (*httptest.Server, string, doc.Store) {
	t.Helper()

	file := testCrew(t, "  dev:\n")
	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: file}}

	mux := http.NewServeMux()
	a.uiDocs(mux)

	var h http.Handler = mux
	if wrap != nil {
		h = wrap(mux)
	}

	srv := httptest.NewServer(h)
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

// A revision saved and opened (in another tab) between the page's read of the log and its read of the mark: the page
// is the one of its read of the log, unmarked, and loads.
func TestCockpitPageOfALogReadBeforeASaveAndItsMark(t *testing.T) {
	srv, _, st := docCockpit(t)

	_, _, err := st.Save("plan", "# Plan\n\none\n", doc.SaveOpts{By: "dev", At: docT0})
	require.NoError(t, err)

	docPageRead = func() {
		docPageRead = func() {}

		r2, _, err := st.Save("plan", "# Plan\n\ntwo\n", doc.SaveOpts{Base: "1", By: "dev", At: docT0})
		require.NoError(t, err)
		require.NoError(t, st.MarkSeen(r2, docT0))
	}

	t.Cleanup(func() { docPageRead = func() {} })

	code, page, _ := get(t, srv.URL+"/doc/crew/plan")
	require.Equal(t, http.StatusOK, code)
	assert.Contains(t, page, "<p>one</p>")
	assert.NotContains(t, page, `class="chg"`)

	code, page, _ = get(t, srv.URL+"/doc/crew/plan")
	require.Equal(t, http.StatusOK, code)
	assert.Contains(t, page, "<p>two</p>")
	assert.NotContains(t, page, `class="chg"`, "revision 2 is read")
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

// The cache is named by the whole printed page: two documents with the same text but another name or date are two
// PDFs, not one served for both.
func TestCockpitPDFOfTheSameTextElsewhereIsItsOwn(t *testing.T) {
	srv, _, st := docCockpit(t)
	t.Setenv("TMPDIR", t.TempDir())

	a, _, err := st.Save("alpha", "Same body\n", doc.SaveOpts{By: "dev", At: docT0})
	require.NoError(t, err)
	b, _, err := st.Save("beta", "Same body\n", doc.SaveOpts{By: "dev", At: docT0.Add(24 * time.Hour)})
	require.NoError(t, err)
	require.Equal(t, a.Rev, b.Rev, "one text from no parent: one revision hash")

	defer func(f func(*http.Request, string, string) error) { docPrint = f }(docPrint)

	docPrint = func(_ *http.Request, page, out string) error {
		date := "2026-11-26"
		if strings.Contains(page, "2026-11-27") {
			date = "2026-11-27"
		}

		return os.WriteFile(out, []byte("%PDF-1.7 "+date), 0o600)
	}

	_, body, _ := get(t, srv.URL+"/doc/crew/alpha/pdf")
	assert.Equal(t, "%PDF-1.7 2026-11-26", body)

	_, body, _ = get(t, srv.URL+"/doc/crew/beta/pdf")
	assert.Equal(t, "%PDF-1.7 2026-11-27", body)
}

// A print in progress is under a name of its own: a second request waits for it and gets the whole PDF, printed once.
func TestCockpitPDFInProgressIsNeverServed(t *testing.T) {
	var arrived atomic.Int32

	srv, _, st := docCockpitWrapped(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			arrived.Add(1)
			next.ServeHTTP(w, r)
		})
	})
	t.Setenv("TMPDIR", t.TempDir())

	_, _, err := st.Save("plan", "# Plan\n", doc.SaveOpts{At: docT0})
	require.NoError(t, err)

	defer func(f func(*http.Request, string, string) error) { docPrint = f }(docPrint)

	var prints atomic.Int32

	started, release := make(chan struct{}), make(chan struct{})
	docPrint = func(_ *http.Request, _, out string) error {
		if prints.Add(1) == 1 {
			if err := os.WriteFile(out, []byte("%PDF-PARTIAL"), 0o600); err != nil {
				return err
			}

			close(started)
			<-release
		}

		return os.WriteFile(out, []byte("%PDF-COMPLETE"), 0o600)
	}

	bodies := make(chan string, 2)
	fetch := func() {
		_, body, _ := get(t, srv.URL+"/doc/crew/plan/pdf")
		bodies <- body
	}

	recv := func(c <-chan string) string {
		select {
		case v := <-c:
			return v
		case <-time.After(10 * time.Second):
			t.Fatal("no answer in 10s")

			return ""
		}
	}

	go fetch()

	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the print never started")
	}

	go fetch()

	// The first print is let go once the second request is at the server, and so waits for it, or is served what it wrote so far.
	require.Eventually(t, func() bool { return arrived.Load() == 2 }, 10*time.Second, 5*time.Millisecond, "the second request never came")
	close(release)

	assert.Equal(t, "%PDF-COMPLETE", recv(bodies))
	assert.Equal(t, "%PDF-COMPLETE", recv(bodies))
	assert.Equal(t, int32(1), prints.Load(), "the second request waited for the first print")
}

// A print that fails leaves nothing in the cache, whatever it wrote: the next request prints again.
func TestCockpitFailedPrintIsNotKept(t *testing.T) {
	srv, _, st := docCockpit(t)
	t.Setenv("TMPDIR", t.TempDir())

	_, _, err := st.Save("plan", "# Plan\n", doc.SaveOpts{At: docT0})
	require.NoError(t, err)

	defer func(f func(*http.Request, string, string) error) { docPrint = f }(docPrint)

	prints := 0
	docPrint = func(_ *http.Request, _, out string) error {
		prints++
		if prints == 1 {
			_ = os.WriteFile(out, []byte("%PDF-PARTIAL"), 0o600)

			return os.ErrDeadlineExceeded
		}

		if prints == 2 {
			return os.WriteFile(out, []byte("not a pdf"), 0o600)
		}

		return os.WriteFile(out, []byte("%PDF-1.7 whole"), 0o600)
	}

	code, _, _ := get(t, srv.URL+"/doc/crew/plan/pdf")
	assert.Equal(t, http.StatusServiceUnavailable, code)

	code, body, _ := get(t, srv.URL+"/doc/crew/plan/pdf")
	assert.Equal(t, http.StatusServiceUnavailable, code, "a file that is no PDF is no print: %s", body)

	code, body, _ = get(t, srv.URL+"/doc/crew/plan/pdf")
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, "%PDF-1.7 whole", body)
	assert.Equal(t, 3, prints)

	left, _ := filepath.Glob(filepath.Join(os.TempDir(), "zmina-doc", "cache", ".print-*"))
	assert.Empty(t, left, "no print left half-written")
}

func TestCockpitDocumentsNeedASignIn(t *testing.T) {
	uiHome(t)

	srv, _ := tokenCockpit(t)

	resp, err := noRedirect().Get(srv.URL + "/doc/default/")
	require.NoError(t, err)

	defer func() { _ = resp.Body.Close() }()

	assert.NotEqual(t, http.StatusOK, resp.StatusCode)
}

func TestCockpitListsDocumentsForTheBoard(t *testing.T) {
	srv, _, st := docCockpit(t)

	code, body, _ := get(t, srv.URL+"/api/docs")
	require.Equal(t, http.StatusOK, code)
	assert.JSONEq(t, "[]", body, "no document: an empty list, not null")

	_, _, err := st.Save("plan", "# Plan\n\none\n", doc.SaveOpts{By: "dev", At: docT0})
	require.NoError(t, err)
	_, _, err = st.Save("notes", "# Notes\n\none\n", doc.SaveOpts{By: "lead", At: docT0.Add(time.Hour)})
	require.NoError(t, err)

	var docs []uiDoc

	_, body, _ = get(t, srv.URL+"/api/docs")
	require.NoError(t, json.Unmarshal([]byte(body), &docs))
	require.Len(t, docs, 2)
	assert.Equal(t, "notes", docs[0].Name, "newest first")
	assert.Equal(t, "crew", docs[0].Crew)
	assert.NotEmpty(t, docs[0].Say)
	assert.Equal(t, "Notes", docs[0].Title)
	assert.True(t, docs[0].Unread)

	_, _, _ = get(t, srv.URL+"/doc/crew/plan")

	docs = nil
	_, body, _ = get(t, srv.URL+"/api/docs")
	require.NoError(t, json.Unmarshal([]byte(body), &docs))
	assert.False(t, docs[1].Unread, "opened: read")
	assert.Equal(t, 1, docs[1].Seen)

	_, _, h := get(t, srv.URL+"/doc/crew/plan")
	assert.Contains(t, h.Get("Content-Security-Policy"), "frame-ancestors 'self'", "the board's Docs view frames it")

	_, _, err = st.Save("plan", "# Plan\n\ntwo\n", doc.SaveOpts{Base: "1", By: "dev", At: docT0.Add(2 * time.Hour)})
	require.NoError(t, err)

	_, page, _ := get(t, srv.URL+"/doc/crew/plan?embed=1&fold=1")
	assert.Contains(t, page, `<nav class="docnav e">`, "framed: the one-line bar")
	assert.Contains(t, page, "screen t-editorial embed fold")
	assert.Contains(t, page, `href="/doc/crew/plan?rev=1&amp;embed=1&amp;fold=1"`, "a revision stays framed")
	assert.Contains(t, page, "changed since you read rev 1: 1 blocks")
	assert.NotContains(t, page, "← ", "no way back to a list: the list is the board's")
}

func TestCrewSayIsHowACommandLineNamesTheCrew(t *testing.T) {
	assert.Equal(t, "acme office", crewSay("acme", "acme-office"))
	assert.Equal(t, "acme", crewSay("acme", "acme"))
	assert.Equal(t, "acme default", crewSay("acme", "default"))
	assert.Equal(t, "solo", crewSay("", "solo"))
}
