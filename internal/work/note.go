package work

import "strings"

// NoteSuffix is a close's note as an event line ends with it: ", note: <note>", empty when there is none.
func NoteSuffix(note string) string {
	if note = strings.TrimSpace(note); note != "" {
		return ", note: " + note
	}

	return ""
}
