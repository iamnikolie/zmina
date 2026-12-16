package cmd

import (
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/iamnikolie/zmina/internal/claim"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/taskproof"
	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A result's checkable facts are marked when it is saved: task show prints each as checked (and how) or claimed, the handoff
// packet carries them, and the review task lists what zmina did not see itself. Nothing is refused for a claim.
func TestAResultIsMarkedCheckedOrClaimedAndTheReviewStartsFromTheClaims(t *testing.T) {
	file := reviewCrew(t, reviewSeats, "auto_review: on\n")
	base := idReadsAsCommit(t, filepath.Join(filepath.Dir(file), "api"))
	id := workTask(t, file, "dev")

	_, _, err := zm(t, file, "task", "set", id, "--criteria", "the form logs in", "--criteria", "the error says why")
	require.NoError(t, err)

	work := readTask(t, file, id)
	require.NoError(t, os.MkdirAll(filepath.Join(work.Worktree, "src"), 0o700))
	commit(t, work.Worktree, "src/login.go")
	sha := idReadsAsCommit(t, work.Worktree)

	body := filepath.Join(t.TempDir(), "result.json")
	require.NoError(t, os.WriteFile(body, []byte(`{"summary":"Fixed in `+sha[:8]+`, on top of `+base[:8]+`. make test passes.",`+
		`"done":"1. holds: src/login.go:12 logs in\nsrc/gone.go was removed too",`+
		`"remaining":"none","open_questions":"none","artifacts":"commit 0bad0bad","next_step":"none"}`), 0o600))

	as(t, "dev")
	_, errOut, err := zm(t, file, "task", "result", id, "--file", body)
	require.NoError(t, err, errOut)
	as(t, "")

	got := readTask(t, file, id)
	require.NotNil(t, got.Result)
	require.NotEmpty(t, got.Result.Marks, "kept with the task's reference")

	shown, _, err := zm(t, file, "task", "show", id)
	require.NoError(t, err)

	for _, want := range []string{
		"  marks: 2 refuted · 1 not addressed · 2 claimed · 3 checked · what zmina saw itself of the text when it was saved (",
		"    refuted: path src/gone.go · not found\n",
		"    refuted: commit 0bad0bad · git knows no such commit in the task's repo\n",
		"    not addressed: criterion 2 (the error says why) · the result does not name it",
		`    claimed: tests "make test passes" · the worker's word: no check run backs it` + "\n",
		"    claimed: criterion 1 (the form logs in) · the result speaks of it; whether it holds is the worker's word\n",
		"    checked: commit " + sha[:8] + " · on " + work.Branch + " (git)\n",
		"    checked: commit " + base[:8] + " · on " + work.Branch + ", from before the task's fork (git): not this task's work\n",
		"    checked: path src/login.go · it is there\n",
	} {
		assert.Contains(t, shown, want)
	}

	// Its full view says the same, under the record.
	full, _, err := zm(t, file, "task", "result", id, "--full")
	require.NoError(t, err)
	assert.Contains(t, full, "    refuted: path src/gone.go · not found\n")

	// The packet to the next seat carries them, and says where.
	raw, _, err := zm(t, file, "task", "handoff", id, "--json")
	require.NoError(t, err)

	var p struct {
		Task struct {
			Result struct {
				Marks []claim.Mark `json:"marks"`
			} `json:"result"`
		} `json:"task"`
		Instructions string `json:"instructions"`
	}

	require.NoError(t, json.Unmarshal([]byte(raw), &p))
	assert.Equal(t, got.Result.Marks, p.Task.Result.Marks)
	assert.Contains(t, p.Instructions, "zmina's marks on what was reported before (task.result.marks): checked is what zmina saw itself")

	// The review task's text lists what is only claimed, worst first, and none of what zmina checked.
	closeAs(t, file, "dev", id, "--note", "shipped")

	rv := readTask(t, file, "T-2")
	assert.Contains(t, rv.Asked, "zmina's marks on that result (git, the file system and the task's done check, no model): "+
		"2 refuted · 1 not addressed · 2 claimed · 3 checked. Start from what zmina did not see itself:\n"+
		"- refuted: commit 0bad0bad · git knows no such commit in the task's repo\n- refuted: path src/gone.go · not found\n")
	assert.Contains(t, rv.Asked, `- claimed: tests "make test passes" · the worker's word: no check run backs it`)
	assert.NotContains(t, rv.Asked, "checked: commit")
}

// idReadsAsCommit rewords the last commit in dir until the first 8 digits of its id hold a digit and a letter, and returns the id. A
// record names a commit by them, and a hex word without both is no commit id to zmina (claim.commits): an id that starts with
// 8 decimal digits, one in 40, would lose its mark.
func idReadsAsCommit(t *testing.T, dir string) string {
	t.Helper()

	for i := 1; ; i++ {
		id := testgit.Run(t, dir, "rev-parse", "HEAD")
		if strings.ContainsAny(id[:8], "0123456789") && strings.ContainsAny(id[:8], "abcdef") {
			return id
		}

		testgit.Run(t, dir, "commit", "--amend", "-q", "-m", "reworded "+strconv.Itoa(i))
	}
}

// A record with nothing checkable in it gets no marks: task show and the packet are as they were.
func TestARecordWithNothingToCheckHasNoMarks(t *testing.T) {
	file := testCrew(t, "  support:\n    handoff:\n      sections:\n        - name: draft\n          guidance: Proposed response\n")
	_, _, err := zm(t, file, "task", "new", "support", "Answer the question")
	require.NoError(t, err)

	body := filepath.Join(t.TempDir(), "result.json")
	require.NoError(t, os.WriteFile(body, []byte(`{"draft":"Reply in Russian: ответ."}`), 0o600))
	_, _, err = zm(t, file, "task", "result", "1", "--file", body)
	require.NoError(t, err)

	shown, _, err := zm(t, file, "task", "show", "1")
	require.NoError(t, err)
	assert.NotContains(t, shown, "marks:")

	raw, _, err := zm(t, file, "task", "handoff", "1", "--json")
	require.NoError(t, err)
	assert.False(t, strings.Contains(raw, "marks"), raw)
}

// The done check the task was closed on is a checked fact of its own, and meets a criterion that names its command. A sentence that
// says tests pass is not backed by it unless all it names is that command: what the check runs is the crew's, zmina does not read it.
func TestTheDoneCheckBacksOnlyWhatNamesItsCommand(t *testing.T) {
	file := reviewCrew(t, reviewSeats, "")
	id := workTask(t, file, "dev")

	_, _, err := zm(t, file, "task", "set", id, "--check", "test -d src", "--criteria", "test -d src exits 0", "--criteria", "it reads well")
	require.NoError(t, err)

	work := readTask(t, file, id)
	require.NoError(t, os.MkdirAll(filepath.Join(work.Worktree, "src"), 0o700))
	commit(t, work.Worktree, "src/x.go")

	body := filepath.Join(t.TempDir(), "result.json")
	require.NoError(t, os.WriteFile(body, []byte(`{"summary":"The tests pass. test -d src passes.","done":"1. holds\n2. holds",`+
		`"remaining":"none","open_questions":"none","artifacts":"none","next_step":"none"}`), 0o600))

	as(t, "dev")
	_, errOut, err := zm(t, file, "task", "result", id, "--file", body)
	require.NoError(t, err, errOut)

	before, _, err := zm(t, file, "task", "show", id)
	require.NoError(t, err)
	assert.Contains(t, before, `    claimed: tests "The tests pass" · the worker's word: no check run backs it`)

	closeAs(t, file, "dev", id)

	after, _, err := zm(t, file, "task", "show", id)
	require.NoError(t, err)
	assert.Contains(t, after, "  marks: 2 claimed · 1 met by check · 2 checked · ")
	assert.Contains(t, after, `    claimed: tests "The tests pass" · the worker's word: the done check (test -d src) passed, but this does `+
		"not name its command")
	assert.Contains(t, after, `    checked: tests "test -d src passes" · it names the done check's command, which exited 0 at `)
	assert.Contains(t, after, "    checked: done check test -d src · zmina ran it on the close: exit 0 at ")
	assert.Contains(t, after, "    met by check: criterion 1 (test -d src exits 0) · it names the done check's command, which exited 0 at ")
	assert.Contains(t, after, "    claimed: criterion 2 (it reads well) · ")
}

// A check that passed certifies no test it does not name: the review task lists such claims as the author's word.
func TestAnUnrelatedCheckCertifiesNoTestsClaim(t *testing.T) {
	file := reviewCrew(t, reviewSeats, "auto_review: on\n")
	id := workTask(t, file, "dev")

	_, _, err := zm(t, file, "task", "set", id, "--check", "true")
	require.NoError(t, err)

	body := filepath.Join(t.TempDir(), "result.json")
	require.NoError(t, os.WriteFile(body, []byte(`{"summary":"Integration tests passed; golangci-lint run is clean.","done":"none",`+
		`"remaining":"none","open_questions":"none","artifacts":"none","next_step":"none"}`), 0o600))

	as(t, "dev")
	_, errOut, err := zm(t, file, "task", "result", id, "--file", body)
	require.NoError(t, err, errOut)
	as(t, "")

	closeAs(t, file, "dev", id, "--note", "shipped")

	shown, _, err := zm(t, file, "task", "show", id)
	require.NoError(t, err)
	assert.Contains(t, shown, `    claimed: tests "Integration tests passed" · `)
	assert.Contains(t, shown, `    claimed: tests "golangci-lint run is clean" · `)
	assert.NotContains(t, shown, `checked: tests`)

	rv := readTask(t, file, "T-2")
	assert.Contains(t, rv.Asked, `- claimed: tests "Integration tests passed" · `)
	assert.Contains(t, rv.Asked, `- claimed: tests "golangci-lint run is clean" · `)
	assert.NotContains(t, rv.Asked, "Every fact of it zmina can check held")
}

// A result marked against criteria that were replaced after it does not lend its marks, or the check, to the new words.
func TestReplacedCriteriaDoNotTakeTheOldMarks(t *testing.T) {
	file := reviewCrew(t, reviewSeats, "")
	id := workTask(t, file, "dev")

	_, _, err := zm(t, file, "task", "set", id, "--criteria", "independent security audit approved")
	require.NoError(t, err)

	body := filepath.Join(t.TempDir(), "result.json")
	require.NoError(t, os.WriteFile(body, []byte(`{"summary":"1. holds","done":"none",`+
		`"remaining":"none","open_questions":"none","artifacts":"none","next_step":"none"}`), 0o600))

	as(t, "dev")
	_, errOut, err := zm(t, file, "task", "result", id, "--file", body)
	require.NoError(t, err, errOut)
	as(t, "")

	_, _, err = zm(t, file, "task", "set", id, "--criteria", "true exits 0", "--check", "true")
	require.NoError(t, err)

	closeAs(t, file, "dev", id)

	shown, _, err := zm(t, file, "task", "show", id)
	require.NoError(t, err)
	assert.NotContains(t, shown, "met by check: criterion 1 (independent security audit approved)")
	assert.Contains(t, shown, "    stale: criterion (independent security audit approved) · no longer a criterion of the task")
	assert.Contains(t, shown, "    met by check: criterion 1 (true exits 0) · it names the done check's command")
}

// The done check backs only its whole command and meets no criterion that asks more: under make test, "make test-fast passed"
// stays claimed (its target fails here), and so does a criterion that also asks for an audit; the review lists both.
func TestTheDoneCheckCertifiesNoOtherCommandAndNoCompoundCriterion(t *testing.T) {
	file := reviewCrew(t, reviewSeats, "auto_review: on\n")
	id := workTask(t, file, "dev")

	_, _, err := zm(t, file, "task", "set", id, "--check", "make test", "--criteria", "make test passes and independent security audit approved")
	require.NoError(t, err)

	work := readTask(t, file, id)
	require.NoError(t, os.WriteFile(filepath.Join(work.Worktree, "Makefile"), []byte(".PHONY: test test-fast\ntest:\n\t@true\ntest-fast:\n\t@false\n"), 0o600))
	testgit.Run(t, work.Worktree, "add", "Makefile")
	testgit.Run(t, work.Worktree, "commit", "-m", "Add check targets")

	body := filepath.Join(t.TempDir(), "result.json")
	require.NoError(t, os.WriteFile(body, []byte(`{"summary":"make test-fast passed","done":"1. holds","remaining":"none",`+
		`"open_questions":"none","artifacts":"none","next_step":"none"}`), 0o600))

	as(t, "dev")
	_, errOut, err := zm(t, file, "task", "result", id, "--file", body)
	require.NoError(t, err, errOut)

	closeAs(t, file, "dev", id)

	shown, _, err := zm(t, file, "task", "show", id, "--full")
	require.NoError(t, err)
	assert.Contains(t, shown, `claimed: tests "make test-fast passed"`)
	assert.NotContains(t, shown, "met by check: criterion 1")

	rv := readTask(t, file, "T-2")
	assert.Contains(t, rv.Asked, `- claimed: tests "make test-fast passed"`)
	assert.Contains(t, rv.Asked, "- claimed: criterion 1")
}

// A long criterion changed after its first 120 characters voids the old mark: it is stale, and the new words are not met through
// the old one's place.
func TestALongCriterionChangedAfterTheResultIsStale(t *testing.T) {
	file := reviewCrew(t, reviewSeats, "")
	id := workTask(t, file, "dev")
	prefix := strings.Repeat("acceptance requirement ", 7)

	_, _, err := zm(t, file, "task", "set", id, "--criteria", prefix+"security audit approved")
	require.NoError(t, err)

	body := filepath.Join(t.TempDir(), "result.json")
	require.NoError(t, os.WriteFile(body, []byte(`{"summary":"1. holds","done":"none","remaining":"none","open_questions":"none",`+
		`"artifacts":"none","next_step":"none"}`), 0o600))

	as(t, "dev")
	_, errOut, err := zm(t, file, "task", "result", id, "--file", body)
	require.NoError(t, err, errOut)

	as(t, "")
	_, _, err = zm(t, file, "task", "set", id, "--criteria", prefix+"true exits 0", "--check", "true")
	require.NoError(t, err)

	closeAs(t, file, "dev", id)

	shown, _, err := zm(t, file, "task", "show", id, "--full")
	require.NoError(t, err)
	assert.Contains(t, shown, "    stale: criterion (acceptance requirement")
	assert.Contains(t, shown, "    not addressed: criterion 1 (acceptance requirement")
	assert.NotContains(t, shown, "met by check")
}

// A result's sentence is saved as its exact text: one that names a command the check did not run (spaced otherwise, so the shell
// runs it otherwise and it fails) is not backed by the check that passed, saved, closed and shown.
func TestASavedSentenceSpacedOtherwiseIsNotBackedOnShow(t *testing.T) {
	file := reviewCrew(t, reviewSeats, "")
	id := workTask(t, file, "dev")
	run, other := `test "a b" = "a b"`, `test "a  b" = "a b"`

	require.Error(t, exec.Command("/bin/sh", "-c", other).Run())

	_, _, err := zm(t, file, "task", "set", id, "--check", run)
	require.NoError(t, err)

	body, err := json.Marshal(map[string]string{"summary": other + " passed", "done": "none", "remaining": "none",
		"open_questions": "none", "artifacts": "none", "next_step": "none"})
	require.NoError(t, err)

	path := filepath.Join(t.TempDir(), "result.json")
	require.NoError(t, os.WriteFile(path, body, 0o600))

	as(t, "dev")
	_, errOut, err := zm(t, file, "task", "result", id, "--file", path)
	require.NoError(t, err, errOut)

	closeAs(t, file, "dev", id)

	shown, _, err := zm(t, file, "task", "show", id, "--full")
	require.NoError(t, err)
	assert.NotContains(t, shown, "checked: tests", "only the check's own command passed")
	assert.Contains(t, shown, "claimed: tests")

	saved := readTask(t, file, id).Result
	require.NotNil(t, saved)
	require.Len(t, saved.Marks, 1)
	assert.Equal(t, other+" passed", saved.Marks[0].Fact, "the sentence is saved as its exact text")
}

// The crew's done check runs its command as written, a Unicode space at its end included: test "a<NBSP>" = a<NBSP> passed.
// A result that says test "a<NBSP>" = a passed names another command, which fails; closed and shown, it stays claimed, and
// only the check itself is checked.
func TestAUnicodeSpaceAtTheCrewChecksEdgeIsPartOfItsCommand(t *testing.T) {
	const nbsp = "\u00a0"

	crewCheckBacksNotTheOtherCommand(t, `test "a`+nbsp+`" = a`+nbsp, `test "a`+nbsp+`" = a`)
}

// So is a blank after a backslash at its end: test "a " = a\<SP> passed, test "a " = a\ fails.
func TestABlankAfterABackslashAtTheCrewChecksEndIsPartOfItsCommand(t *testing.T) {
	crewCheckBacksNotTheOtherCommand(t, `test "a " = a\ `, `test "a " = a\`)
}

// crewCheckBacksNotTheOtherCommand closes a task under the crew's done check run, with a result that says other passed:
// the check is kept as it ran and passed, and task show marks the sentence claimed.
func crewCheckBacksNotTheOtherCommand(t *testing.T, run, other string) {
	t.Helper()

	require.NoError(t, exec.Command("/bin/sh", "-c", run).Run())
	require.Error(t, exec.Command("/bin/sh", "-c", other).Run())

	file := reviewCrew(t, reviewSeats, "done_check: {run: '"+run+"'}\n")
	id := workTask(t, file, "dev")

	body, err := json.Marshal(map[string]string{"summary": other + " passed", "done": "none", "remaining": "none",
		"open_questions": "none", "artifacts": "none", "next_step": "none"})
	require.NoError(t, err)

	path := filepath.Join(t.TempDir(), "result.json")
	require.NoError(t, os.WriteFile(path, body, 0o600))

	as(t, "dev")
	_, errOut, err := zm(t, file, "task", "result", id, "--file", path)
	require.NoError(t, err, errOut)

	closeAs(t, file, "dev", id)

	closed := readTask(t, file, id).Closed
	require.NotNil(t, closed)
	require.NotNil(t, closed.Check)
	require.Equal(t, run, closed.Check.Run, "the crew's check is kept as it ran")
	require.True(t, closed.Check.Passed())

	shown, _, err := zm(t, file, "task", "show", id, "--full")
	require.NoError(t, err)
	assert.NotContains(t, shown, "checked: tests", "only the check's own command passed")
	assert.Contains(t, shown, "claimed: tests")
	assert.Contains(t, shown, "checked: done check")
}

// A record that names a path where macOS asks the owner's leave (~/Documents and the like) is never looked at: each look
// by an ad-hoc signed zmina asked him again, and the cockpit marks records over and over.
func TestAPathInAMacGuardedPlaceIsNeverLookedAt(t *testing.T) {
	home := "/Users/alex"
	for p, want := range map[string]string{
		"/Users/alex/Documents":                            "~/Documents",
		"/Users/alex/Documents/notes/a.md":                 "~/Documents",
		"/Users/alex/x/../Desktop/a.png":                   "~/Desktop",
		"/Users/alex/Library/Mobile Documents/com~apple/f": "~/Library/Mobile Documents",
		"/Volumes/usb/a":                                   "/Volumes",
		"/Users/alex/DocumentsOld/a":                       "",
		"/Users/alex/development/acme/a.go":                "",
		"/tmp/Documents/a":                                 "",
	} {
		assert.Equal(t, want, taskproof.GuardedPlace(p, home), p)
	}
	assert.Empty(t, taskproof.GuardedPlace("/Users/alex/Documents/a", ""), "no home: only the absolute places")

	if runtime.GOOS != "darwin" {
		return
	}

	dir := t.TempDir()
	t.Setenv("HOME", dir)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "Documents", "acme"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Documents", "acme", "a.md"), nil, 0o644))

	w := taskproof.NewWorld(task.Task{Worktree: filepath.Join(dir, "Documents", "acme")})
	for _, p := range []string{"~/Documents/acme/a.md", filepath.Join(dir, "Documents", "acme", "a.md"), "a.md"} {
		ok, err := w.Exists(p)
		assert.False(t, ok, p)
		require.Error(t, err, p)
		assert.Contains(t, err.Error(), "zmina does not look there", p)
	}

	ok, err := taskproof.NewWorld(task.Task{Worktree: dir}).Exists("Documents/acme/a.md")
	assert.False(t, ok)
	require.Error(t, err, "a relative path that lands in Documents is not looked at either")

	// The check is on each component of the cleaned absolute path, after ~ and the worktree, before it is looked at; a link is
	// read and its target checked the same way; letter case does not count. Nothing in a guarded place is ever looked at.
	work := filepath.Join(dir, "work", "acme")
	require.NoError(t, os.MkdirAll(work, 0o755))
	require.NoError(t, os.Symlink(filepath.Join(dir, "Documents"), filepath.Join(work, "notes-link")))
	require.NoError(t, os.Symlink(filepath.Join(dir, "Documents", "acme", "a.md"), filepath.Join(work, "a-link.md")))
	require.NoError(t, os.Symlink(filepath.Join(dir, "Documents", "acme"), filepath.Join(dir, "work", "into-docs")))
	require.NoError(t, os.WriteFile(filepath.Join(work, "plain.md"), nil, 0o644))
	require.NoError(t, os.Symlink("plain.md", filepath.Join(work, "plain-link.md")))

	var looked []string
	look := func(w *taskproof.World) *taskproof.World {
		w.Lstat = func(p string) (fs.FileInfo, error) { looked = append(looked, p); return os.Lstat(p) }
		return w
	}
	for _, c := range []struct{ worktree, path string }{
		{work, "~/Documents/x"},
		{work, "~/documents/acme/a.md"},
		{work, "../../Documents/acme/a.md"},
		{work, "/Volumes/x"},
		{work, "/volumes/x"},
		{work, "notes-link/acme/a.md"},
		{work, "a-link.md"},
		{filepath.Join(dir, "work", "into-docs"), "a.md"},
		{work, strings.ToUpper(dir[:2]) + dir[2:] + "/DOCUMENTS/acme/a.md"},
	} {
		looked = nil
		ok, err := look(taskproof.NewWorld(task.Task{Worktree: c.worktree})).Exists(c.path)
		assert.False(t, ok, c.path)
		require.Error(t, err, c.path)
		assert.Contains(t, err.Error(), "zmina does not look there", c.path)
		for _, p := range looked {
			assert.Empty(t, taskproof.GuardedPlace(p, dir), "%s: looked at %s", c.path, p)
		}
	}

	looked = nil
	ok, err = look(taskproof.NewWorld(task.Task{Worktree: work})).Exists("plain-link.md")
	assert.True(t, ok, "a link to a plain file is followed")
	require.NoError(t, err)
	ok, err = taskproof.NewWorld(task.Task{Worktree: work}).Exists("missing.md")
	assert.False(t, ok)
	require.NoError(t, err)
	assert.Empty(t, taskproof.GuardedPlace("/Users/alex/DocumentsOld/a", "/Users/alex"))
	assert.Equal(t, "~/Documents", taskproof.GuardedPlace("/users/ALEX/documents/a", "/Users/alex"))
}
