package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/doctor"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/review"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/iamnikolie/zmina/internal/usage"
)

// verifyRoutes add alex, a seat of dev's family (claude), to the seats a review may go to: the verifier of a review by reviewer
// (codex) that is neither the reviewer nor the author.
const verifyRoutes = "routes:\n  - review: {first: reviewer, again: [dev2, dev, alex]}\n  - pool: {seats: [dev, dev2]}\n"

// verifyCrew is reviewCrew with alex and verifyRoutes, and key put with the roles.
func verifyCrew(t *testing.T, key string) string {
	t.Helper()

	file := testCrew(t, reviewSeats+"  alex: {}\n"+verifyRoutes+key)

	repo := filepath.Join(filepath.Dir(file), "api")
	require.NoError(t, os.MkdirAll(repo, 0o700))
	testgit.Run(t, repo, "init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a"), []byte("a"), 0o600))
	testgit.Run(t, repo, "add", ".")
	testgit.Run(t, repo, "commit", "-q", "-m", "a")

	return file
}

// The three findings the reviews below come to; the second and third are what a verify holds back.
const (
	finding1 = "F1 — major — api/login.go:12. The token is logged in clear: drop it from the log line."
	finding2 = "F2 — minor — api/login.go:40. The comment says form, not page."
	finding3 = "F3 — major — api/login.go:55. The nil user is not checked."
)

// rejectWithFindings closes review id as reviewer with a reject whose result has the three findings, and a note that quotes the
// second one; it returns what the command said.
func rejectWithFindings(t *testing.T, file, reviewer, id string) string {
	t.Helper()

	result := map[string]string{"summary": "three problems; F1 is the blocker", "done": "read the diff",
		"remaining": finding1 + "\n" + finding2 + "\n" + finding3, "open_questions": "none", "artifacts": "none", "next_step": "fix"}
	raw, err := json.Marshal(result)
	require.NoError(t, err)

	path := filepath.Join(t.TempDir(), "review.json")
	require.NoError(t, os.WriteFile(path, raw, 0o600))

	return closeAs(t, file, reviewer, id, "--verdict", "reject", "--result", path, "--note", "the comment says form, not page")
}

// verdictsFile writes a verifier's verdicts and returns the file.
func verdictsFile(t *testing.T, raw string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "verdicts.json")
	require.NoError(t, os.WriteFile(path, []byte(raw), 0o600))

	return path
}

const heldTwo = `[{"id":"F1","verdict":"confirmed"},{"id":"F2","verdict":"cosmetic","why":"a comment's wording"},` +
	`{"id":"F3","verdict":"fixed","why":"checked at api/login.go:50 at the head"}]`

