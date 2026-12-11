package doc

import (
	"fmt"
	"html"
	"strings"
	"time"
)

// Nav is the bar over a document on a screen: its title, its revisions, what changed and its PDF.
type Nav struct {
	Lang    string
	List    string // the URL of the list of documents
	Title   string
	Revs    []Revision
	Current Revision
	Seen    Seen
	// Since is the revision the changes are marked from; 0 marks none.
	Since int
	// Changed and Removed are the page's counts (Rendered.Changed, Rendered.Removed).
	Changed int
	Removed int
	// Approx is Rendered.Approx: the counts are of a rough match.
	Approx bool
	RevURL func(n int) string
	PDFURL string
}

// NavHTML is the bar, as trusted HTML for Page.Nav.
func NavHTML(n Nav) string {
	lang := n.Lang
	if lang == "" {
		lang = "en"
	}

	var b strings.Builder

	b.WriteString(`<nav class="docnav"><div class="in">`)

	if n.List != "" {
		fmt.Fprintf(&b, `<a href="%s">← %s</a>`, html.EscapeString(n.List), word(lang, "docs"))
	}

	fmt.Fprintf(&b, `<span class="t">%s</span>`, html.EscapeString(n.Title))

	b.WriteString(`<span class="revs">`)

	for _, r := range n.Revs {
		label := fmt.Sprintf("%s %d", word(lang, "rev"), r.N)
		if len(n.Revs) > 1 {
			label = fmt.Sprintf("%d", r.N)
		}

		if r.N == n.Current.N {
			fmt.Fprintf(&b, `<b title="%s">%s</b>`, html.EscapeString(revTitle(r)), html.EscapeString(label))

			continue
		}

		cl := ""
		if r.N > n.Seen.N {
			cl = ` class="new"`
		}

		fmt.Fprintf(&b, `<a%s href="%s" title="%s">%s</a>`, cl, html.EscapeString(n.RevURL(r.N)),
			html.EscapeString(revTitle(r)), html.EscapeString(label))
	}

	b.WriteString(`</span>`)

	if n.PDFURL != "" {
		fmt.Fprintf(&b, `<a href="%s">%s</a>`, html.EscapeString(n.PDFURL), word(lang, "pdf"))
	}

	note := RevLabel(&n.Current, lang)
	if n.Current.By != "" {
		note += " · " + n.Current.By
	}

	if n.Current.Task != "" {
		note += " · " + n.Current.Task
	}

	if n.Current.Note != "" {
		note += " · " + n.Current.Note
	}

	fmt.Fprintf(&b, `<span class="note">%s</span>`, html.EscapeString(note))

	if n.Since > 0 {
		removed := ""
		if n.Removed > 0 {
			removed = fmt.Sprintf(", %s %d", word(lang, "removed"), n.Removed)
		}

		fmt.Fprintf(&b, `<span class="note chg-n">%s %d: %d %s%s</span>`, word(lang, "changed"), n.Since, n.Changed,
			word(lang, "blocks"), removed)

		if n.Approx {
			fmt.Fprintf(&b, `<span class="note chg-n">%s</span>`, word(lang, "approx"))
		}
	}

	b.WriteString("</div></nav>\n")

	return b.String()
}

// EmbedNavHTML is the bar of a document framed in the board's Docs view: one line, in the board's words (English;
// the document keeps its own). The revisions as chips at the left, the one shown outlined; what it is — its number,
// day, author and note, what changed since he read it — in one line after them, its hash in the line's title; the
// PDF at the right, in a tab of its own. No title and no way back to a list: the document's heading is its title,
// and the list is the board's.
func EmbedNavHTML(n Nav) string {
	var b strings.Builder

	b.WriteString(`<nav class="docnav e"><span class="revs">`)

	for _, r := range n.Revs {
		label := fmt.Sprintf("%d", r.N)
		if r.N == n.Current.N {
			fmt.Fprintf(&b, `<b title="%s">%s</b>`, html.EscapeString(revTitle(r)), label)

			continue
		}

		cl := ""
		if r.N > n.Seen.N {
			cl = ` class="new"`
		}

		fmt.Fprintf(&b, `<a%s href="%s" title="%s">%s</a>`, cl, html.EscapeString(n.RevURL(r.N)),
			html.EscapeString(revTitle(r)), label)
	}

	b.WriteString(`</span>`)

	meta := []string{fmt.Sprintf("rev %d", n.Current.N), n.Current.At.Local().Format("Jan 2")}
	for _, s := range []string{n.Current.By, n.Current.Task, n.Current.Note} {
		if s != "" {
			meta = append(meta, s)
		}
	}

	if n.Since > 0 {
		chg := fmt.Sprintf("changed since you read rev %d: %d blocks", n.Since, n.Changed)
		if n.Removed > 0 {
			chg += fmt.Sprintf(", %d removed", n.Removed)
		}

		if n.Approx {
			chg += " (roughly)"
		}

		meta = append(meta, chg)
	}

	fmt.Fprintf(&b, `<span class="meta" title="%s">%s</span>`, html.EscapeString(n.Current.Short()),
		html.EscapeString(strings.Join(meta, " · ")))

	if n.PDFURL != "" {
		fmt.Fprintf(&b, `<a class="pdf" href="%s" target="_blank" rel="noopener">PDF</a>`, html.EscapeString(n.PDFURL))
	}

	b.WriteString("</nav>\n")

	return b.String()
}

func revTitle(r Revision) string {
	t := r.At.Local().Format(time.DateTime)
	if r.By != "" {
		t += " · " + r.By
	}

	if r.Note != "" {
		t += " · " + r.Note
	}

	return t
}

// ListHTML is the page that lists a crew's documents, the ones changed since they were last opened marked.
func ListHTML(docs []Revision, seen map[string]Seen, url func(slug string) string, lang, fontURL string) string {
	if lang == "" {
		lang = "en"
	}

	var b strings.Builder

	fmt.Fprintf(&b, "<!doctype html>\n<html lang=\"%s\"><head><meta charset=\"utf-8\">\n", lang)
	b.WriteString(`<meta name="viewport" content="width=device-width,initial-scale=1">` + "\n")
	fmt.Fprintf(&b, "<title>%s</title>\n<style>\n", word(lang, "docs"))
	b.WriteString(fontFaces(fontURL))

	css, _ := assets.ReadFile("assets/style.css")
	b.Write(css)
	b.WriteString("</style></head>\n<body class=\"screen t-editorial\">\n")
	fmt.Fprintf(&b, "<nav class=\"docnav\"><div class=\"in\"><span class=\"t\">%s</span></div></nav>\n<div class=\"doclist\">\n",
		word(lang, "docs"))

	for _, d := range docs {
		dot := ""
		state := fmt.Sprintf("%s %d", word(lang, "seen"), seen[d.Doc].N)

		switch {
		case seen[d.Doc].N == 0:
			dot, state = `<span class="dot"></span>`, word(lang, "unread")
		case seen[d.Doc].N < d.N:
			dot = `<span class="dot"></span>`
		}

		fmt.Fprintf(&b, "<a class=\"d\" href=\"%s\"><div>%s%s</div><div class=\"m\">%s · %s</div></a>\n",
			html.EscapeString(url(d.Doc)), dot, html.EscapeString(d.Title), html.EscapeString(RevLabel(&d, lang)+" · "+d.By),
			html.EscapeString(state))
	}

	b.WriteString("</div>\n</body></html>\n")

	return b.String()
}
