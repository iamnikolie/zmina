package doc

import (
	"bufio"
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
	// header: the title, kicker, subtitle or meta line of the front matter changed and the page has a header to mark.
	header bool
	// approx: the blocks were too many to match exactly, and the marks may be more than what changed.
	approx bool
	// headGone is the old header when it changed or went, shown under the page's header (or in its place).
	headGone gone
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

// compare lines the top-level blocks of the old revision up with the new one's by the HTML they render to, byte for
// byte (so a title a callout makes, a table's cells, an attribute, a block's numbers and any space the page keeps
// count, not only the source's words; a change of the source that renders the same is none), marks a new block that matches none as changed, and keeps the old blocks that match none to show where
// they were. The header the front matter makes is one more block, ahead of the rest.
func compare(m goldmark.Markdown, oldBody string, meta Meta, root ast.Node, src []byte) (changes, error) {
	oldMeta, oldMD := Split(oldBody)
	oldSrc := []byte(oldMD)
	oldRoot := m.Parser().Parse(text.NewReader(oldSrc))

	olds, oldHTML, err := renderBlocks(m, oldRoot, oldSrc)
	if err != nil {
		return changes{}, err
	}

	news, newHTML, err := renderBlocks(m, root, src)
	if err != nil {
		return changes{}, err
	}

	keep, exact := common(oldHTML, newHTML)
	c := changes{gone: map[ast.Node]gone{}, approx: !exact}

	if was, is := headerHTML(oldMeta, ""), headerHTML(meta, ""); was != is {
		switch {
		case is == "":
			c.headGone = gone{blocks: []string{was}}
			c.removed++
		case was == "":
			c.header = true
			c.changed++
		default:
			c.headGone = gone{blocks: []string{was}, replaced: true}
			c.header = true
			c.changed++
		}
	}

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

// renderBlocks is each top-level block that says something and its HTML; the comment lines that break or turn pages
// are layout, not text, and are left out.
func renderBlocks(m goldmark.Markdown, root ast.Node, src []byte) (nodes []ast.Node, out []string, err error) {
	// One buffered writer for every block: the renderer wraps a writer that is not one in a new 4 KiB buffer.
	var b bytes.Buffer

	bw := bufio.NewWriter(&b)

	for n := root.FirstChild(); n != nil; n = n.NextSibling() {
		if n.Kind() == ast.KindHTMLBlock {
			continue
		}

		b.Reset()

		if err := m.Renderer().Render(bw, src, n); err != nil {
			return nil, nil, err
		}

		if err := bw.Flush(); err != nil {
			return nil, nil, err
		}

		nodes = append(nodes, n)
		out = append(out, b.String())
	}

	return nodes, out, nil
}

// lcsCells is how many cells the exact match may fill (4 MiB of int32) for the blocks between the ends both
// revisions share; past it the match is a greedy one, in order, that takes linear memory.
const lcsCells = 1 << 20

// common is a longest common subsequence of a and b, as pairs of indexes in order. The blocks both start and end with
// are matched first; what is left between is matched exactly when it fits lcsCells, else greedily (each block of b
// takes the next equal block of a), so a document of thousands of blocks costs memory in proportion to its size.
// exact is false when the greedy match was taken: it may mark more than changed.
func common(a, b []string) (out [][2]int, exact bool) {
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		out = append(out, [2]int{pre, pre})
		pre++
	}

	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}

	midA, midB := a[pre:len(a)-suf], b[pre:len(b)-suf]

	var mid [][2]int
	if exact = len(midA)*len(midB) <= lcsCells; exact {
		mid = lcs(midA, midB)
	} else {
		mid = greedy(midA, midB)
	}

	for _, p := range mid {
		out = append(out, [2]int{pre + p[0], pre + p[1]})
	}

	for k := suf; k > 0; k-- {
		out = append(out, [2]int{len(a) - k, len(b) - k})
	}

	return out, exact
}

// lcs is the exact longest common subsequence, in a table of (len(a)+1)×(len(b)+1) cells.
func lcs(a, b []string) [][2]int {
	n, m := len(a), len(b)
	w := m + 1
	l := make([]int32, (n+1)*w)

	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			switch {
			case a[i] == b[j]:
				l[i*w+j] = l[(i+1)*w+j+1] + 1
			case l[(i+1)*w+j] >= l[i*w+j+1]:
				l[i*w+j] = l[(i+1)*w+j]
			default:
				l[i*w+j] = l[i*w+j+1]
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
		case l[(i+1)*w+j] >= l[i*w+j+1]:
			i++
		default:
			j++
		}
	}

	return out
}

// greedy matches each block of b, in order, with the first equal block of a after the last one matched.
func greedy(a, b []string) [][2]int {
	at := map[string][]int{}
	for i, k := range a {
		at[k] = append(at[k], i)
	}

	var out [][2]int

	last := -1
	for j, k := range b {
		idx := at[k]
		for len(idx) > 0 && idx[0] <= last {
			idx = idx[1:]
		}

		at[k] = idx

		if len(idx) > 0 {
			last = idx[0]
			out = append(out, [2]int{last, j})
			at[k] = idx[1:]
		}
	}

	return out
}

// render writes the page's blocks, with the blocks gone folded in where they stood.
func (c changes) render(out io.Writer, m goldmark.Markdown, root ast.Node, src []byte, lang string) error {
	w := bufio.NewWriter(out)

	for n := root.FirstChild(); n != nil; n = n.NextSibling() {
		writeGone(w, c.gone[n], lang)

		if err := m.Renderer().Render(w, src, n); err != nil {
			return err
		}
	}

	writeGone(w, c.gone[nil], lang)

	return w.Flush()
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