// A reject's findings go to a verify task for a seat of another family than the reviewer's, never the author; only the
// confirmed ones reach the author, and nothing the author is handed names or leads to the ones held back.
func TestVerifySendsTheAuthorOnlyTheConfirmedFindings(t *testing.T) {
	file := verifyCrew(t, "auto_review: {rounds: 2, verify: on}\n")
	id := workTask(t, file, "dev")
	closeAs(t, file, "dev", id, "--note", "shipped")

	review := readTask(t, file, "T-2")
	require.NotNil(t, review.Review)
	assert.Contains(t, review.Asked, "in the result, number each finding once, at the start of its own line: F1 — major")

	out := rejectWithFindings(t, file, "reviewer", "T-2")
	assert.True(t, strings.HasSuffix(out, "\nT-2 · reviewer · done\nreview: verify T-3 of review T-2 for alex: 3 findings\n"), out)

	assert.Equal(t, task.Done, readTask(t, file, id).State, "the author's task waits for the verify, done")

	v := readTask(t, file, "T-3")
	require.NotNil(t, v.Verify)
	assert.Equal(t, "alex", v.Role, "of another family than the reviewer's, never the author")
	assert.Equal(t, "T-2", v.Verify.Of)
	assert.Equal(t, id, v.Verify.Task)
	assert.Equal(t, review.Review.Head, v.Verify.Head, "the head the review read")
	assert.NotEmpty(t, v.Verify.Head)
	assert.Equal(t, []string{"F1", "F2", "F3"}, []string{v.Verify.Findings[0].ID, v.Verify.Findings[1].ID, v.Verify.Findings[2].ID})
	assert.Empty(t, v.Worktree, "read only: no worktree of its own")
	assert.Contains(t, v.Asked, "reviewed at "+v.Verify.Head[:8])
	assert.Contains(t, v.Asked, "task done T-3 --findings <json file>")
	assert.NotContains(t, v.Asked, "three problems", "the reviewer's summary is not the verifier's to read")
	assert.Empty(t, dispatcherLines(t, file))

	verify := eventsNamed(t, file, "review-verify")
	require.Len(t, verify, 1)
	assert.Contains(t, verify[0].Detail, "3 findings of T-2 (T-1, round 1) at ")
	assert.Contains(t, verify[0].Detail, ", family: other: ")
	assert.Equal(t, "other", v.Verify.Family)
	assert.Contains(t, verify[0].Detail, "alex (claude) down, not the reviewer's model family (codex)")

	// The beat while the verify is under way does nothing.
	assert.Empty(t, reviewBeatOutput(t, file))

	// The verifier's close is checked, then acted on.
	as(t, "alex")
	_, errOut, err := zm(t, file, "task", "done", "T-3")
	require.Error(t, err)
	assert.Contains(t, errOut+err.Error(), "--findings")
	as(t, "")

	out = closeAs(t, file, "alex", "T-3", "--findings", verdictsFile(t, heldTwo))
	assert.Equal(t, "T-3 · alex · done\nreview: review T-2 rejected T-1: reopened for dev\n", out)

	root := readTask(t, file, id)
	assert.Equal(t, task.Open, root.State)
	assert.Contains(t, root.Note, "The review by reviewer rejected this (round 1 of 2, reviewed at "+readTask(t, file, "T-2").Review.Head[:12]+
		"); a second seat checked its findings against the code: 1 of 3 findings confirmed and sent, 2 held back (cosmetic 1, fixed 1). "+
		"Those held back are recorded for the owner and not sent.")
	assert.Contains(t, root.Note, "Fix these:\n"+finding1+"\nFix them in this worktree")

	// Nothing the author is handed leads to what was held back: not the note, the packet, the task's own show.
	handoff, _, err := zm(t, file, "task", "handoff", id)
	require.NoError(t, err)

	show, _, err := zm(t, file, "task", "show", id, "--full")
	require.NoError(t, err)

	for where, text := range map[string]string{"note": root.Note, "packet": handoff, "show": show} {
		for _, held := range []string{"api/login.go:40", "api/login.go:55", "the comment says", "nil user", "T-2", "T-3", "task result"} {
			assert.NotContains(t, text, held, "%s: %s", where, held)
		}
	}

	rv := readTask(t, file, "T-2").Review.Verify
	require.NotNil(t, rv)
	assert.Equal(t, task.ReviewVerify{Task: "T-3", Outcome: task.VerifyReopen, Findings: 3, Sent: []string{"F1"},
		Held: []task.FindingVerdict{{ID: "F2", Verdict: "cosmetic", Why: "a comment's wording"}, {ID: "F3", Verdict: "fixed",
			Why: "checked at api/login.go:50 at the head"}}, Family: "other"}, *rv, "recorded on the review")

	held := eventsNamed(t, file, "review-held")
	require.Len(t, held, 1)
	assert.Equal(t, "T-2", held[0].Task)
	assert.Contains(t, held[0].Detail, "T-3 · 1 of 3 findings sent (F1), 2 held back (F2 cosmetic, F3 fixed)")

	reopened := eventsNamed(t, file, "review-reopened")
	require.Len(t, reopened, 1)
	assert.Equal(t, "rejected in round 1 of 2: 1 of 3 findings confirmed and sent, 2 held back (cosmetic 1, fixed 1)", reopened[0].Detail)

	// task show says what was held back and why, on the review and on the verify.
	show, _, err = zm(t, file, "task", "show", "T-2")
	require.NoError(t, err)
	assert.Contains(t, show, "verify: T-3 · 1 of 3 findings sent (F1), 2 held back (F2 cosmetic, F3 fixed)\n")

	show, _, err = zm(t, file, "task", "show", "T-3")
	require.NoError(t, err)
	assert.Contains(t, show, "verify: 3 findings of review T-2 (T-1, round 1) at "+v.Verify.Head[:8]+"\n  F1 confirmed\n"+
		"  F2 cosmetic — a comment's wording\n  F3 fixed — checked at api/login.go:50 at the head\n")

	// Done once: the beat and a second close change nothing.
	assert.Empty(t, reviewBeatOutput(t, file))

	as(t, "alex")
	_, _, err = zm(t, file, "task", "done", "T-3", "--findings", verdictsFile(t, heldTwo))
	require.Error(t, err)
	as(t, "")
	assert.Len(t, eventsNamed(t, file, "review-reopened"), 1)

	// The next round's reviewer is told which findings went to the author.
	commit(t, root.Worktree, "fix")
	closeAs(t, file, "dev", id, "--note", "fixed")

	second := readTask(t, file, "T-4")
	require.NotNil(t, second.Review)
	assert.Equal(t, 2, second.Review.Round)
	assert.Contains(t, second.Asked, "The review before this one, T-2, rejected it; verify T-3 confirmed F1 and held back the rest")
	assert.Contains(t, second.Asked, "Check that F1 are fixed, then the whole change.")
	assert.Contains(t, second.Asked, "Checked against the code by a verifier and held back, not sent to the author: "+
		`T-2 F2 cosmetic: "a comment's wording"; T-2 F3 fixed: "checked at api/login.go:50 at the head". `+
		"Do not raise them again unless the head changed what they point at.", "round 1's held-back findings are carried")
	assert.NotContains(t, second.Asked, "api/login.go:40", "their ids, verdicts and why, not their text")
}

