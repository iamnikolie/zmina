package doc

import (
	"bytes"
	"fmt"
	"html"
	"io"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

// changes is what a screen page marks against the revision the owner read: blocks new or changed, blocks gone.
type changes struct {
	changed, removed int
	// header: the title, kicker, subtitle or meta line of the front matter changed.
	header bool
	// gone are the blocks of the old revision no longer there, as HTML, by the new block they stood before (nil: at
	// the end).
	gone map[ast.Node]gone
}

// gone is a run of old blocks with nothing like them in the new revision: replaced, when new blocks stand where
// they stood (the earlier text of a changed block), else removed.
type gone struct {
	blocks   []string
	replaced bool
}

// compare lines the top-level blocks of the old revision up with the new one's by what they render to (so a title a
// callout makes, a table's cells or a block's numbers count, not only the source's words), marks a new block that
// matches none as changed, and keeps the old blocks that match none to show where they were.
func compare(m goldmark.Markdown, oldBody string, root ast.Node, src []byte) (changes, error) {
	_, oldMD := Split(oldBody)
	oldSrc := []byte(oldMD)
	oldRoot := m.Parser().Parse(text.NewReader(oldSrc))

	olds, oldKeys, oldHTML, err := renderBlocks(m, oldRoot, oldSrc)
	if err != nil {
		return changes{}, err
	}

	news, newKeys, _, err := renderBlocks(m, root, src)
	if err != nil {
		return changes{}, err
	}

	keep := common(oldKeys, newKeys)
	c := changes{gone: map[ast.Node]gone{}}

	i, j := 0, 0
	for _, k := range append(keep, [2]int{len(olds), len(news)}) {
		// Between two blocks both revisions keep: the old ones went, the new ones came. As many as came replaced
		// as many that went; the rest were removed.
		if went, came := k[0]-i, k[1]-j; went > 0 {
			var at ast.Node
			if j < len(news) {
				at = news[j]
			}

			c.gone[at] = gone{blocks: oldHTML[i:k[0]], replaced: came > 0}
			c.removed += max(0, went-came)
		}

		for ; j < k[1]; j++ {
			addClass(news[j], "chg")
			c.changed++
		}

		i, j = k[0]+1, k[1]+1
	}

	return c, nil
}

// renderBlocks is each top-level block that says something, its HTML with the spaces folded (what two revisions
// compare) and its HTML as is; the comment lines that break or turn pages are layout, not text, and are left out.
func renderBlocks(m goldmark.Markdown, root ast.Node, src []byte) (nodes []ast.Node, keys, out []string, err error) {
	for n := root.FirstChild(); n != nil; n = n.NextSibling() {
		if n.Kind() == ast.KindHTMLBlock {
			continue
		}

		var b bytes.Buffer
		if err := m.Renderer().Render(&b, src, n); err != nil {
			return nil, nil, nil, err
		}

		nodes = append(nodes, n)
		keys = append(keys, string(bytes.Join(bytes.Fields(b.Bytes()), []byte(" "))))
		out = append(out, b.String())
	}

	return nodes, keys, out, nil
}

// common is the longest common subsequence of a and b, as pairs of indexes in order.
func common(a, b []string) [][2]int {
	n, m := len(a), len(b)

	l := make([][]int, n+1)
	for i := range l {
		l[i] = make([]int, m+1)
	}

	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			switch {
			case a[i] == b[j]:
				l[i][j] = l[i+1][j+1] + 1
			case l[i+1][j] >= l[i][j+1]:
				l[i][j] = l[i+1][j]
			default:
				l[i][j] = l[i][j+1]
			}
		}
	}

	var out [][2]int

	for i, j := 0, 0; i < n && j < m; {
		switch {
		case a[i] == b[j]:
			out = append(out, [2]int{i, j})
			i++
			j++
		case l[i+1][j] >= l[i][j+1]:
			i++
		default:
			j++
		}
	}

	return out
}

// render writes the page's blocks, with the blocks gone folded in where they stood.
func (c changes) render(w io.Writer, m goldmark.Markdown, root ast.Node, src []byte, lang string) error {
	for n := root.FirstChild(); n != nil; n = n.NextSibling() {
		writeGone(w, c.gone[n], lang)

		if err := m.Renderer().Render(w, src, n); err != nil {
			return err
		}
	}

	writeGone(w, c.gone[nil], lang)

	return nil
}

func writeGone(w io.Writer, g gone, lang string) {
	if len(g.blocks) == 0 {
		return
	}

	what := word(lang, "removed")
	if g.replaced {
		what = word(lang, "earlier")
	}

	_, _ = fmt.Fprintf(w, "<details class=\"gone\"><summary>%s: %d %s</summary>\n<div class=\"gone-body\">",
		html.EscapeString(what), len(g.blocks), html.EscapeString(word(lang, "blocks")))

	for _, b := range g.blocks {
		_, _ = io.WriteString(w, b+"\n")
	}

	_, _ = io.WriteString(w, "</div></details>\n")
}
