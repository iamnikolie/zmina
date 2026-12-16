package cockpit

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/crewname"
	"github.com/iamnikolie/zmina/internal/doc"
	"github.com/iamnikolie/zmina/internal/localnode"
)

// docFontURL is where the cockpit serves the documents' fonts.
const docFontURL = "/doc-fonts/"

// uiDocs serves the crew's documents to read: the list, one revision with what changed since the owner last read it
// marked, and its PDF. Opening the latest revision marks it read.
func (a *area) uiDocs(mux *http.ServeMux) {
	mux.HandleFunc("GET "+docFontURL+"{file}", func(w http.ResponseWriter, r *http.Request) {
		data, ok := doc.Font(r.PathValue("file"))
		if !ok {
			http.NotFound(w, r)

			return
		}

		w.Header().Set("Content-Type", "font/woff2")
		w.Header().Set("Cache-Control", "max-age=31536000, immutable")
		_, _ = w.Write(data)
	})

	mux.HandleFunc("GET /doc/{crew}/{$}", func(w http.ResponseWriter, r *http.Request) { a.uiDocList(w, r) })
	mux.HandleFunc("GET /doc/{crew}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/doc/"+url.PathEscape(r.PathValue("crew"))+"/", http.StatusFound)
	})
	mux.HandleFunc("GET /doc/{crew}/{name}", func(w http.ResponseWriter, r *http.Request) { a.uiDocPage(w, r) })
	mux.HandleFunc("GET /doc/{crew}/{name}/pdf", func(w http.ResponseWriter, r *http.Request) { a.uiDocPDF(w, r) })
	mux.HandleFunc("GET /api/docs", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, a.uiDocIndex()) })
}

// uiDoc is one document in the board's Docs view: whose it is, its latest revision, and whether the owner has read it.
type uiDoc struct {
	Crew   string    `json:"crew"`
	Say    string    `json:"say"` // the crew as a command line names it: zmina <say> doc show <name>
	Org    string    `json:"org,omitempty"`
	Name   string    `json:"name"`
	Title  string    `json:"title"`
	N      int       `json:"n"`
	By     string    `json:"by,omitempty"`
	At     time.Time `json:"at"`
	Seen   int       `json:"seen,omitempty"` // the revision he last opened; 0 when never
	Unread bool      `json:"unread,omitempty"`
}

// uiDocIndex is every document of this machine's crews, newest first. A crew whose documents do not read is left out:
// the view shows what reads.
func (a *area) uiDocIndex() []uiDoc {
	out := []uiDoc{}

	for _, c := range localnode.LocalCrews(a.ExtraCrew()) {
		org, say := "", c.Key
		if cr, err := crew.Load(c.Path); err == nil {
			org, say = cr.Org, crewSay(cr.Org, cr.Name)
		}

		st := a.forCrew(c.Path).DocStore()

		docs, err := st.Docs()
		if err != nil {
			continue
		}

		for _, d := range docs {
			seen, _ := st.Seen(d.Doc)
			out = append(out, uiDoc{Crew: c.Key, Say: say, Org: org, Name: d.Doc, Title: d.Title, N: d.N, By: d.By, At: d.At,
				Seen: seen.N, Unread: seen.N < d.N})
		}
	}

	sort.SliceStable(out, func(i, j int) bool { return out[i].At.After(out[j].At) })

	return out
}

func (a *area) uiDocStore(w http.ResponseWriter, r *http.Request) (doc.Store, string, bool) {
	key := r.PathValue("crew")

	c, err := a.crewArea(key)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)

		return doc.Store{}, "", false
	}

	return c.DocStore(), key, true
}

func docError(w http.ResponseWriter, err error) {
	if errors.Is(err, os.ErrNotExist) {
		http.Error(w, err.Error(), http.StatusNotFound)

		return
	}

	http.Error(w, err.Error(), http.StatusBadRequest)
}

func writeHTML(w http.ResponseWriter, page string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	// The page is zmina's own markup with no script; nothing on it may load from elsewhere. Only the cockpit frames it
	// (the board's Docs view).
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; font-src 'self' data:; img-src 'self' data: https:; base-uri 'none'; form-action 'none'; frame-ancestors 'self'")
	_, _ = w.Write([]byte(page))
}

func (a *area) uiDocList(w http.ResponseWriter, r *http.Request) {
	st, key, ok := a.uiDocStore(w, r)
	if !ok {
		return
	}

	docs, err := st.Docs()
	if err != nil {
		docError(w, err)

		return
	}

	seen := map[string]doc.Seen{}
	titles := ""

	for _, d := range docs {
		seen[d.Doc], _ = st.Seen(d.Doc)
		titles += d.Title + " "
	}

	lang := "en"
	if len(docs) > 0 {
		lang = docLang(titles)
	}

	writeHTML(w, doc.ListHTML(docs, seen, func(slug string) string {
		return "/doc/" + url.PathEscape(key) + "/" + url.PathEscape(slug)
	}, lang, docFontURL))
}

// crewSay is how a command line names crew c of organization o: acme office for acme-office, acme for the
// organization's own crew, the crew alone outside one (byName).
func crewSay(o, c string) string {
	switch {
	case o == "":
		return c
	case c == o:
		return o
	}

	return o + " " + crewname.ShortOf(o, c)
}

// docLang is the language of the words zmina adds around a document.
func docLang(s string) string {
	_, md := doc.Split(s)

	cyr, lat := 0, 0

	for _, c := range md {
		switch {
		case c >= 0x400 && c <= 0x4ff:
			cyr++
		case c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
			lat++
		}
	}

	if cyr > lat/2 {
		return "ru"
	}

	return "en"
}

