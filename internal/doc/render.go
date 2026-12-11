package doc

import (
	"bytes"
	"embed"
	"encoding/base64"
	"fmt"
	"html"
	"math"
	"strconv"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

//go:embed assets/style.css assets/fonts/*.woff2
var assets embed.FS

// Mode is where a page is read: printed to PDF, or on a screen (the cockpit, a phone).
type Mode int

const (
	// Print is the page for a PDF: A4, running footer, no navigation.
	Print Mode = iota
	// Screen is the page for a browser: one column that fits a phone, the changes marked.
	Screen
)

// Page is how one revision is laid out.
type Page struct {
	Mode Mode
	// Rev is the revision shown; nil for a text that is not saved (a draft).
	Rev *Revision
	// Since marks, on a screen, the blocks that are new or changed since this revision.
	Since *Revision
	// FontURL is where the page loads its fonts from (a URL prefix the font's file name follows); empty puts them in
	// the page, so the file stands alone.
	FontURL string
	// Nav is the screen page's bar above the document (see NavHTML); trusted HTML.
	Nav string
	// Embed is a screen page framed in the board's Docs view: the board's colours under it, its bar one line.
	Embed bool
	// Fold leaves room at the left of an embedded bar for the board's button that opens its folded list.
	Fold bool
}

// Rendered is a page and what was found while making it.
type Rendered struct {
	HTML  string
	Title string
	// Changed is how many top-level blocks (the header from the front matter counts as one) are new or changed since
	// Page.Since; Removed is how many of its blocks are gone, shown folded where they were.
	Changed int
	Removed int
	// Approx: the blocks were too many to match exactly, and the marks may be more than what changed.
	Approx bool
}

func newMarkdown(blocks bool, lang string) goldmark.Markdown {
	opts := []goldmark.Option{
		goldmark.WithExtensions(extension.GFM),
		goldmark.WithParserOptions(parser.WithASTTransformers(
			util.Prioritized(calloutTransformer{}, 100), util.Prioritized(tableTransformer{}, 110))),
	}
	if blocks {
		opts = append(opts, goldmark.WithRendererOptions(renderer.WithNodeRenderers(
			util.Prioritized(&blockRenderer{lang: lang}, 10))))
	}

	return goldmark.New(opts...)
}

// HTML lays out body (a revision's Markdown with its front matter) as one HTML page.
func HTML(body string, p Page) (Rendered, error) {
	meta, md := Split(body)

	lang := meta.lang()
	if lang == "" {
		lang = guessLang(md)
	}

	src := []byte(md)
	m := newMarkdown(true, lang)
	root := m.Parser().Parse(text.NewReader(src))

	var (
		content bytes.Buffer
		diff    changes
	)

	if p.Mode == Screen && p.Since != nil && (p.Rev == nil || p.Since.N < p.Rev.N) {
		var err error
		if diff, err = compare(m, p.Since.Body, meta, root, src); err != nil {
			return Rendered{}, err
		}

		if err := diff.render(&content, m, root, src, lang); err != nil {
			return Rendered{}, err
		}
	} else if err := m.Renderer().Render(&content, src, root); err != nil {
		return Rendered{}, err
	}

	title := strings.TrimSpace(meta.Title)
	if title == "" {
		title = TitleOf(body, "")
	}

	if title == "" && p.Rev != nil {
		title = p.Rev.Doc
	}

	var b strings.Builder

	fmt.Fprintf(&b, "<!doctype html>\n<html lang=\"%s\"><head><meta charset=\"utf-8\">\n", lang)
	b.WriteString(`<meta name="viewport" content="width=device-width,initial-scale=1">` + "\n")
	fmt.Fprintf(&b, "<title>%s</title>\n<style>\n", html.EscapeString(title))
	b.WriteString(fontFaces(p.FontURL))

	css, _ := assets.ReadFile("assets/style.css")
	b.Write(css)
	b.WriteString(pageCSS(meta, p, lang, title))
	b.WriteString("</style></head>\n")

	classes := []string{"print"}
	if p.Mode == Screen {
		classes = []string{"screen"}
	}

	if meta.Density == "compact" {
		classes = append(classes, "compact")
	}

	classes = append(classes, "t-"+meta.theme().Name)

	if p.Mode == Screen && p.Embed {
		classes = append(classes, "embed")

		if p.Fold {
			classes = append(classes, "fold")
		}
	}

	fmt.Fprintf(&b, "<body class=\"%s\">\n", strings.Join(classes, " "))

	if p.Mode == Screen {
		b.WriteString(p.Nav)
	}

	sheet := "sheet"
	if strings.EqualFold(meta.Orientation, "landscape") {
		sheet += " wide"
	}

	fmt.Fprintf(&b, "<main><section class=\"%s\">\n", sheet)
	headClass := ""
	if diff.header {
		headClass = "chg"
	}

	b.WriteString(headerHTML(meta, headClass))

	writeGone(&b, diff.headGone, lang)
	b.Write(content.Bytes())
	b.WriteString("</section></main>\n</body></html>\n")

	return Rendered{HTML: b.String(), Title: title, Changed: diff.changed, Removed: diff.removed,
		Approx: diff.approx}, nil
}

func addClass(n ast.Node, class string) {
	if v, ok := n.AttributeString("class"); ok {
		if s, ok := v.([]byte); ok && len(s) > 0 {
			n.SetAttributeString("class", []byte(string(s)+" "+class))

			return
		}
	}

	n.SetAttributeString("class", []byte(class))
}

func headerHTML(m Meta, class string) string {
	if m.Title == "" && m.Kicker == "" && m.Subtitle == "" && m.Meta == "" {
		return ""
	}

	var b strings.Builder

	if class != "" {
		class = " " + class
	}

	fmt.Fprintf(&b, `<header class="dochead%s">`, class)

	if m.Kicker != "" {
		fmt.Fprintf(&b, `<div class="kicker">%s</div>`, html.EscapeString(m.Kicker))
	}

	if m.Title != "" {
		fmt.Fprintf(&b, `<h1>%s</h1>`, html.EscapeString(m.Title))
	}

	if m.Subtitle != "" {
		fmt.Fprintf(&b, `<p class="subtitle">%s</p>`, html.EscapeString(m.Subtitle))
	}

	if m.Meta != "" {
		fmt.Fprintf(&b, `<p class="meta">%s</p>`, html.EscapeString(m.Meta))
	}

	b.WriteString("</header>\n")

	return b.String()
}

// words are the few words zmina adds to a page, in the document's language.
var words = map[string]map[string]string{
	"en": {"rev": "rev", "draft": "draft", "do": "Do", "later": "Later", "skip": "Skip", "what": "What",
		"why": "Why", "cost": "Cost", "changed": "changed since you read revision", "blocks": "blocks", "pdf": "PDF",
		"docs": "Documents", "latest": "latest", "seen": "you read up to revision", "unread": "not opened yet", "removed": "removed",
		"earlier": "earlier text", "approx": "compared roughly: too many blocks to match exactly"},
	"ru": {"rev": "ред.", "draft": "черновик", "do": "Делаем", "later": "Откладываем", "skip": "Скипаем", "what": "Что",
		"why": "Почему", "cost": "Цена", "changed": "изменено с прочитанной редакции", "blocks": "блоков",
		"pdf": "PDF", "docs": "Документы", "latest": "последняя", "seen": "прочитано до редакции",
		"unread": "ещё не открывался", "removed": "удалено",
		"earlier": "прежний текст", "approx": "сравнено грубо: блоков слишком много для точного"},
}

func word(lang, key string) string {
	if w, ok := words[lang][key]; ok {
		return w
	}

	return words["en"][key]
}

// RevLabel is the line that names a revision on its pages: rev 3 · 3f2a9c1b0d4e · 2026-11-26.
func RevLabel(r *Revision, lang string) string {
	if r == nil {
		return word(lang, "draft")
	}

	date := r.At.Local().Format("2006-01-02")
	if lang == "ru" {
		date = r.At.Local().Format("02.01.2006")
	}

	return fmt.Sprintf("%s %d · %s · %s", word(lang, "rev"), r.N, r.Short(), date)
}

func cssString(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	s = strings.ReplaceAll(s, "<", `\3c `)

	return `"` + s + `"`
}

// pageCSS is the part of the style that depends on the document: the page size and the running footer.
func pageCSS(m Meta, p Page, lang, title string) string {
	short := m.Short
	if short == "" {
		short = title
	}

	if len([]rune(short)) > 70 {
		short = string([]rune(short)[:69]) + "…"
	}

	size := "A4"
	if strings.EqualFold(m.Orientation, "landscape") {
		size = "A4 landscape"
	}

	foot := cssString(short + " · " + RevLabel(p.Rev, lang))

	// The page's margins and footer are outside the body: they get the theme's paper and ink from here.
	t := m.theme()
	box := fmt.Sprintf("font-family: %s; font-size: 6.8pt; letter-spacing: .04em; color: %s;", t.FootFont, t.Foot)

	css := fmt.Sprintf(`
@page { size: %s; background: %s;
  @bottom-left { content: %s; %s }
  @bottom-right { content: counter(page) " / " counter(pages); %s } }
@page wide { size: A4 landscape; }
@page tall { size: A4; }
html { background: %s; }
`, size, t.Paper, foot, box, box, t.Paper)

	if a := m.accent(); a != "" {
		css += fmt.Sprintf("body.t-%s { --accent: %s; }\n", t.Name, a)
	}

	return css
}

// fontFiles are the embedded fonts with the characters each covers (the Latin, Latin-extended and Cyrillic cuts).
var fontFiles = []struct{ family, style, file, ranges string }{
	{"Inter", "normal", "Inter-normal-latin.woff2", rangeLatin},
	{"Inter", "normal", "Inter-normal-latin-ext.woff2", rangeLatinExt},
	{"Inter", "normal", "Inter-normal-cyrillic.woff2", rangeCyrillic},
	{"Inter", "italic", "Inter-italic-latin.woff2", rangeLatin},
	{"Inter", "italic", "Inter-italic-cyrillic.woff2", rangeCyrillic},
	{"JetBrains Mono", "normal", "JetBrainsMono-normal-latin.woff2", rangeLatin},
	{"JetBrains Mono", "normal", "JetBrainsMono-normal-cyrillic.woff2", rangeCyrillic},
	{"Source Serif 4", "normal", "SourceSerif4-normal-latin.woff2", rangeLatin},
	{"Source Serif 4", "normal", "SourceSerif4-normal-latin-ext.woff2", rangeLatinExt},
	{"Source Serif 4", "normal", "SourceSerif4-normal-cyrillic.woff2", rangeCyrillic},
	{"Source Serif 4", "italic", "SourceSerif4-italic-latin.woff2", rangeLatin},
	{"Source Serif 4", "italic", "SourceSerif4-italic-latin-ext.woff2", rangeLatinExt},
	{"Source Serif 4", "italic", "SourceSerif4-italic-cyrillic.woff2", rangeCyrillic},
}

const (
	rangeLatin = "U+0000-00FF, U+0131, U+0152-0153, U+02BB-02BC, U+02C6, U+02DA, U+02DC, U+0304, U+0308, U+0329, " +
		"U+2000-206F, U+20AC, U+2122, U+2191, U+2193, U+2212, U+2215, U+FEFF, U+FFFD"
	rangeLatinExt = "U+0100-02BA, U+02BD-02C5, U+02C7-02CC, U+02CE-02D7, U+02DD-02FF, U+0304, U+0308, U+0329, " +
		"U+1D00-1DBF, U+1E00-1E9F, U+1EF2-1EFF, U+2020, U+20A0-20AB, U+20AD-20C4, U+2113, U+2C60-2C7F, U+A720-A7FF"
	rangeCyrillic = "U+0301, U+0400-045F, U+0490-0491, U+04B0-04B1, U+2116"
)

// Font is an embedded font file by its name; false for a name that is not one.
func Font(name string) ([]byte, bool) {
	for _, f := range fontFiles {
		if f.file == name {
			data, err := assets.ReadFile("assets/fonts/" + name)

			return data, err == nil
		}
	}

	return nil, false
}

func fontFaces(base string) string {
	var b strings.Builder

	for _, f := range fontFiles {
		src := base + f.file

		if base == "" {
			data, err := assets.ReadFile("assets/fonts/" + f.file)
			if err != nil {
				continue
			}

			src = "data:font/woff2;base64," + base64.StdEncoding.EncodeToString(data)
		}

		fmt.Fprintf(&b, "@font-face { font-family: '%s'; font-style: %s; font-weight: 100 900; font-display: block; "+
			"src: url(%s) format('woff2'); unicode-range: %s; }\n", f.family, f.style, src, f.ranges)
	}

	return b.String()
}

// blockRenderer draws the fenced blocks with a name (kpi, steps, bars, flow, decide) and the comment lines that
// break or turn pages; every other HTML in the Markdown is left out.
type blockRenderer struct {
	lang string
}

func (r *blockRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(ast.KindFencedCodeBlock, r.fenced)
	reg.Register(ast.KindHTMLBlock, r.htmlBlock)
}

func (r *blockRenderer) htmlBlock(w util.BufWriter, src []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}

	var raw strings.Builder

	lines := n.Lines()
	for i := 0; i < lines.Len(); i++ {
		s := lines.At(i)
		raw.Write(s.Value(src))
	}

	switch strings.Join(strings.Fields(strings.ToLower(raw.String())), " ") {
	case "<!-- pagebreak -->":
		_, _ = w.WriteString("<div class=\"pagebreak\"></div>\n")
	case "<!-- landscape -->":
		_, _ = w.WriteString("</section>\n<section class=\"sheet wide\">\n")
	case "<!-- portrait -->":
		_, _ = w.WriteString("</section>\n<section class=\"sheet tall\">\n")
	}

	return ast.WalkSkipChildren, nil
}

