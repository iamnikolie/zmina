package cmd

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/tasking"
	"github.com/iamnikolie/zmina/internal/findings"
	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/testgit"
)

// addRepo makes a second repository, name, beside the api one of reviewCrew.
func addRepo(t *testing.T, file, name string) {
	t.Helper()

	repo := filepath.Join(filepath.Dir(file), name)
	require.NoError(t, os.MkdirAll(repo, 0o700))
	testgit.Run(t, repo, "init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a"), []byte("a"), 0o600))
	testgit.Run(t, repo, "add", ".")
	testgit.Run(t, repo, "commit", "-q", "-m", "a")
}

// closedWorkTask records a task for dev with a worktree in repo, closes it as dev, and returns its id; its review is the next id.
func closedWorkTask(t *testing.T, file, repo string) string {
	t.Helper()

	as(t, "")

	out, _, err := zm(t, file, "task", "new", "dev", "--repo", repo, "--worktree", "fix the login form")
	require.NoError(t, err)

	id := strings.Fields(out)[0]
	commit(t, strings.Fields(strings.SplitN(out, "worktree ", 2)[1])[0], "work-"+id)
	closeAs(t, file, "dev", id)

	return id
}

// acceptWith closes review id as reviewer with an accept whose result has remaining in its remaining section, and returns what the
// command said.
func acceptWith(t *testing.T, file, id, remaining string) string {
	t.Helper()

	raw, err := json.Marshal(map[string]string{"summary": "good to go", "done": "read the diff", "remaining": remaining,
		"open_questions": "none", "artifacts": "none", "next_step": "merge"})
	require.NoError(t, err)

	path := filepath.Join(t.TempDir(), "review.json")
	require.NoError(t, os.WriteFile(path, raw, 0o600))

	return closeAs(t, file, "reviewer", id, "--verdict", "accept", "--result", path, "--note", "good to go, minor ones deferred")
}

func parkedItems(t *testing.T, file string) []later.Item {
	t.Helper()

	items, problems, err := cli.LaterStore(mustCrew(t, file)).Scan()
	require.NoError(t, err)
	require.Empty(t, problems)

	return items
}

const (
	minorsTwo = "F1 — minor — api/login.go:12. The comment says form, not page.\n" +
		"F2 — minor — api/login.go:40-44. The name is logged;\n  keep it short.\n" +
		"F3 — minor — api/login.go:9. A major rewrite of the helper would be cleaner."
	minorsNote = "Minor review findings: api\n" +
		"- T-1 api/login.go:12 — The comment says form, not page.\n" +
		"- T-1 api/login.go:40-44 — The name is logged; keep it short.\n" +
		"- T-1 api/login.go:9 — A major rewrite of the helper would be cleaner."
)

// An accept's minor findings go into one parked item for the repository; a line marked major, or marked with none, is not one, and
// a minor whose text says major is.
func TestAnAcceptParksItsMinorFindings(t *testing.T) {
	file := reviewCrew(t, reviewSeats, "auto_review: on\n")
	id := closedWorkTask(t, file, "api")
	require.Equal(t, "T-1", id)

	out := acceptWith(t, file, "T-2", minorsTwo+"\nF4 — major — api/login.go:55. The nil user is not checked.\nF5 — api/a.go:1. No severity.")
	assert.Contains(t, out, "review: 3 minor findings of T-1 parked in L-1 (zmina later ls --full)\n")

	items := parkedItems(t, file)
	require.Len(t, items, 1)
	assert.Equal(t, "L-1", items[0].ID)
	assert.Equal(t, later.Parked, items[0].State)
	assert.Equal(t, minorsNote, items[0].Text)
	assert.Equal(t, "zmina", items[0].By)
	assert.Contains(t, items[0].Key, "review-minors:")
	assert.True(t, strings.HasSuffix(items[0].Key, "/api"), items[0].Key)

	ev := eventsNamed(t, file, "review-minors")
	require.Len(t, ev, 1)
	assert.Equal(t, "T-2", ev[0].Task)
	assert.Equal(t, "3 minor findings of T-1 parked in L-1 (api)", ev[0].Detail)

	// The verdict is acted on as ever.
	assert.Equal(t, []string{"reviewer: T-1 accepted in review T-2 (round 1): good to go, minor ones deferred (zmina task show T-1)"},
		dispatcherLines(t, file))

	// The close run again (the ticker's beat, a retry) files nothing twice.
	acceptWith(t, file, "T-2", minorsTwo)
	assert.Equal(t, minorsNote, parkedItems(t, file)[0].Text)
	assert.Len(t, eventsNamed(t, file, "review-minors"), 1)
}

