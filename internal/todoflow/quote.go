package todoflow

import (
	"regexp"
	"strings"

	"github.com/iamnikolie/zmina/internal/shift"
)

// TurnHeadMax is how much of the question a line of an answer quotes, to name what it answers.
const TurnHeadMax = 120

// zminaOpen is a bracket that would open a line of zmina's (`[zmina`, with the spaces a sender may put in it).
var zminaOpen = regexp.MustCompile(`(?i)\[\s*zmina`)

// Quoted is a text of the owner's or a role's made fit to stand between « and » in a line a role reads: control characters gone, white
// space folded to single spaces, a session tag masked and the text cut to n characters (shift.QuoteN), the quotation marks that would end
// the quotation turned into single ones (so no word of it can leave it and read as zmina's own), and a bracket that would open a line of
// zmina's broken.
func Quoted(text string, n int) string {
	text = strings.NewReplacer("«", "‹", "»", "›").Replace(shift.QuoteN(text, n))

	return zminaOpen.ReplaceAllString(text, "(zmina")
}