func (r *blockRenderer) fenced(w util.BufWriter, src []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}

	n := node.(*ast.FencedCodeBlock)

	var body strings.Builder

	lines := n.Lines()
	for i := 0; i < lines.Len(); i++ {
		s := lines.At(i)
		body.Write(s.Value(src))
	}

	lang := strings.ToLower(string(n.Language(src)))

	class := ""
	if v, ok := n.AttributeString("class"); ok {
		if s, ok := v.([]byte); ok {
			class = " " + string(s)
		}
	}

	var out string

	switch lang {
	case "kpi":
		out = r.kpi(body.String(), class)
	case "steps":
		out = r.steps(body.String(), class)
	case "bars":
		out = r.bars(body.String(), class)
	case "flow":
		out = r.flow(body.String(), class)
	case "decide":
		out = r.decide(body.String(), class)
	default:
		cl := ""
		if lang != "" {
			cl = ` class="language-` + html.EscapeString(lang) + `"`
		}

		out = fmt.Sprintf("<pre class=\"code%s\"><code%s>%s</code></pre>\n", class, cl, html.EscapeString(body.String()))
	}

	_, _ = w.WriteString(out)

	return ast.WalkSkipChildren, nil
}

// rows are a block's lines split on |, blank lines and # comments left out; the ! that marks a line is taken off.
type row struct {
	cells []string
	mark  bool
}