// A second accept for the repository appends to the same item; another repository has an item of its own.
func TestASecondAcceptAppendsAndAnotherRepoHasItsOwnItem(t *testing.T) {
	file := reviewCrew(t, reviewSeats, "auto_review: on\n")
	addRepo(t, file, "web")

	closedWorkTask(t, file, "api")
	acceptWith(t, file, "T-2", minorsTwo)

	closedWorkTask(t, file, "api")
	out := acceptWith(t, file, "T-4", "F1 — minor — api/cart.go:3. Rename the helper.")
	assert.Contains(t, out, "review: 1 minor finding of T-3 parked in L-1 ")

	closedWorkTask(t, file, "web")
	out = acceptWith(t, file, "T-6", "F1 — minor — web/page.js:8. A stale comment.")
	assert.Contains(t, out, "review: 1 minor finding of T-5 parked in L-2 ")

	items := parkedItems(t, file)
	require.Len(t, items, 2)
	assert.Equal(t, minorsNote+"\n- T-3 api/cart.go:3 — Rename the helper.", items[0].Text)
	assert.Equal(t, "Minor review findings: web\n- T-5 web/page.js:8 — A stale comment.", items[1].Text)
	assert.NotEqual(t, items[0].Key, items[1].Key)

	ev := eventsNamed(t, file, "review-minors")
	require.Len(t, ev, 3)
	assert.Equal(t, "1 minor finding of T-3 parked in L-1 (api)", ev[1].Detail)
	assert.Equal(t, "1 minor finding of T-5 parked in L-2 (web)", ev[2].Detail)
}

// An accept with no minor finding files nothing: a plain note, no F line, only findings of another severity.
func TestAnAcceptWithNoMinorsFilesNothing(t *testing.T) {
	file := reviewCrew(t, reviewSeats, "auto_review: on\n")

	closedWorkTask(t, file, "api")
	closeAs(t, file, "reviewer", "T-2", "--verdict", "accept", "--note", "fine")

	closedWorkTask(t, file, "api")
	acceptWith(t, file, "T-4", "Nothing to fix; the F1 case is covered.")

	closedWorkTask(t, file, "api")
	acceptWith(t, file, "T-6", "F1 — major — api/login.go:55. Not minor at all.\nF2 — api/b.go:1. No severity, but a minor typo.")

	assert.Empty(t, parkedItems(t, file))
	assert.Empty(t, eventsNamed(t, file, "review-minors"))
	assert.Len(t, dispatcherLines(t, file), 3, "each accept is told")
}

// An accept with no result keeps the minors of its note.
func TestAnAcceptsNoteWithMinorsIsRead(t *testing.T) {
	file := reviewCrew(t, reviewSeats, "auto_review: on\n")

	closedWorkTask(t, file, "api")
	closeAs(t, file, "reviewer", "T-2", "--verdict", "accept", "--note", "F1 — minor — api/login.go:3. A typo.\nF2 — major — api/login.go:4. Not this one.")

	items := parkedItems(t, file)
	require.Len(t, items, 1)
	assert.Equal(t, "Minor review findings: api\n- T-1 api/login.go:3 — A typo.", items[0].Text)
}