// A reject whose every finding is held back does not reject: the task stays done, the dispatcher hears it as an accept, and
// the head is not reviewed again. In the last round it is no "did not converge".
func TestAVerifyThatHoldsBackEveryFindingPasses(t *testing.T) {
	file := verifyCrew(t, "auto_review: {rounds: 1, verify: on}\n")
	id := workTask(t, file, "dev")
	closeAs(t, file, "dev", id)
	rejectWithFindings(t, file, "reviewer", "T-2")

	out := closeAs(t, file, "alex", "T-3", "--findings", verdictsFile(t, `[{"id":"F1","verdict":"unconfirmed","why":"not logged: api/login.go:12"},`+
		`{"id":"F2","verdict":"cosmetic","why":"wording"},{"id":"F3","verdict":"fixed","why":"api/login.go:50"}]`))
	assert.Equal(t, "T-3 · alex · done\nreview: review T-2 passed T-1: its 3 findings held back by verify T-3\n", out)

	root := readTask(t, file, id)
	assert.Equal(t, task.Done, root.State, "not reopened")
	assert.Equal(t, task.VerifyPass, readTask(t, file, "T-2").Review.Verify.Outcome)
	assert.Equal(t, []string{"reviewer: T-1 passes review T-2 (round 1): its 3 findings held back by verify T-3 (unconfirmed 1, " +
		"cosmetic 1, fixed 1) (zmina task show T-2)"}, dispatcherLines(t, file), "one quiet line, not the did-not-converge note")
	assert.Empty(t, eventsNamed(t, file, "review-reopened"))

	show, _, err := zm(t, file, "task", "show", "T-2")
	require.NoError(t, err)
	assert.Contains(t, show, "verify: all 3 findings held back by T-3 (F1 unconfirmed, F2 cosmetic, F3 fixed): the review passes\n")

	assert.Empty(t, reviewBeatOutput(t, file))
	assert.Len(t, dispatcherLines(t, file), 1, "once")

	// Reopened and closed with no new commit: the head passed, as an accepted one.
	_, _, err = zm(t, file, "task", "set", id, "open")
	require.NoError(t, err)
	closeAs(t, file, "dev", id)
	assert.Nil(t, readTask(t, file, id).Closed.Review)
	assert.Equal(t, 3, taskCount(t, file))
}