func blockRows(body string) []row {
	var out []row

	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		r := row{}
		if strings.HasPrefix(line, "!") {
			r.mark, line = true, strings.TrimSpace(line[1:])
		}

		for _, c := range strings.Split(line, "|") {
			r.cells = append(r.cells, strings.TrimSpace(c))
		}

		out = append(out, r)
	}

	return out
}

func (r row) cell(i int) string {
	if i < len(r.cells) {
		return r.cells[i]
	}

	return ""
}

var inlineMD = goldmark.New(goldmark.WithExtensions(extension.Strikethrough, extension.Linkify))

// inline is a cell's Markdown as HTML without the paragraph around it.
func inline(s string) string {
	if s == "" {
		return ""
	}

	var b bytes.Buffer
	if err := inlineMD.Convert([]byte(s), &b); err != nil {
		return html.EscapeString(s)
	}

	out := strings.TrimSpace(b.String())
	out = strings.TrimPrefix(out, "<p>")
	out = strings.TrimSuffix(out, "</p>")

	return out
}

func (r *blockRenderer) kpi(body, class string) string {
	rows := blockRows(body)

	var b strings.Builder

	fmt.Fprintf(&b, "<div class=\"kpis n%d%s\">\n", min(len(rows), 4), class)

	for _, x := range rows {
		cl := "kpi"
		if x.mark {
			cl += " hl"
		}

		v := x.cell(0)
		if len([]rune(v)) > 7 {
			cl += " long"
		}

		fmt.Fprintf(&b, "<div class=\"%s\"><div class=\"v\">%s</div>", cl, inline(v))

		if l := x.cell(1); l != "" {
			fmt.Fprintf(&b, "<div class=\"l\">%s</div>", inline(l))
		}

		if s := x.cell(2); s != "" {
			fmt.Fprintf(&b, "<div class=\"s\">%s</div>", inline(s))
		}

		b.WriteString("</div>\n")
	}

	b.WriteString("</div>\n")

	return b.String()
}

