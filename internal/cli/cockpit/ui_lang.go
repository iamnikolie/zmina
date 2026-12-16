package cockpit

import (
	"net/http"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/localnode"
)

// The owner's language and the Claude namespace the cockpit's own model calls (Talk) run under.

// explainNamespace is the Claude namespace the cockpit's own model calls run under: the first crew here that names one, as its roles
// are logged in; "" is the default one.
func (a *area) explainNamespace() string {
	for _, c := range localnode.LocalCrews(a.ExtraCrew()) {
		if cf, err := crew.Load(c.Path); err == nil && cf.Namespace != "" {
			return crew.ExpandHome(cf.Namespace)
		}
	}

	return ""
}

// explainLang is the language the cockpit speaks to the owner in: the one chosen in the cockpit's settings, else its crew's
// owner_lang, else the first language the browser asks for, else English.
func explainLang(owner string, r *http.Request) string {
	if chosen := readUISettings().Lang; chosen != "" {
		return chosen
	}

	if owner = strings.TrimSpace(owner); owner != "" {
		return owner
	}

	first, _, _ := strings.Cut(r.Header.Get("Accept-Language"), ",")
	if first, _, _ = strings.Cut(first, ";"); strings.TrimSpace(first) != "" && first != "*" {
		return strings.TrimSpace(first)
	}

	return "en"
}