// Whatever keeps the findings from being verified sends them to the author as without the key, and is recorded.
func TestUnverifiedFindingsGoAsWritten(t *testing.T) {
	cases := map[string]struct {
		routes string
		reject func(t *testing.T, file string)
		after  func(t *testing.T, file string)
		why    string
		task   string
	}{
		"no F lines": {
			reject: func(t *testing.T, file string) {
				closeAs(t, file, "reviewer", "T-2", "--verdict", "reject", "--note", "the token is logged in clear")
			},
			why: "findings not split: no F1 line",
		},
		"no seat": {
			routes: "routes:\n  - review: {first: reviewer, again: [dev]}\n  - pool: {seats: [dev, dev2]}\n",
			reject: func(t *testing.T, file string) { rejectWithFindings(t, file, "reviewer", "T-2") },
			why:    "no seat verifies: the review rule names no seat but the reviewer and the author that can take it",
		},
		"forced": {
			reject: func(t *testing.T, file string) { rejectWithFindings(t, file, "reviewer", "T-2") },
			after: func(t *testing.T, file string) {
				as(t, "dispatcher")
				_, errOut, err := zm(t, file, "task", "done", "T-3", "--force")
				require.NoError(t, err, errOut)
				as(t, "")
			},
			why:  "T-3 was done without verdicts",
			task: "T-3",
		},
		"timed out": {
			reject: func(t *testing.T, file string) { rejectWithFindings(t, file, "reviewer", "T-2") },
			after: func(t *testing.T, file string) {
				v := readTask(t, file, "T-3")
				v.Created = time.Now().Add(-review.VerifyWait - time.Minute)
				require.NoError(t, cli.TaskStore(mustCrew(t, file)).Put(v))
				assert.Contains(t, reviewBeatOutput(t, file), "review T-2 rejected T-1: reopened for dev")
				assert.Equal(t, task.Dropped, readTask(t, file, "T-3").State, "the verify is dropped")
			},
			why:  "no verdicts in 1h0m0s",
			task: "T-3",
		},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			var file string
			if c.routes == "" {
				file = verifyCrew(t, "auto_review: {verify: on}\n")
			} else {
				file = testCrew(t, reviewSeats+"  alex: {}\n"+c.routes+"auto_review: {verify: on}\n")
				repo := filepath.Join(filepath.Dir(file), "api")
				require.NoError(t, os.MkdirAll(repo, 0o700))
				testgit.Run(t, repo, "init", "-q", "-b", "main")
				require.NoError(t, os.WriteFile(filepath.Join(repo, "a"), []byte("a"), 0o600))
				testgit.Run(t, repo, "add", ".")
				testgit.Run(t, repo, "commit", "-q", "-m", "a")
			}

			id := workTask(t, file, "dev")
			closeAs(t, file, "dev", id)
			c.reject(t, file)

			if c.after != nil {
				c.after(t, file)
			}

			root := readTask(t, file, id)
			assert.Equal(t, task.Open, root.State, "reopened as without the key")
			assert.True(t, strings.HasPrefix(root.Note, "review T-2 by reviewer rejected this (round 1 of 2, reviewed at "+
				readTask(t, file, "T-2").Review.Head[:12]+"): "), root.Note)

			rv := readTask(t, file, "T-2").Review.Verify
			require.NotNil(t, rv)
			assert.Equal(t, task.VerifyUnverified, rv.Outcome)
			assert.Equal(t, c.why, rv.Why)
			assert.Equal(t, c.task, rv.Task)

			un := eventsNamed(t, file, "review-unverified")
			require.Len(t, un, 1)
			assert.Contains(t, un[0].Detail, c.why)

			show, _, err := zm(t, file, "task", "show", "T-2")
			require.NoError(t, err)
			assert.Contains(t, show, "verify: not verified: "+c.why)
		})
	}
}

