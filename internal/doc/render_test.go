package doc

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSplitAndTitle(t *testing.T) {
	m, md := Split("---\ntitle: We break even\nkicker: For acme\nlang: ru\n---\n# Heading\n\ntext\n")
	assert.Equal(t, "We break even", m.Title)
	assert.Equal(t, "For acme", m.Kicker)
	assert.Equal(t, "ru", m.lang())
	assert.Equal(t, "# Heading\n\ntext\n", md)

	assert.Equal(t, "We break even", TitleOf("---\ntitle: We break even\n---\n# Other\n", "x"))
	assert.Equal(t, "Other", TitleOf("intro\n\n# Other #\n", "x"))
	assert.Equal(t, "x", TitleOf("no heading\n", "x"))

	m, md = Split("---\n: not yaml [\n---\nbody\n")
	assert.Empty(t, m.Title)
	assert.Contains(t, md, "not yaml", "front matter that does not parse stays in the text")
}

func render(t *testing.T, body string, p Page) string {
	t.Helper()

	r, err := HTML(body, p)
	require.NoError(t, err)

	return r.HTML
}

func TestHTMLDrawsTheBlocks(t *testing.T) {
	page := render(t, "---\ntitle: Plan for acme\nkicker: For alex\n---\n"+
		"```kpi\n!$12.5K | a month | from January\n9 | later\n```\n\n"+
		"```steps\nSign | Q1 | contract\n!Build | Q2\n```\n\n"+
		"```bars\nmax=100\n!Done | 26 | 26%\nWeek | 53\n```\n\n"+
		"```flow\n# Chain\nsignal -> !merge -> check\n```\n\n"+
		"```decide\ndo | Routes | main step | 1h\nlater | Evals | no data\nskip | Ranking | too few\n```\n\n"+
		"```go\nfmt.Println(\"<x>\")\n```\n", Page{Mode: Print})

	for _, want := range []string{`<div class="kicker">For alex</div>`, `<h1>Plan for acme</h1>`,
		`<div class="kpi hl"><div class="v">$12.5K</div>`, `<ol class="steps n2">`, `<li class="hl"><div class="t">Build</div>`,
		`style="width:26.0%"`, `<span class="node hl">merge</span>`, `<span class="tag do">Do</span><span class="n">1</span>`,
		`<span class="tag later">Later</span><span class="n">1</span>`, `<span class="tag skip">Skip</span><span class="n">1</span>`, `<td class="dc">1h</td>`,
		"<code class=\"language-go\">fmt.Println(&#34;&lt;x&gt;&#34;)\n</code>", `@font-face`, `data:font/woff2;base64,`,
		`@bottom-left { content: "Plan for acme · draft";`} {
		assert.Contains(t, page, want)
	}
}

func TestHTMLCalloutsTablesAndPages(t *testing.T) {
	page := render(t, "# Report\n\n> [!WARNING] Mind the gap\n> the *rest* stays\n\n> [!ASK]\n> one line\n\n"+
		"> plain quote\n\n| Item | Cost | Note |\n|---|---|---|\n| a | $10 | x |\n| b | 1 200 | y |\n| Total | $1 210 | |\n\n"+
		"<!-- pagebreak -->\n\n<!-- landscape -->\n\nwide\n\n<!-- portrait -->\n", Page{Mode: Print})

	assert.Contains(t, page, `<blockquote class="callout warning">`)
	assert.Contains(t, page, `<p class="ct">Mind the gap</p>`)
	assert.Contains(t, page, `the <em>rest</em> stays`)
	assert.NotContains(t, page, "[!WARNING]")
	assert.Contains(t, page, `<blockquote class="callout ask">`)
	assert.Contains(t, page, "<blockquote>\n<p>plain quote</p>")
	assert.Contains(t, page, `<td style="text-align:right">$10</td>`, "a column of numbers is right-aligned")
	assert.Contains(t, page, `<td>a</td>`)
	assert.Contains(t, page, `<tr class="total">`)
	assert.Contains(t, page, `<div class="pagebreak"></div>`)
	assert.Contains(t, page, `<section class="sheet wide">`)
	assert.Contains(t, page, `<section class="sheet tall">`)
}

