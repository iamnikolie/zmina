package cli

import (
	"encoding/json"
	"os"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/plain"
)

// UISettingsPath is where the owner's choices for the cockpit are kept, his language among them; a variable so tests can
// move it.
var UISettingsPath = func() string { return crew.ExpandHome("~/.zmina/ui-settings.json") }

// OwnerLang is the language the owner reads: the one he chose in the cockpit on this machine, else the crew's owner_lang;
// empty when neither is set.
func OwnerLang(c *crew.Crew) string {
	var s struct {
		Lang string `json:"lang"`
	}

	if b, err := os.ReadFile(UISettingsPath()); err == nil {
		_ = json.Unmarshal(b, &s)
	}

	if s.Lang != "" {
		return s.Lang
	}

	return strings.TrimSpace(c.OwnerLang)
}

// PlainVersion is the version of the plain layer's prompts: a change to them that should remake what was made raises it.
const PlainVersion = "4:"

// PlainAskPrint is the version of an ask its plain entry is made from: one made from another reads as stale.
func PlainAskPrint(lang, title, text, rec, reason string, options []string) string {
	return plain.Print(PlainVersion+lang, title, text, rec, reason, strings.Join(options, "\x1f"))
}
