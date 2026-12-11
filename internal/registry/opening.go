package registry

import (
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Opening is the line that started a session's last turn: what it was (Trigger*), who sent it, the task it was about
// and its first words. The words never carry zmina's channel tag, which is the start's secret.
type Opening struct {
	At      time.Time `json:"at,omitzero"`
	Trigger string    `json:"trigger"`
	// From is the sending session of a peer message.
	From string `json:"from,omitempty"`
	// Task is the task the line is about: the one zmina labels it with ([zmina T-5] ...), else the first it names (a
	// line another role queued: "Rebase T-5 on main"); empty when it names none.
	Task string `json:"task,omitempty"`
	Head string `json:"head,omitempty"`
}

// openingHeadMax is how many characters of the line an Opening keeps.
const openingHeadMax = 120

var (
	// lineTask is the task zmina names in front of a line it types: [zmina T-5] or [zmina T-5, scheduled].
	lineTask = regexp.MustCompile(`\[zmina (T-[0-9]+)(?:, scheduled)?\]`)
	// namedTask is a task named anywhere in a line's words.
	namedTask = regexp.MustCompile(`\b(T-[0-9]+)\b`)
	// anyTag is zmina's channel tag wherever it stands: it is cut out of a head even in the middle of a joined text.
	anyTag = regexp.MustCompile(`\[zmina:[a-z2-7]{12}\](?:\s+\[again [0-9]+\])?`)
	// lineLabel is zmina's label in front of a line, kept out of the head: [zmina], [zmina T-5], [zmina chat id].
	lineLabel = regexp.MustCompile(`^\[zmina(?: [^\]]*)?\]\s*`)
	// peerEnvelope is the wrapper a peer message's text comes in.
	peerEnvelope = regexp.MustCompile(`(?s)^<cross-session-message[^>]*>\s*(.*?)\s*(?:</cross-session-message>)?$`)
	spaces       = regexp.MustCompile(`\s+`)
)

// opening is the newest line of lines that started a turn of the conversation, nil when none is in them. A finished
// background agent and a compaction's summary carry on the turn before them: the line that started that one counts.
// A command typed at the prompt (/compact, /clear) starts no work.
func opening(lines []line) *Opening {
	for i := len(lines) - 1; i >= 0; i-- {
		l := &lines[i]
		if l.Type != "user" {
			continue
		}

		trigger, from, _ := l.classify()
		if trigger == "" || trigger == TriggerAgent || trigger == TriggerCompact {
			continue
		}

		text := strings.TrimSpace(l.text())
		if trigger == TriggerOwner && strings.HasPrefix(text, "<") {
			continue
		}

		o := &Opening{At: l.Timestamp, Trigger: trigger, From: from}
		o.Task, o.Head = openingWords(text)

		return o
	}

	return nil
}

// openingWords is the task a line names and its first words without zmina's tags and wrappers.
func openingWords(text string) (task, head string) {
	task, text = openingText(text)

	if utf8.RuneCountInString(text) > openingHeadMax {
		r := []rune(text)
		text = strings.TrimSpace(string(r[:openingHeadMax-1])) + "…"
	}

	return task, text
}

// PromptText is a prompt's text as a twin is told it: without zmina's tags and wrappers, never the channel tag, its spaces folded.
func PromptText(text string) string {
	_, body := openingText(strings.TrimSpace(text))

	return body
}

// openingText is the task a line names and its whole text without zmina's tags and wrappers, its spaces folded: never the channel
// tag, which is the start's secret.
func openingText(text string) (task, body string) {
	if body, ok := strings.CutPrefix(text, peerWrapHead); ok {
		text = body
		if i := strings.LastIndex(text, peerWrapTail); i >= 0 {
			text = text[:i]
		}
	}

	text = anyTag.ReplaceAllString(text, "")
	if m := peerEnvelope.FindStringSubmatch(strings.TrimSpace(text)); m != nil {
		text = m[1]
	}

	if m := lineTask.FindStringSubmatch(text); m != nil {
		task = m[1]
	} else if m := namedTask.FindStringSubmatch(text); m != nil {
		task = m[1]
	}

	text = crossingMark.ReplaceAllString(strings.TrimSpace(text), "")
	text = lineLabel.ReplaceAllString(text, "")
	text = strings.TrimSpace(spaces.ReplaceAllString(text, " "))

	return task, text
}
