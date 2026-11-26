package doc

import (
	"bytes"
	"regexp"
	"strings"

	"github.com/yuin/goldmark/ast"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"gopkg.in/yaml.v3"
)

// Meta is a document's front matter: the block between two --- lines at its top.
type Meta struct {
	Title    string `yaml:"title"`
	Subtitle string `yaml:"subtitle"`
	Kicker   string `yaml:"kicker"`
	Meta     string `yaml:"meta"`
	Short    string `yaml:"short"`
	Lang     string `yaml:"lang"`
	// Orientation is portrait (the default) or landscape, for the whole document.
	Orientation string `yaml:"orientation"`
	// Density compact sets tighter type and margins, for a page that must fit.
	Density string `yaml:"density"`
	// Theme is one of Themes by name; another name is the default.
	Theme string `yaml:"theme"`
	// Accent is a hex colour (#d9622b) in place of the theme's accent.
	Accent string `yaml:"accent"`
}

// Split is the front matter of body and the Markdown after it. A body without front matter is all Markdown; front
// matter that is not YAML is left in the Markdown, where the reader sees it.
func Split(body string) (Meta, string) {
	var m Meta

	rest, ok := strings.CutPrefix(body, "---\n")
	if !ok {
		return m, body
	}

	end := strings.Index(rest, "\n---\n")
	if end < 0 {
		if strings.HasSuffix(rest, "\n---") {
			end = len(rest) - 4
		} else {
			return m, body
		}
	}

	if err := yaml.Unmarshal([]byte(rest[:end]), &m); err != nil {
		return Meta{}, body
	}

	md := ""
	if end+5 <= len(rest) {
		md = rest[end+5:]
	}

	return m, md
}

var h1Re = regexp.MustCompile(`(?m)^# +(.+?)\s*#*\s*$`)

// TitleOf is a document's title: its front matter's title, else its first top-level heading, else its name.
func TitleOf(body, slug string) string {
	m, md := Split(body)
	if t := strings.TrimSpace(m.Title); t != "" {
		return t
	}

	if g := h1Re.FindStringSubmatch(md); g != nil {
		return strings.TrimSpace(g[1])
	}

	return slug
}

// lang is the document's language for the few words zmina adds (ru or en).
func (m Meta) lang() string {
	if strings.HasPrefix(strings.ToLower(m.Lang), "ru") || strings.HasPrefix(strings.ToLower(m.Lang), "uk") {
		return "ru"
	}

	if m.Lang == "" {
		return ""
	}

	return "en"
}

// guessLang is ru when a good share of the letters is Cyrillic.
func guessLang(s string) string {
	var cyr, lat int

	for _, r := range s {
		switch {
		case r >= 0x400 && r <= 0x4ff:
			cyr++
		case r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z':
			lat++
		}
	}

	if cyr > lat/2 {
		return "ru"
	}

	return "en"
}

// calloutRe is the first line of a callout: > [!NOTE] Title.
var calloutRe = regexp.MustCompile(`^\[!([A-Za-z]+)\][ \t]*(.*)$`)

var calloutKinds = map[string]string{"NOTE": "note", "TIP": "tip", "WARNING": "warning", "CAUTION": "warning",
	"IMPORTANT": "important", "ASK": "ask", "DECISION": "ask"}

// calloutTransformer turns a quote that starts [!KIND] into a callout of that kind, its title on the first line.
type calloutTransformer struct{}

func (calloutTransformer) Transform(doc *ast.Document, reader text.Reader, _ parser.Context) {
	src := reader.Source()

	var quotes []*ast.Blockquote

	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if q, ok := n.(*ast.Blockquote); ok && entering {
			quotes = append(quotes, q)
		}

		return ast.WalkContinue, nil
	})

	for _, q := range quotes {
		p, ok := q.FirstChild().(*ast.Paragraph)
		if !ok || p.Lines().Len() == 0 {
			continue
		}

		first := p.Lines().At(0)

		g := calloutRe.FindSubmatch(bytes.TrimSpace(first.Value(src)))
		if g == nil {
			continue
		}

		kind, ok := calloutKinds[strings.ToUpper(string(g[1]))]
		if !ok {
			continue
		}

		// The marker's line is taken out of the paragraph: every inline that starts on it.
		for c := p.FirstChild(); c != nil; {
			next := c.NextSibling()
			if start, ok := inlineStart(c); ok && start < first.Stop {
				p.RemoveChild(p, c)
			}

			c = next
		}

		if p.ChildCount() == 0 {
			q.RemoveChild(q, p)
		}

		q.SetAttributeString("class", []byte("callout "+kind))

		if title := strings.TrimSpace(string(g[2])); title != "" {
			head := ast.NewParagraph()
			head.SetAttributeString("class", []byte("ct"))
			head.AppendChild(head, ast.NewString([]byte(title)))
			q.InsertBefore(q, q.FirstChild(), head)
		}
	}
}