// normalized is what a run of the loop left, with what differs from one run to another (times, temp paths, commits, the
// crew's name) taken out: the commands' outputs, the task files, the events and the dispatcher's lines.
func normalized(t *testing.T, file string, outputs []string) string {
	t.Helper()

	var b strings.Builder

	for _, o := range outputs {
		b.WriteString("out: " + o + "\n")
	}

	all, err := cli.TaskStore(mustCrew(t, file)).All()
	require.NoError(t, err)

	for _, tk := range all {
		tk.Created, tk.Updated, tk.StateAt, tk.Delivery, tk.Conversations = time.Time{}, time.Time{}, time.Time{}, nil, nil
		if tk.Closed != nil {
			tk.Closed.At = time.Time{}
		}

		if tk.Result != nil {
			tk.Result.At = time.Time{}
		}

		raw, err := json.Marshal(tk)
		require.NoError(t, err)
		b.WriteString("task: " + string(raw) + "\n")
	}

	evs, err := cli.EventLog(mustCrew(t, file)).Read(events.Filter{})
	require.NoError(t, err)

	for _, e := range evs {
		fmt.Fprintf(&b, "event: %s %s %s %s %s\n", e.Event, e.Role, e.Task, e.By, e.Detail)
	}

	for _, l := range dispatcherLines(t, file) {
		b.WriteString("line: " + l + "\n")
	}

	text := strings.ReplaceAll(b.String(), filepath.Dir(file), "<crew>")
	text = strings.ReplaceAll(text, os.Getenv("HOME"), "<home>")
	text = regexp.MustCompile(`\b[0-9a-f]{7,64}\b`).ReplaceAllString(text, "<hex>")
	text = regexp.MustCompile(`\bt[0-9]{1,9}\b`).ReplaceAllString(text, "<name>")
	text = regexp.MustCompile(`pid [0-9]+`).ReplaceAllString(text, "pid <n>")

	return text
}

// With verify off, written or absent, the loop is the one it was: the same commands leave the same ledger, log and lines,
// a reject with numbered findings included.
func TestVerifyOffLeavesTheLoopAsItWas(t *testing.T) {
	run := func(key string) string {
		file := verifyCrew(t, key)
		id := workTask(t, file, "dev")

		var outs []string

		outs = append(outs, closeAs(t, file, "dev", id, "--note", "shipped"), rejectWithFindings(t, file, "reviewer", "T-2"))
		commit(t, readTask(t, file, id).Worktree, "fix")
		outs = append(outs, closeAs(t, file, "dev", id, "--note", "fixed"))
		outs = append(outs, closeAs(t, file, "dev2", "T-3", "--verdict", "reject", "--note", "F1 — still logged"))

		var beat bytes.Buffer

		a := &app{App: &cli.App{Out: &beat, Err: &beat, CrewFile: file}}
		a.reviewBeat()
		outs = append(outs, beat.String())

		return normalized(t, file, outs)
	}

	on := run("auto_review: on\n")
	off := run("auto_review: {rounds: 2, verify: off}\n")

	assert.Equal(t, on, off)
	assert.Contains(t, on, "review T-2 by reviewer rejected this (round 1 of 2, reviewed at <hex>): the comment says form, not page. Its notes: ",
		"the reject went as the reviewer wrote it")
	assert.Contains(t, on, "did not converge after 2 rounds")
	assert.NotContains(t, on, `"verify"`)
	assert.NotContains(t, on, "review-verify")
	assert.NotContains(t, on, "review-held")
	assert.NotContains(t, on, "review-unverified")
	assert.NotContains(t, on, "number each finding", "the reviewer is not asked to number them")
}

