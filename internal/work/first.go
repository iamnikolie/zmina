package work

import (
	"fmt"
	"strings"
)

// FirstStep is the role and the asked text of a new work's first step: --step with --asked, or --plan's plan step.
func FirstStep(w Work, step, asked, plan string) (string, string) {
	if step != "" {
		return step, strings.TrimSpace(asked)
	}

	if plan == "" {
		return "", ""
	}

	return plan, fmt.Sprintf("The work %s %q is broad: first find what is wrong, or make the plan.\n\nWhy: %s\nDone when: %s\n\n"+
		"File each outcome it needs as a part of it, what changes for the owner and not the doing: zmina work new --parent %s "+
		"--title \"<what changes>\" --why \"<why>\" --done-when \"<check>\". Then put the list to the owner to trim: zmina todo add "+
		"--decide --work %s --rec \"go with the list\" \"<the parts, one a line, the first to do first>\". Close this step with your "+
		"handoff; the parts get their steps once he says.", w.ID, w.Title, w.Why, w.DoneWhen, w.ID, w.ID)
}
