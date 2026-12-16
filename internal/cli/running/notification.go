package running

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli/ops/hookinput"
	"github.com/iamnikolie/zmina/internal/inbox"
	"github.com/iamnikolie/zmina/internal/peercli"
	"github.com/iamnikolie/zmina/internal/plugin"
)

// lastReply is the turn's last reply of a Stop hook's input; empty when it has none or it is not a string.
func lastReply(h hookinput.Input) string {
	var s string
	if json.Unmarshal(h.LastMessage, &s) != nil {
		return ""
	}

	return s
}

func outcome(r plugin.Result, timeout time.Duration) string {
	if r.OK() {
		return "taken"
	}

	return "failed (" + r.Reason(timeout) + ")"
}

func indent(s string) string { return "  " + strings.ReplaceAll(s, "\n", "\n  ") }

// entryShown is an entry's text as the page or the terminal shows it: a remote one through quoteSafe, control
// characters out of every one.
func entryShown(e inbox.Entry, text string) string {
	text = strings.Map(func(r rune) rune {
		if r != '\n' && (r < ' ' || r == 0x7f) {
			return -1
		}

		return r
	}, text)

	if e.Remote {
		return peercli.QuoteSafe(text)
	}

	return text
}