// The doctor says verify is on, and warns when the review rule names no seat that could verify.
func TestDoctorSaysVerifyIsOn(t *testing.T) {
	for routes, want := range map[string][]string{
		verifyRoutes: {"review ok auto_review: 2 rounds · first reviewer, again dev2, dev, alex · verify on (a reject's findings are " +
			"checked by another seat of the rule before the author gets them)"},
		"routes:\n  - review: {first: reviewer}\n": {
			"review ok auto_review: 2 rounds · first reviewer · verify on (a reject's findings are checked by another seat of the rule " +
				"before the author gets them)",
			"review warn auto_review verify is on and the review rule names one seat: no seat verifies, every reject's findings go unverified",
		},
	} {
		file := testCrew(t, reviewSeats+"  alex: {}\n"+routes+"auto_review: {verify: on}\n")

		var got []string

		doctor.CheckReview(mustCrew(t, file), func(name, level, format string, args ...any) {
			if level == "warn" && strings.Contains(format, "family") {
				return
			}

			got = append(got, name+" "+level+" "+fmt.Sprintf(format, args...))
		})
		assert.Equal(t, want, got)
	}
}

// usage counts the findings held back over the window, by verdict and by reviewer, and the rejects that went unverified.
func TestUsageSaysTheShareOfFindingsHeldBack(t *testing.T) {
	var out bytes.Buffer

	printFindings(&out, []usage.Review{
		{Crew: "acme", Reviewer: "reviewer", Outcome: task.VerifyReopen, Findings: 3, Sent: 1, Held: map[string]int{"cosmetic": 1, "fixed": 1}},
		{Crew: "acme", Reviewer: "reviewer", Outcome: task.VerifyPass, Findings: 2, Held: map[string]int{"unconfirmed": 2}},
		{Crew: "acme", Reviewer: "dev2", Outcome: task.VerifyReopen, Findings: 3, Sent: 3},
		{Crew: "acme", Reviewer: "dev2", Outcome: task.VerifyUnverified, Findings: 0},
	}, false)
	assert.Equal(t, "\nReview findings: 8 in 3 verified rejects, 4 held back (50%): unconfirmed 2, cosmetic 1, fixed 1; "+
		"unverified 1 reject (0 findings sent as written); held back by reviewer: dev2 0/3, reviewer 4/5.\n", out.String())

	out.Reset()
	printFindings(&out, nil, false)
	assert.Empty(t, out.String(), "nothing verified, nothing said")

	// Read from the crew's review tasks in the window.
	file := verifyCrew(t, "auto_review: {verify: on}\n")
	id := workTask(t, file, "dev")
	closeAs(t, file, "dev", id)
	rejectWithFindings(t, file, "reviewer", "T-2")
	closeAs(t, file, "alex", "T-3", "--findings", verdictsFile(t, heldTwo))

	got := usage.Findings([]usage.Crew{{Key: "acme", Path: file}}, "", time.Now().Add(-time.Hour))
	require.Len(t, got, 1)
	assert.Equal(t, usage.Review{Crew: "acme", Review: "T-2", Reviewer: "reviewer", At: got[0].At, Outcome: task.VerifyReopen, Findings: 3,
		Sent: 1, Held: map[string]int{"cosmetic": 1, "fixed": 1}}, got[0])
	assert.Empty(t, usage.Findings([]usage.Crew{{Key: "acme", Path: file}}, "", time.Now().Add(time.Hour)), "out of the window")
}