// docPageRead is replaced by tests: it runs between the page's read of the log and the rest of its reads.
var docPageRead = func() {}

func (a *area) uiDocPage(w http.ResponseWriter, r *http.Request) {
	st, key, ok := a.uiDocStore(w, r)
	if !ok {
		return
	}

	name := r.PathValue("name")

	// One read of the log: the revision shown, the one it is compared with and the switcher all come from it, so a
	// revision saved or a read mark recorded while the page is made leaves the page as of that read.
	log, err := st.Log(name)
	if err != nil {
		docError(w, err)

		return
	}

	docPageRead()

	cur, err := doc.Find(log, name, r.URL.Query().Get("rev"))
	if err != nil {
		docError(w, err)

		return
	}

	seen, _ := st.Seen(name)

	// The marks are what changed since the revision the owner read last (or the one ?since names); a revision he
	// has read shows none.
	since := doc.Since(log, cur, r.URL.Query().Get("since"), seen)

	base := "/doc/" + url.PathEscape(key) + "/" + url.PathEscape(name)
	meta, md := doc.Split(cur.Body)

	lang := meta.Lang
	if lang == "" || strings.HasPrefix(lang, "ru") || strings.HasPrefix(lang, "uk") {
		lang = docLang(md)
	}

	if !strings.HasPrefix(lang, "ru") {
		lang = "en"
	}

	// ?embed=1 is the page framed in the board's Docs view (?fold=1: its list folded into a button over the bar).
	embed := r.URL.Query().Get("embed") == "1"
	fold := embed && r.URL.Query().Get("fold") == "1"
	keep := ""

	if embed {
		keep = "&embed=1"
		if fold {
			keep += "&fold=1"
		}
	}

	nav := doc.Nav{Lang: lang, List: "/doc/" + url.PathEscape(key) + "/", Title: cur.Title, Revs: log, Current: cur,
		Seen: seen, RevURL: func(n int) string { return base + "?rev=" + strconv.Itoa(n) + keep },
		PDFURL: base + "/pdf?rev=" + strconv.Itoa(cur.N)}
	bar := doc.NavHTML
	if embed {
		bar = doc.EmbedNavHTML
	}

	pg := doc.Page{Mode: doc.Screen, Rev: &cur, Since: since, FontURL: docFontURL, Embed: embed, Fold: fold}

	page, err := doc.HTML(cur.Body, pg)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	if since != nil {
		nav.Since, nav.Changed, nav.Removed, nav.Approx = since.N, page.Changed, page.Removed, page.Approx
	}

	// The bar is drawn after the page, when the count of changed blocks is known.
	pg.Nav = bar(nav)

	page, err = doc.HTML(cur.Body, pg)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	if cur.N == log[len(log)-1].N {
		_ = st.MarkSeen(cur, time.Now())
	}

	writeHTML(w, page.HTML)
}

// docPrint is replaced by tests: it prints a page to a PDF file.
var docPrint = func(r *http.Request, page, out string) error {
	p, err := doc.FindPrinter()
	if err != nil {
		return err
	}

	return p.PrintPDF(r.Context(), page, out)
}

// docPDFLocks holds one lock per cached PDF, so requests for the same page wait for one print instead of each
// starting its own.
var docPDFLocks sync.Map

// cachedPDF is the PDF of a print page. The page is the whole of what is printed (the text, the revision's name,
// date and document, the theme, the styles of this build), so its hash names the PDF: the same page is printed once
// and kept in the temp dir. A print goes to a file of its own and takes the cache's name only once it is a whole
// PDF; a failed print leaves nothing behind, so the next request prints again.
func cachedPDF(r *http.Request, page string) ([]byte, error) {
	sum := sha256.Sum256([]byte(page))
	dir := filepath.Join(os.TempDir(), "zmina-doc", "cache")
	out := filepath.Join(dir, hex.EncodeToString(sum[:])+".pdf")

	mu, _ := docPDFLocks.LoadOrStore(out, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()

	if data, err := os.ReadFile(out); err == nil {
		return data, nil
	}

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}

	f, err := os.CreateTemp(dir, ".print-*.pdf")
	if err != nil {
		return nil, err
	}

	tmp := f.Name()
	_ = f.Close()

	defer func() { _ = os.Remove(tmp) }()

	if err := docPrint(r, page, tmp); err != nil {
		return nil, err
	}

	data, err := os.ReadFile(tmp)
	if err != nil {
		return nil, err
	}

	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		return nil, errors.New("the printer wrote no PDF")
	}

	if err := os.Rename(tmp, out); err != nil {
		return nil, err
	}

	return data, nil
}

func (a *area) uiDocPDF(w http.ResponseWriter, r *http.Request) {
	st, _, ok := a.uiDocStore(w, r)
	if !ok {
		return
	}

	cur, err := st.Get(r.PathValue("name"), r.URL.Query().Get("rev"))
	if err != nil {
		docError(w, err)

		return
	}

	page, err := doc.HTML(cur.Body, doc.Page{Mode: doc.Print, Rev: &cur})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	data, err := cachedPDF(r, page.HTML)
	if err != nil {
		http.Error(w, "the PDF could not be printed: "+err.Error(), http.StatusServiceUnavailable)

		return
	}

	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf("inline; filename=%q", fmt.Sprintf("%s-r%d.pdf", cur.Doc, cur.N)))
	_, _ = w.Write(data)
}
