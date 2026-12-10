package board

import (
	"fmt"
	"strings"
)

// TextCard is a card of the plain families as lines: the head line (id and what it is), the details, the one command
// to act. zmina show prints it; the cockpit's /api/items serves it as it is.
type TextCard struct {
	Head  string   `json:"head"`
	Lines []string `json:"lines,omitempty"`
	Act   string   `json:"act,omitempty"`
}

// String is the card as lines: the head, each detail indented, the command last.
func (c TextCard) String() string {
	var b strings.Builder

	fmt.Fprintln(&b, c.Head)

	for _, l := range c.Lines {
		if l != "" {
			fmt.Fprintln(&b, "  "+l)
		}
	}

	if c.Act != "" {
		fmt.Fprintln(&b, "  act: "+c.Act)
	}

	return b.String()
}
