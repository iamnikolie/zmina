package board

import (
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/txt"
)

// CardContext is a card said at more length for the owner.
type CardContext struct {
	What    string   `json:"what"`
	Why     string   `json:"why"`
	Answers []string `json:"answers"`
	Advice  string   `json:"advice"`
}

// ContextPrompt is what the model is given: the card as the board has it, and how to say it.
func ContextPrompt(d CardDetail, lang string) string {
	var b strings.Builder

	fmt.Fprintf(&b, "You help the owner of an AI team answer one thing that waits on him. He is busy, does not read the "+
		"team's internal notes, and the short line he was shown was not enough. Write every field in the language with "+
		"the code %q: everyday words, short sentences, concrete. No task, work or ask ids, commit hashes, file paths, "+
		"commands or role jargon; explain any term he may not know in a few words. Do not invent what the text does not "+
		"say: when something is not known, say so.\n\nFields:\n"+
		"- what: what this is about, 1-3 sentences, with the background he needs.\n"+
		"- why: why he is asked now and what stands until he answers, 1-2 sentences.\n"+
		"- answers: for each answer he can give (the options below, else yes and no), one line: the answer, a dash, what "+
		"follows from it.\n"+
		"- advice: what you would answer and why, one sentence; empty when the text gives no ground for one.\n\n"+
		"The card:\n", lang)
	fmt.Fprintf(&b, "Kind: %s\nTitle: %s\n", d.Kind, d.Title)

	if d.Project != "" {
		fmt.Fprintf(&b, "Project: %s\n", d.Project)
	}

	if d.State != "" {
		fmt.Fprintf(&b, "State: %s\n", d.State)
	}

	if d.On != "" {
		fmt.Fprintf(&b, "Waits on: %s\n", d.On)
	}

	if d.Asked != "" {
		fmt.Fprintf(&b, "As written for the team:\n%s\n", txt.ClipRunes(d.Asked, 6000))
	}

	if d.Note != "" {
		fmt.Fprintf(&b, "Latest note:\n%s\n", txt.ClipRunes(d.Note, 2000))
	}

	if n := d.Needs; n != nil {
		fmt.Fprintf(&b, "Asked of the owner: %s\n", txt.ClipRunes(strings.TrimSpace(n.Title+"\n"+n.Text+"\n"+n.Note), 4000))

		if n.Rec != "" {
			fmt.Fprintf(&b, "The team recommends: %s (%s)\n", n.Rec, n.Reason)
		}

		if len(n.Options) > 0 {
			fmt.Fprintf(&b, "Options: %s\n", strings.Join(n.Options, " | "))
		}
	}

	return b.String()
}