// An item taken or dropped is not reused: the next accept starts a new one, and the old one stays as it was closed.
func TestADroppedOrTakenItemIsNotReused(t *testing.T) {
	file := reviewCrew(t, reviewSeats, "auto_review: on\n")

	closedWorkTask(t, file, "api")
	acceptWith(t, file, "T-2", minorsTwo)

	_, errOut, err := zm(t, file, "later", "drop", "L-1", "--note", "not worth it")
	require.NoError(t, err, errOut)

	closedWorkTask(t, file, "api")
	out := acceptWith(t, file, "T-4", "F1 — minor — api/cart.go:3. Rename the helper.")
	assert.Contains(t, out, "parked in L-2 ")

	out, errOut, err = zm(t, file, "later", "take", "L-2", "dev")
	require.NoError(t, err, errOut)
	assert.Contains(t, out, "L-2 taken")

	closedWorkTask(t, file, "api")
	out = acceptWith(t, file, "T-7", "F1 — minor — api/cart.go:30. Another.")
	assert.Contains(t, out, "parked in L-3 ")

	items := parkedItems(t, file)
	require.Len(t, items, 3)
	assert.Equal(t, later.Dropped, items[0].State)
	assert.Equal(t, minorsNote, items[0].Text, "what was dropped is as it was")
	assert.Equal(t, later.Taken, items[1].State)
	assert.Equal(t, later.Parked, items[2].State)
	assert.Equal(t, "Minor review findings: api\n- T-6 api/cart.go:30 — Another.", items[2].Text)
}

// A result that does not split never holds the verdict back: the accept is told, the event says it was not read, nothing is parked.
func TestAMalformedResultNeverBlocksTheAccept(t *testing.T) {
	file := reviewCrew(t, reviewSeats, "auto_review: on\n")

	closedWorkTask(t, file, "api")
	out := acceptWith(t, file, "T-2", "F1 — minor — a.go:1. x\nF1 — minor — b.go:2. y")
	assert.Contains(t, out, "review: review T-2 accepted T-1\n")
	assert.NotContains(t, out, "parked")

	assert.Equal(t, "accept", readTask(t, file, "T-2").Review.Verdict)
	assert.Len(t, dispatcherLines(t, file), 1)
	assert.Empty(t, parkedItems(t, file))

	ev := eventsNamed(t, file, "review-minors")
	require.Len(t, ev, 1)
	assert.Contains(t, ev[0].Detail, "not read, nothing parked")
	assert.Contains(t, ev[0].Detail, "F1 comes twice")
}

// acceptNote closes review id as reviewer with an accept that has only the note, and returns what the command printed and said.
func acceptNote(t *testing.T, file, id, note string) (out, errOut string) {
	t.Helper()

	as(t, "reviewer")

	out, errOut, err := zm(t, file, "task", "done", id, "--verdict", "accept", "--note", note)
	require.NoError(t, err, errOut)
	as(t, "")

	return out, errOut
}

const namedNotInForm = "minors named but not in F-line form, nothing parked"

// A note that says it deferred minors, in no F line, parks nothing: the event says so, and the reviewer who closed it is told the form
// on stderr, one line. The verdict is acted on as ever, and a retry says nothing again.
func TestAnAcceptThatNamesMinorsInNoFLineSaysSo(t *testing.T) {
	file := reviewCrew(t, reviewSeats, "auto_review: on\n")
	closedWorkTask(t, file, "api")

	out, errOut := acceptNote(t, file, "T-2", "1 minor deferred: comment lags the code")
	assert.Contains(t, out, "review: review T-2 accepted T-1\n")
	assert.NotContains(t, out, "parked")
	assert.Equal(t, 1, strings.Count(errOut, "\n"), "one line: %q", errOut)
	assert.Contains(t, errOut, "review T-2")
	assert.Contains(t, errOut, "F<n> — minor — <file:line> — <text>")
	assert.Contains(t, errOut, "nothing was parked")

	ev := eventsNamed(t, file, "review-minors")
	require.Len(t, ev, 1)
	assert.Equal(t, "T-2", ev[0].Task)
	assert.Equal(t, namedNotInForm, ev[0].Detail)

	assert.Empty(t, parkedItems(t, file))
	assert.Equal(t, "accept", readTask(t, file, "T-2").Review.Verdict)
	assert.Len(t, dispatcherLines(t, file), 1)

	// The step again (a retry of the telling, which a queue that refused left to the beat) says nothing twice.
	var again strings.Builder

	a := &app{App: &cli.App{Out: io.Discard, Err: &again, CrewFile: file}}
	require.NoError(t, a.WithState(func(s *shift.Shift) error {
		root, rev := readTask(t, file, "T-1"), readTask(t, file, "T-2")
		assert.Empty(t, tasking.ParkMinors(a.App, s, root, rev))

		return nil
	}))
	assert.Empty(t, again.String())
	assert.Len(t, eventsNamed(t, file, "review-minors"), 1)
}

