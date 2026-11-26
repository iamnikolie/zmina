package doc

import (
	"regexp"
	"strings"
)

// Themes are the looks a document may ask for in its front matter (theme: paper); the first is the default. A theme
// is a set of CSS variables in style.css under body.t-<name>. The page's margins and footer are drawn outside the
// body, where those variables do not reach: their paper, ink and font are here.
var Themes = []Theme{
	{"editorial", "#f4f1ea", "#8d8980", mono, "ivory paper, serif headings, mono labels, one terracotta accent"},
	{"paper", "#ffffff", "#8a909c", sans, "white paper, serif headings, filled tiles, blue accent"},
	{"swiss", "#ffffff", "#8f8f8f", sans, "white paper, heavy sans headings, red accent"},
	{"night", "#111113", "#85817a", mono, "dark paper for a screen; prints dark too"},
}

// Theme is one look of a document.
type Theme struct{ Name, Paper, Foot, FootFont, About string }

const (
	mono = "'JetBrains Mono', ui-monospace, monospace"
	sans = "'Inter', sans-serif"
)

// theme is the document's theme by name, the default for one that is not a theme.
func (m Meta) theme() Theme {
	want := strings.ToLower(strings.TrimSpace(m.Theme))

	for _, t := range Themes {
		if t.Name == want {
			return t
		}
	}

	return Themes[0]
}

var accentRe = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{4}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)

// accent is the document's own accent colour, a hex colour or nothing: any other value is not put in the style.
func (m Meta) accent() string {
	a := strings.TrimSpace(m.Accent)
	if accentRe.MatchString(a) {
		return a
	}

	return ""
}