func (r *blockRenderer) steps(body, class string) string {
	rows := blockRows(body)

	var b strings.Builder

	fmt.Fprintf(&b, "<ol class=\"steps n%d%s\">\n", min(len(rows), 5), class)

	for _, x := range rows {
		cl := ""
		if x.mark {
			cl = ` class="hl"`
		}

		fmt.Fprintf(&b, "<li%s><div class=\"t\">%s</div>", cl, inline(x.cell(0)))

		if wh := x.cell(1); wh != "" {
			fmt.Fprintf(&b, "<div class=\"w\">%s</div>", inline(wh))
		}

		if tx := x.cell(2); tx != "" {
			fmt.Fprintf(&b, "<div class=\"x\">%s</div>", inline(tx))
		}

		b.WriteString("</li>\n")
	}

	b.WriteString("</ol>\n")

	return b.String()
}

func parseNumber(s string) (float64, bool) {
	s = strings.NewReplacer(" ", "", " ", "", ",", ".", "−", "-").Replace(s)
	v, err := strconv.ParseFloat(s, 64)

	return v, err == nil && !math.IsInf(v, 0) && !math.IsNaN(v)
}

func (r *blockRenderer) bars(body, class string) string {
	rows := blockRows(body)

	top := 0.0

	var items []row

	for _, x := range rows {
		if len(x.cells) == 1 && strings.HasPrefix(x.cells[0], "max=") {
			if v, ok := parseNumber(strings.TrimPrefix(x.cells[0], "max=")); ok && v > 0 {
				top = v
			}

			continue
		}

		items = append(items, x)
	}

	if top == 0 {
		for _, x := range items {
			if v, ok := parseNumber(x.cell(1)); ok {
				top = math.Max(top, v)
			}
		}
	}

	var b strings.Builder

	fmt.Fprintf(&b, "<div class=\"bars%s\">\n", class)

	for _, x := range items {
		v, _ := parseNumber(x.cell(1))

		pct := 0.0
		if top > 0 {
			pct = math.Max(0, math.Min(100, v/top*100))
		}

		shown := x.cell(2)
		if shown == "" {
			shown = x.cell(1)
		}

		cl := "bar"
		if x.mark {
			cl += " hl"
		}

		fmt.Fprintf(&b, "<div class=\"%s\"><div class=\"bl\">%s</div><div class=\"bt\"><div class=\"bf\" "+
			"style=\"width:%.1f%%\"></div></div><div class=\"bv\">%s</div></div>\n", cl, inline(x.cell(0)), pct, inline(shown))
	}

	b.WriteString("</div>\n")

	return b.String()
}

