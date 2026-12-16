package cli

import (
	"regexp"
	"strings"

	"github.com/iamnikolie/zmina/internal/txt"
)

// PlainWord is a word a shell takes as it is, with no quotes.
var PlainWord = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./~-]+$`)

// ShellWord is a word as a shell takes it whole: quoted unless it is plain (dev#2 and ~ are not in zsh).
func ShellWord(w string) string {
	if PlainWord.MatchString(w) && !strings.HasPrefix(w, "~") && !strings.Contains(w, "#") {
		return w
	}

	return txt.QuoteArg(w)
}

// DispatcherWord is the word zmina send takes for this crew's dispatcher, whatever its key.
const DispatcherWord = "dispatcher"
