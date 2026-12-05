package cmd

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
)

// linesShowFixture is linesFixture with a doorbell's text stored for dev at now (two fixtures of one now print the same time, whatever
// second each was made in); it gives the crew file and the text's id.
func linesShowFixture(t *testing.T, now time.Time) (string, string) {
	t.Helper()

	file := linesFixture(t, now)

	c, err := crew.Load(file)
	require.NoError(t, err)

	return file, putBellAt(t, c, "dev", "1. look at the acme form (zmina S-3)\n2. then the login page (zmina S-4)", now)
}

// lines show takes a stored text's id or the S-n of a line that waits for its ack; with no id it lists the stored texts.
func TestLinesShowTakesAnInboxIDOrAnAckID(t *testing.T) {
	now := time.Now().Add(-time.Hour)
	file, id := linesShowFixture(t, now)

	out, _, code := zmCode(t, file, "", "lines", "show", id)
	require.Zero(t, code)
	assert.Contains(t, out, id+" · queue dev · "+now.Local().Format(time.DateTime)+" · ", "stored at the fixture's now")
	assert.Contains(t, out, "| 1. look at the acme form (zmina S-3)\n| 2. then the login page (zmina S-4)\n")

	c, err := crew.Load(file)
	require.NoError(t, err)

	fetched, err := os.ReadFile(c.Layout().DeliveryFetched("dev"))
	require.NoError(t, err)
	assert.Contains(t, string(fetched), `"id":"`+id+`"`, "reading a doorbell's text is its fetch")

	out, _, code = zmCode(t, file, "", "lines", "show", "S-2")
	require.Zero(t, code)
	assert.Regexp(t, `^S-2  qa  since .*  check the acme form\n$`, out)

	out, errOut, code := zmCode(t, file, "", "lines", "show", "S-9")
	assert.Equal(t, 1, code)
	assert.Empty(t, out)
	assert.Contains(t, errOut, "no line S-9 waits for an ack in this crew: acked or dropped (zmina lines unacked)")

	out, _, code = zmCode(t, file, "", "lines", "show")
	require.Zero(t, code)
	assert.True(t, strings.HasPrefix(out, id+"  "), out)
	assert.Contains(t, out, "  queue dev  ")
}

// The old names of lines show and lines receipts print what the new ones print, stdout, exit code and --json byte for
// byte, and say the new name once a day.
func TestInboxAndMessageOldNamesRunTheNewOnes(t *testing.T) {
	now := time.Now()

	for _, c := range []struct {
		old, new []string
		notice   string
	}{
		{[]string{"inbox"}, []string{"lines", "show"}, "zmina inbox is now zmina lines show\n"},
		{[]string{"inbox", "ls"}, []string{"lines", "show"}, "zmina inbox ls is now zmina lines show\n"},
		{[]string{"inbox", "show", "{id}"}, []string{"lines", "show", "{id}"}, "zmina inbox show is now zmina lines show\n"},
		{[]string{"inbox", "show", "in-ffffffffffff"}, []string{"lines", "show", "in-ffffffffffff"}, "zmina inbox show is now zmina lines show\n"},
		{[]string{"message"}, []string{"lines", "receipts"}, "zmina message is now zmina lines receipts\n"},
		{[]string{"message", "ls"}, []string{"lines", "receipts"}, "zmina message ls is now zmina lines receipts ls\n"},
		{[]string{"message", "show", "nope"}, []string{"lines", "receipts", "show", "nope"}, "zmina message show is now zmina lines receipts show\n"},
		{[]string{"message", "show", "nope", "--json"}, []string{"lines", "receipts", "show", "nope", "--json"}, "zmina message show is now zmina lines receipts show\n"},
		{[]string{"message", "read", "nope"}, []string{"lines", "receipts", "read", "nope"}, "zmina message read is now zmina lines receipts read\n"},
		{[]string{"message", "relayed", "nope"}, []string{"lines", "receipts", "relayed", "nope"}, "zmina message relayed is now zmina lines receipts relayed\n"},
		{[]string{"message", "retry", "nope"}, []string{"lines", "receipts", "retry", "nope"}, "zmina message retry is now zmina lines receipts retry\n"},
	} {
		want, id := linesShowFixture(t, now)
		got, _ := linesShowFixture(t, now)

		args := func(words []string) []string {
			return strings.Fields(strings.ReplaceAll(strings.Join(words, " "), "{id}", id))
		}

		wantOut, wantErr, wantCode := zmCode(t, want, "", args(c.new)...)
		gotOut, gotErr, gotCode := zmCode(t, got, "", args(c.old)...)
		wantOut, gotOut = strings.ReplaceAll(wantOut, want, "crew.yaml"), strings.ReplaceAll(gotOut, got, "crew.yaml")
		wantErr, gotErr = strings.ReplaceAll(wantErr, want, "crew.yaml"), strings.ReplaceAll(gotErr, got, "crew.yaml")

		assert.Equal(t, wantOut, gotOut, "%v", c.old)
		assert.Equal(t, wantCode, gotCode, "%v", c.old)
		assert.Equal(t, wantErr+c.notice, gotErr, "%v", c.old)
	}
}