// Guard 1: a finding the reviewer marked security, data loss or a broken build reaches the author whatever its verdict, marked
// unconfirmed. Guard 2: an unconfirmed or fixed that names nothing at the head counts as confirmed. Both are recorded.
func TestTheGuardsSendWhatTheVerifierCouldNotHoldBack(t *testing.T) {
	file := verifyCrew(t, "auto_review: {verify: on}\n")
	id := workTask(t, file, "dev")
	closeAs(t, file, "dev", id)

	result := map[string]string{"summary": "three problems", "done": "read the diff", "remaining": "F1 — major [security] — " +
		"api/login.go:12. The token is logged in clear.\nF2 — minor — api/login.go:40. The comment says form.\n" +
		"F3 — major — api/login.go:55. The nil user is not checked.", "open_questions": "none", "artifacts": "none", "next_step": "fix"}
	raw, err := json.Marshal(result)
	require.NoError(t, err)

	path := filepath.Join(t.TempDir(), "review.json")
	require.NoError(t, os.WriteFile(path, raw, 0o600))
	closeAs(t, file, "reviewer", "T-2", "--verdict", "reject", "--result", path)

	v := readTask(t, file, "T-3")
	assert.Equal(t, "security", v.Verify.Findings[0].Class)
	assert.Contains(t, v.Asked, "F1 [security]: ")
	assert.Contains(t, v.Asked, "a path:line or a command in backticks")

	closeAs(t, file, "alex", "T-3", "--findings", verdictsFile(t, `[{"id":"F1","verdict":"unconfirmed","why":"not at api/login.go:12"},`+
		`{"id":"F2","verdict":"cosmetic","why":"wording"},{"id":"F3","verdict":"fixed","why":"handled already"}]`))

	note := readTask(t, file, id).Note
	assert.Contains(t, note, "1 of 3 findings confirmed and sent, 1 sent unconfirmed by the verifier for its security, data-loss or "+
		"build mark, 1 held back (cosmetic 1)")
	assert.Contains(t, note, "Fix these:\n(unconfirmed by the verifier; sent for its security mark) F1 — major [security] — api/login.go:12.")
	assert.Contains(t, note, "\nF3 — major — api/login.go:55. The nil user is not checked.\n", "a fixed with no evidence counts as confirmed")
	assert.NotContains(t, note, "api/login.go:40")

	rv := readTask(t, file, "T-2").Review.Verify
	assert.Equal(t, []string{"F1", "F3"}, rv.Sent)
	assert.Equal(t, []task.KeptFinding{{ID: "F1", Verdict: "unconfirmed", Why: "not at api/login.go:12", Because: "security"},
		{ID: "F3", Verdict: "fixed", Why: "handled already", Because: task.KeptNoEvidence}}, rv.Kept, "recorded")

	show, _, err := zm(t, file, "task", "show", "T-2")
	require.NoError(t, err)
	assert.Contains(t, show, "; sent although not confirmed: F1 unconfirmed but security, F3 fixed but no-evidence\n")
}

// With no seat of another family than the reviewer's to verify, another seat of its own family does, never the reviewer or the
// author, and the record says so.
func TestAVerifierOfTheReviewersFamilyIsRecorded(t *testing.T) {
	file := testCrew(t, reviewSeats+"  alex: {}\nroutes:\n  - review: {first: reviewer, again: [dev2, dev]}\n  - pool: {seats: [dev, dev2]}\n"+
		"auto_review: {verify: on}\n")
	repo := filepath.Join(filepath.Dir(file), "api")
	require.NoError(t, os.MkdirAll(repo, 0o700))
	testgit.Run(t, repo, "init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a"), []byte("a"), 0o600))
	testgit.Run(t, repo, "add", ".")
	testgit.Run(t, repo, "commit", "-q", "-m", "a")

	id := workTask(t, file, "dev")
	closeAs(t, file, "dev", id)
	rejectWithFindings(t, file, "reviewer", "T-2")

	v := readTask(t, file, "T-3")
	assert.Equal(t, "dev2", v.Role, "codex, as the reviewer: the only seat of the rule that is neither the reviewer nor the author")
	assert.Equal(t, "same", v.Verify.Family)
	assert.Equal(t, "same", readTask(t, file, "T-2").Review.Verify.Family)

	ev := eventsNamed(t, file, "review-verify")
	require.Len(t, ev, 1)
	assert.Contains(t, ev[0].Detail, "family: same: dev2 (codex) down, the reviewer's model family")

	closeAs(t, file, "dev2", "T-3", "--findings", verdictsFile(t, heldTwo))

	show, _, err := zm(t, file, "task", "show", "T-2")
	require.NoError(t, err)
	assert.Contains(t, show, "; verified by the reviewer's model family\n")
}

