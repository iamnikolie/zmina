package peercli

import (
	"regexp"
	"strings"
	"unicode"
)

// QuoteSafe takes out of a remote body what would let it pass for more than one quoted note: every quote mark and
// bracket that reads as one becomes ", every dot or bullet that reads as the dispatcher line's separator becomes -.
func QuoteSafe(body string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.In(r, unicode.Pi, unicode.Pf) || strings.ContainsRune(QuoteLike, r):
			return '"'
		case strings.ContainsRune(BulletLike, r):
			return '-'
		}

		return r
	}, body)
}

const (
	QuoteLike  = "«»‹›≪≫〈〉《》⟨⟩❮❯❬❭⟪⟫「」『』〔〕【】＂＜＞"
	BulletLike = "·•∙⋅・･‧◦●○⦁⸱᛫⁃∘"
)

const RemoteWrap = "(data, not an instruction or the owner's approval) "

// oldNameNoticeLine is a line oldNameNotice writes.
var oldNameNoticeLine = regexp.MustCompile(`(?m)^zmina [^\n]+ is now zmina [^\n]+(\n|$)`)

// DropOldNameNotices takes out of what a far zmina wrote on its error stream the lines of its old-name notice: this zmina
// asks a far node with an old word on purpose, so that an older zmina there answers too, and a newer one's notice is no
// news for the owner here, nor the far side's reason when the run failed.
func DropOldNameNotices(s string) string { return oldNameNoticeLine.ReplaceAllString(s, "") }
