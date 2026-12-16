package messaging

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// queue ls leads each line with its words and puts the ids it carries after them; a line with no id reads as it did.
func TestQueueLineWordsBeforeIds(t *testing.T) {
	for name, tc := range map[string]struct{ in, short, full string }{
		"plain":         {"Review the change", "Review the change", "Review the change"},
		"head task id":  {"T-12 third commit 64c97cb (D-12 a-e: readout)", "third commit 64c97cb (D-12 a-e: readout) · T-12", ""},
		"signal":        {"S-12 mrs: two merge requests wait", "mrs: two merge requests wait · S-12", ""},
		"tail ack":      {"the review came back (zmina S-610)", "the review came back · S-610", ""},
		"both":          {"T-12 third commit (zmina S-610)", "third commit · T-12 · S-610", ""},
		"two acks":      {"a note and another (zmina S-1 S-2)", "a note and another · S-1 · S-2", ""},
		"still pending": {"the review (zmina S-4, still pending since Mon 9 Nov 12:00)", "the review · S-4", ""},
		"lesson":        {"LS-7 rule: wait for the build", "rule: wait for the build · LS-7", ""},
		"id only":       {"T-12", "T-12", ""},
		"id and tail":   {"S-3 (zmina S-3)", "S-3 (zmina S-3)", ""},
		"id mid-line":   {"look at T-5 first", "look at T-5 first", ""},
		"not an id":     {"D-12 is a design id", "D-12 is a design id", ""},
		"tail mid-line": {"(zmina S-9) is first", "(zmina S-9) is first", ""},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.short, queueLine(tc.in, false))

			if tc.full == "" {
				tc.full = tc.short
			}

			assert.Equal(t, tc.full, queueLine(tc.in, true))
		})
	}

	long := "T-9 " + strings.Repeat("word ", 60) + "(zmina S-8)"
	got := queueLine(long, false)
	assert.True(t, strings.HasSuffix(got, "… · T-9 · S-8"), "the ids survive the clip: %s", got)
	assert.Less(t, len([]rune(got)), 180)
	assert.Contains(t, queueLine("a\nb  c T-1", false), "a b c T-1")
}
