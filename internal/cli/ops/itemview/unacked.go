package itemview

import (
	"fmt"
	"io"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
)

// PrintUnacked prints the lines delivered and not acked, one row each: id, role, since when, the text in one clipped line
// (full: whole, as it was given).
func PrintUnacked(out io.Writer, list []shift.Ack, indent string, full bool) {
	for _, p := range list {
		when := "queued"
		if !p.First.IsZero() {
			when = "since " + p.First.Local().Format("Mon 15:04")
			if p.Renotes > 0 {
				when += fmt.Sprintf(", %d %s scheduled", p.Renotes, txt.Plural(p.Renotes, "repeat", "repeats"))
			}
			if p.Capped() {
				when += " (repeat limit reached)"
			}
		}

		text := p.Text
		if !full {
			text = txt.Clip(cli.OneLine(text), 120)
		}

		fmt.Fprintf(out, "%s%s  %s  %s  %s\n", indent, p.ID, p.Role, when, text)
	}
}