func (r *blockRenderer) flow(body, class string) string {
	var b strings.Builder

	fmt.Fprintf(&b, "<div class=\"flow%s\">\n", class)

	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		if t, ok := strings.CutPrefix(line, "#"); ok {
			fmt.Fprintf(&b, "<div class=\"fh\">%s</div>\n", inline(strings.TrimSpace(t)))

			continue
		}

		b.WriteString("<div class=\"chain\">")

		for i, node := range strings.Split(strings.ReplaceAll(line, "→", "->"), "->") {
			node = strings.TrimSpace(node)

			cl := "node"
			if t, ok := strings.CutPrefix(node, "!"); ok {
				cl, node = "node hl", strings.TrimSpace(t)
			}

			arrow := ""
			if i > 0 {
				arrow = "<span class=\"arr\">→</span>"
			}

			// The arrow goes with the node after it, so a line never ends on an arrow.
			fmt.Fprintf(&b, "<span class=\"step\">%s<span class=\"%s\">%s</span></span>", arrow, cl, inline(node))
		}

		b.WriteString("</div>\n")
	}

	b.WriteString("</div>\n")

	return b.String()
}

// verdicts are the decide block's first cells, in the order they are shown.
var verdicts = []struct {
	key   string
	names []string
}{
	{"do", []string{"do", "take", "yes", "делаем", "делать", "берём", "берем", "взять"}},
	{"later", []string{"later", "defer", "откладываем", "отложить", "позже", "потом"}},
	{"skip", []string{"skip", "no", "drop", "скипаем", "скип", "пропускаем", "не берём", "не берем"}},
}