func TestHTMLLeavesOutRawHTMLAndDangerousLinks(t *testing.T) {
	page := render(t, "# x\n\n<script>alert(1)</script>\n\ntext <img src=x onerror=alert(1)> [a](javascript:alert(1))\n\n"+
		"```kpi\n<b>bold</b> | [l](javascript:x)\n```\n", Page{Mode: Print})

	assert.NotContains(t, page, "<script>")
	assert.NotContains(t, page, "onerror")
	assert.NotContains(t, page, "javascript:")
	assert.NotContains(t, page, "<b>bold</b>")
}

func TestHTMLMarksWhatChangedOnAScreen(t *testing.T) {
	old := Revision{N: 1, Body: "# Plan\n\nkept paragraph\n\nold paragraph\n\n- a\n- b\n"}
	cur := Revision{N: 2, Doc: "plan", Body: "# Plan\n\nkept   paragraph\n\nnew paragraph\n\n- a\n- b\n- c\n"}

	r, err := HTML(cur.Body, Page{Mode: Screen, Rev: &cur, Since: &old, FontURL: "/f/", Nav: "<nav>bar</nav>"})
	require.NoError(t, err)

	assert.Equal(t, 2, r.Changed, "the new paragraph and the longer list; folded spaces are no change")
	assert.Contains(t, r.HTML, `<p class="chg">new paragraph</p>`)
	assert.Contains(t, r.HTML, "<p>kept   paragraph</p>")
	assert.Contains(t, r.HTML, `<ul class="chg">`)
	assert.Contains(t, r.HTML, "<nav>bar</nav>")
	assert.Contains(t, r.HTML, "url(/f/Inter-normal-latin.woff2)")

	printed, err := HTML(cur.Body, Page{Mode: Print, Rev: &cur, Since: &old})
	require.NoError(t, err)
	assert.Zero(t, printed.Changed, "a PDF is the revision as it is, unmarked")
	assert.NotContains(t, printed.HTML, "<nav>")
}

func TestRevLabelAndLanguage(t *testing.T) {
	r := &Revision{N: 3, Rev: "3f2a9c1b0d4e5f6a", At: t0}
	assert.Contains(t, RevLabel(r, "en"), "rev 3 · 3f2a9c1b0d4e · ")
	assert.Contains(t, RevLabel(r, "ru"), "ред. 3 · 3f2a9c1b0d4e · ")
	assert.Equal(t, "draft", RevLabel(nil, "en"))

	page := render(t, "# Отчёт\n\nЭто текст по-русски.\n\n```decide\nделаем | Роуты | главное\n```\n", Page{Mode: Print})
	assert.Contains(t, page, `<html lang="ru">`)
	assert.Contains(t, page, `<span class="tag do">Делаем</span>`)
	assert.Contains(t, page, `content: "Отчёт · черновик"`)
}

func TestFontIsOnlyAnEmbeddedOne(t *testing.T) {
	data, ok := Font("Inter-normal-cyrillic.woff2")
	assert.True(t, ok)
	assert.NotEmpty(t, data)

	_, ok = Font("../store.go")
	assert.False(t, ok)
}

func TestContactSheetPutsPagesInRows(t *testing.T) {
	dir := t.TempDir()

	var pages []string

	for i := range 5 {
		img := image.NewRGBA(image.Rect(0, 0, 20, 30))
		img.Set(0, 0, color.Black)

		p := filepath.Join(dir, "p-"+string(rune('1'+i))+".png")
		f, err := os.Create(p)
		require.NoError(t, err)
		require.NoError(t, png.Encode(f, img))
		require.NoError(t, f.Close())

		pages = append(pages, p)
	}

	out := filepath.Join(dir, "sheet.png")
	require.NoError(t, contactSheet(pages, out, 4))

	f, err := os.Open(out)
	require.NoError(t, err)

	defer func() { _ = f.Close() }()

	cfg, err := png.DecodeConfig(f)
	require.NoError(t, err)
	assert.Equal(t, 4*20+5*16, cfg.Width)
	assert.Equal(t, 2*30+3*16, cfg.Height)
	assert.Equal(t, 12, pageNum("/x/p-12.png"))
	assert.True(t, strings.HasSuffix(out, "sheet.png"))
}

func TestFindPrinterPrefersTheNamedChrome(t *testing.T) {
	t.Setenv("ZMINA_CHROME", "/nowhere/chrome")

	_, err := FindPrinter()
	assert.ErrorContains(t, err, "$ZMINA_CHROME")

	t.Setenv("ZMINA_CHROME", "")

	defer func(l func(string) (string, error), s func(string) (os.FileInfo, error)) { lookPath, statFile = l, s }(lookPath, statFile)

	lookPath = func(n string) (string, error) {
		if n == "weasyprint" {
			return "/bin/weasyprint", nil
		}

		return "", os.ErrNotExist
	}
	statFile = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }

	p, err := FindPrinter()
	require.NoError(t, err)
	assert.Equal(t, "weasyprint", p.Kind)

	lookPath = func(string) (string, error) { return "", os.ErrNotExist }

	_, err = FindPrinter()
	assert.ErrorContains(t, err, "install Google Chrome")
}