// inlineStart is where an inline node's text starts in the source.
func inlineStart(n ast.Node) (int, bool) {
	if t, ok := n.(*ast.Text); ok {
		return t.Segment.Start, true
	}

	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		if s, ok := inlineStart(c); ok {
			return s, true
		}
	}

	return 0, false
}

var (
	numericRe = regexp.MustCompile(`^[-+−~≈<>]?\s?[$€£₴₽]?\s?[0-9][0-9\s.,'’]*\s?(%|[KkMmBb]|тыс\.?|млн|млрд|[$€£₴₽])?\+?$`)
	totalRe   = regexp.MustCompile(`(?i)^(total|итого|всего|разом|сумма)\b`)
)

// tableTransformer right-aligns the columns whose every body cell is a number and marks a total row.
type tableTransformer struct{}

func (tableTransformer) Transform(doc *ast.Document, reader text.Reader, _ parser.Context) {
	src := reader.Source()

	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		t, ok := n.(*east.Table)
		if !entering || !ok {
			return ast.WalkContinue, nil
		}

		numeric := map[int]bool{}
		seen := map[int]bool{}

		for row := t.FirstChild(); row != nil; row = row.NextSibling() {
			if _, ok := row.(*east.TableRow); !ok {
				continue
			}

			i := 0
			for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
				v := strings.TrimSpace(plainText(cell, src))
				if v != "" {
					ok := numericRe.MatchString(v)
					numeric[i] = (!seen[i] || numeric[i]) && ok
					seen[i] = true
				}

				i++
			}

			if c := row.FirstChild(); c != nil && totalRe.MatchString(strings.TrimSpace(plainText(c, src))) {
				row.SetAttributeString("class", []byte("total"))
			}
		}

		for row := t.FirstChild(); row != nil; row = row.NextSibling() {
			i := 0
			for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
				if c, ok := cell.(*east.TableCell); ok && numeric[i] && i > 0 && c.Alignment == east.AlignNone {
					c.Alignment = east.AlignRight
				}

				i++
			}
		}

		return ast.WalkSkipChildren, nil
	})
}

// plainText is the text of a node's inlines, without markup.
func plainText(n ast.Node, src []byte) string {
	var b strings.Builder

	_ = ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}

		switch t := c.(type) {
		case *ast.Text:
			b.Write(t.Segment.Value(src))
		case *ast.String:
			b.Write(t.Value)
		}

		return ast.WalkContinue, nil
	})

	return b.String()
}

// blockKey is what a top-level block says, its kind and its source with the spaces folded: the same key in two
// revisions is the same block.
func blockKey(n ast.Node, src []byte) string {
	start, stop := -1, -1

	_ = ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}

		if c.Type() == ast.TypeBlock {
			lines := c.Lines()
			for i := 0; i < lines.Len(); i++ {
				s := lines.At(i)
				if start < 0 || s.Start < start {
					start = s.Start
				}

				if s.Stop > stop {
					stop = s.Stop
				}
			}
		}

		if t, ok := c.(*ast.Text); ok {
			if start < 0 || t.Segment.Start < start {
				start = t.Segment.Start
			}

			if t.Segment.Stop > stop {
				stop = t.Segment.Stop
			}
		}

		return ast.WalkContinue, nil
	})

	if start < 0 || stop <= start || stop > len(src) {
		return n.Kind().String()
	}

	return n.Kind().String() + ":" + strings.Join(strings.Fields(string(src[start:stop])), " ")
}