func verdictOf(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	for _, v := range verdicts {
		for _, n := range v.names {
			if s == n {
				return v.key
			}
		}
	}

	return ""
}

// decide is a list of choices: do | what | why | cost per line, grouped into do, later and skip.
func (r *blockRenderer) decide(body, class string) string {
	rows := blockRows(body)
	groups := map[string][]row{}
	hasCost := false

	for _, x := range rows {
		v := verdictOf(x.cell(0))
		if v == "" {
			v = "do"
			x.cells = append([]string{"do"}, x.cells...)
		}

		groups[v] = append(groups[v], x)

		if x.cell(3) != "" {
			hasCost = true
		}
	}

	var b strings.Builder

	fmt.Fprintf(&b, "<div class=\"decide%s\">\n", class)

	for _, v := range verdicts {
		g := groups[v.key]
		if len(g) == 0 {
			continue
		}

		fmt.Fprintf(&b, "<table class=\"dt %s\"><thead><tr><th class=\"dv\"><span class=\"tag %s\">%s</span><span class=\"n\">%d</span></th>"+
			"<th>%s</th>", v.key, v.key, word(r.lang, v.key), len(g), word(r.lang, "why"))

		if hasCost {
			fmt.Fprintf(&b, "<th class=\"dc\">%s</th>", word(r.lang, "cost"))
		}

		b.WriteString("</tr></thead><tbody>\n")

		for _, x := range g {
			cl := ""
			if x.mark {
				cl = ` class="hl"`
			}

			fmt.Fprintf(&b, "<tr%s><td class=\"dw\">%s</td><td>%s</td>", cl, inline(x.cell(1)), inline(x.cell(2)))

			if hasCost {
				fmt.Fprintf(&b, "<td class=\"dc\">%s</td>", inline(x.cell(3)))
			}

			b.WriteString("</tr>\n")
		}

		b.WriteString("</tbody></table>\n")
	}

	b.WriteString("</div>\n")

	return b.String()
}