func TestThemeAndAccentComeFromTheFrontMatter(t *testing.T) {
	page := render(t, "# Plan\n", Page{})
	assert.Contains(t, page, `<body class="print t-editorial">`, "no theme: the default")
	assert.Contains(t, page, "html { background: #f4f1ea; }", "the margins get the theme's paper")

	page = render(t, "---\ntheme: Night\naccent: '#2f7d4f'\n---\n# Plan\n", Page{Mode: Screen})
	assert.Contains(t, page, `<body class="screen t-night">`)
	assert.Contains(t, page, "html { background: #111113; }")
	assert.Contains(t, page, "body.t-night { --accent: #2f7d4f; }")

	page = render(t, "---\ntheme: neon\naccent: 'red; } body { display: none'\n---\n# Plan\n", Page{})
	assert.Contains(t, page, `t-editorial`, "a theme that is not one is the default")
	assert.NotContains(t, page, "--accent: red", "an accent that is not a hex colour is not put in the style")
	assert.NotContains(t, page, "display: none")

	page = render(t, "```decide\ndo | ship it | it works\n```\n", Page{})
	assert.Contains(t, page, `<span class="n">1</span>`, "the count of a verdict is its own span")
}

// A change is what the reader sees: the front matter's header, a title a callout makes, a link's address, a block
// gone. Each was missed when only the Markdown source of the blocks still there was compared.
func TestHTMLMarksEveryChangeTheReaderSees(t *testing.T) {
	for _, tc := range []struct{ name, old, new, mark string }{
		{"front matter", "---\ntitle: Approved\n---\nSame body\n", "---\ntitle: Rejected\n---\nSame body\n",
			`<header class="dochead chg">`},
		{"callout title", "> [!ASK] Approve payment\n", "> [!ASK] Reject payment\n", `class="callout ask chg"`},
		{"link address", "[Pay][vendor]\n\n[vendor]: https://example.com/a\n",
			"[Pay][vendor]\n\n[vendor]: https://example.com/b\n", `<p class="chg">`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old, cur := Revision{N: 1, Body: tc.old}, Revision{N: 2, Body: tc.new}

			r, err := HTML(cur.Body, Page{Mode: Screen, Rev: &cur, Since: &old})
			require.NoError(t, err)
			assert.Equal(t, 1, r.Changed)
			assert.Zero(t, r.Removed, "a changed block is no removed one")
			assert.Contains(t, r.HTML, tc.mark)

			if tc.name != "front matter" {
				assert.Contains(t, r.HTML, "<summary>earlier text: 1 blocks</summary>", "the text it had, folded")
			}
		})
	}
}

func TestHTMLShowsABlockGoneWhereItWas(t *testing.T) {
	old := Revision{N: 1, Body: "# Plan\n\nOnly after approval.\n\nkept\n\nlast words\n"}
	cur := Revision{N: 2, Body: "# Plan\n\nkept\n"}

	r, err := HTML(cur.Body, Page{Mode: Screen, Rev: &cur, Since: &old})
	require.NoError(t, err)
	assert.Zero(t, r.Changed)
	assert.Equal(t, 2, r.Removed)

	gone := strings.Index(r.HTML, `<details class="gone"><summary>removed: 1 blocks</summary>`)
	require.Positive(t, gone)
	assert.Less(t, strings.Index(r.HTML, "<h1"), gone)
	assert.Less(t, gone, strings.Index(r.HTML, "Only after approval."))
	assert.Less(t, strings.Index(r.HTML, "Only after approval."), strings.Index(r.HTML, "<p>kept</p>"),
		"shown before the block that follows it")
	assert.Less(t, strings.Index(r.HTML, "<p>kept</p>"), strings.Index(r.HTML, "last words"), "one at the end")

	printed, err := HTML(cur.Body, Page{Mode: Print, Rev: &cur, Since: &old})
	require.NoError(t, err)
	assert.NotContains(t, printed.HTML, "Only after approval.", "a PDF is the revision as it is")
}