// The result's words count as much as the note's, and a phrase that says there are none does not.
func TestTheNamedMinorsAreHeardInTheResultToo(t *testing.T) {
	file := reviewCrew(t, reviewSeats, "auto_review: on\n")

	closedWorkTask(t, file, "api")
	raw, err := json.Marshal(map[string]string{"summary": "good to go", "done": "read the diff", "remaining": "3 minor findings deferred",
		"open_questions": "none", "artifacts": "none", "next_step": "merge"})
	require.NoError(t, err)

	path := filepath.Join(t.TempDir(), "review.json")
	require.NoError(t, os.WriteFile(path, raw, 0o600))

	as(t, "reviewer")

	_, errOut, err := zm(t, file, "task", "done", "T-2", "--verdict", "accept", "--result", path, "--note", "good to go")
	require.NoError(t, err, errOut)
	as(t, "")

	assert.Contains(t, errOut, "F<n> — minor — <file:line> — <text>")
	require.Len(t, eventsNamed(t, file, "review-minors"), 1)
	assert.Equal(t, namedNotInForm, eventsNamed(t, file, "review-minors")[0].Detail)

	for i, note := range []string{"0 minor findings", "no minor findings deferred", "good to go"} {
		closedWorkTask(t, file, "api")

		id := "T-" + strconv.Itoa(4+2*i)
		_, errOut = acceptNote(t, file, id, note)
		assert.Empty(t, errOut, note)
	}

	assert.Len(t, eventsNamed(t, file, "review-minors"), 1, "no event for an accept that names none")
}

// Minors in F lines of the note are parked also when the accept gave a result that has none: the packet says the note or the result.
func TestAnAcceptsNoteIsReadBesideItsResult(t *testing.T) {
	file := reviewCrew(t, reviewSeats, "auto_review: on\n")
	closedWorkTask(t, file, "api")

	raw, err := json.Marshal(map[string]string{"summary": "good to go", "done": "read the diff", "remaining": "nothing",
		"open_questions": "none", "artifacts": "none", "next_step": "merge"})
	require.NoError(t, err)

	path := filepath.Join(t.TempDir(), "review.json")
	require.NoError(t, os.WriteFile(path, raw, 0o600))

	out := closeAs(t, file, "reviewer", "T-2", "--verdict", "accept", "--result", path, "--note",
		"1 minor deferred\nF1 — minor — api/login.go:12 — The comment lags the code.")
	assert.Contains(t, out, "review: 1 minor finding of T-1 parked in L-1 ")

	items := parkedItems(t, file)
	require.Len(t, items, 1)
	assert.Equal(t, "Minor review findings: api\n- T-1 api/login.go:12 — The comment lags the code.", items[0].Text)

	for _, e := range eventsNamed(t, file, "review-minors") {
		assert.NotContains(t, e.Detail, "not in F-line form")
	}
}

// The form the packet asks for, written in the note, is parked and is not said to be wrong.
func TestAnAcceptInTheFormThePacketAsksForParks(t *testing.T) {
	file := reviewCrew(t, reviewSeats, "auto_review: on\n")
	closedWorkTask(t, file, "api")

	line := strings.NewReplacer("<n>", "1", "<file:line>", "api/login.go:12", "<text>", "The comment lags the code.").Replace(findings.MinorForm)
	out, errOut := acceptNote(t, file, "T-2", "good to go, 1 minor deferred\n"+line)
	assert.Contains(t, out, "review: 1 minor finding of T-1 parked in L-1 ")
	assert.Empty(t, errOut)
	assert.Equal(t, "Minor review findings: api\n- T-1 api/login.go:12 — The comment lags the code.", parkedItems(t, file)[0].Text)
}