// A reject whose findings went unverified sent every one of them to the author as written: usage counts them as sent.
func TestUsageCountsUnverifiedFindingsAsSent(t *testing.T) {
	file := verifyCrew(t, "auto_review: {verify: on}\n")
	id := workTask(t, file, "dev")
	closeAs(t, file, "dev", id)
	rejectWithFindings(t, file, "reviewer", "T-2")
	closeAs(t, file, "dispatcher", "T-3", "--force")
	require.Equal(t, task.Open, readTask(t, file, id).State)

	got := usage.Findings([]usage.Crew{{Key: "acme", Path: file}}, "", time.Now().Add(-time.Hour))
	require.Len(t, got, 1)
	assert.Equal(t, task.VerifyUnverified, got[0].Outcome)
	assert.Equal(t, 3, got[0].Findings)
	assert.Equal(t, 3, got[0].Sent)
}

// A verify task whose link a crash kept off the review keeps the real worktree from task gc after the reject's own wait is
// over, as a linked one does, and once its verifier closes it, its confirmed finding reopens the author's task in it.
func TestAVerifyWhoseLinkWasLostKeepsItsWorktree(t *testing.T) {
	for _, linked := range []bool{true, false} {
		t.Run(fmt.Sprintf("linked %v", linked), func(t *testing.T) {
			as(t, "")

			file := verifyCrew(t, "auto_review: {rounds: 2, verify: on}\n")

			out, _, err := zm(t, file, "task", "new", "dev", "--repo", "api", "--worktree", "check the login")
			require.NoError(t, err)

			id := strings.Fields(out)[0]
			closeAs(t, file, "dev", id)
			rejectWithFindings(t, file, "reviewer", "T-2")

			root, rev, v := readTask(t, file, id), readTask(t, file, "T-2"), readTask(t, file, "T-3")
			require.NotNil(t, v.Verify)
			require.Equal(t, task.Open, v.State)

			// The reject is older than its own wait; the verify task was made only minutes ago.
			now := time.Now()
			root.Created, root.Closed.At = now.Add(-80*time.Minute), now.Add(-70*time.Minute)
			rev.Created, rev.Closed.At = now.Add(-69*time.Minute), now.Add(-65*time.Minute)
			v.Created = now.Add(-6 * time.Minute)

			if !linked {
				rev.Review.Verify = nil
			}

			store := cli.TaskStore(mustCrew(t, file))
			for _, x := range []task.Task{root, rev, v} {
				require.NoError(t, store.Put(x))
			}

			dry, _, err := zm(t, file, "task", "gc", "--dry-run")
			require.NoError(t, err)
			assert.NotContains(t, dry, id, "the verify reads this worktree")

			gc, _, err := zm(t, file, "task", "gc")
			require.NoError(t, err)
			assert.DirExists(t, root.Worktree, gc)

			closeAs(t, file, "alex", v.ID, "--findings", verdictsFile(t, heldTwo))
			assert.Equal(t, task.Open, readTask(t, file, id).State, "the confirmed finding reopens the author's task")
		})
	}
}
