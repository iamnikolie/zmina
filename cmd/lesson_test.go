package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/shift"
)

// withTop puts top-level keys into a test crew file (testCrew writes roles last).
func withTop(t *testing.T, path, top string) {
	t.Helper()

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, []byte(strings.Replace(string(raw), "roles:\n", top+"roles:\n", 1)), 0o600))
}

func TestLessonAddRefusesSecretsAndStoresTheRest(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	t.Setenv("ZMINA_ROLE", "dev")

	out, _, err := zm(t, file, "lesson", "add", "Run make lint before a commit", "--why", "CI failed twice",
		"--applies", "this role", "--task", "1")
	require.NoError(t, err)
	assert.Equal(t, "LS-1\n", out)

	key := "AKIA" + strings.Repeat("Z", 16)
	_, _, err = zm(t, file, "lesson", "add", "Use the key "+key, "--why", "it works")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "aws key")
	assert.NotContains(t, err.Error(), key, "the scan never echoes the secret")
	assert.Contains(t, err.Error(), "item 1 of the input refused", "a place in the input, not an id: LS-1 exists")
	assert.NotContains(t, err.Error(), "lesson 1", "a bare number beside the word lesson reads as LS-1")

	md := filepath.Join(t.TempDir(), "l.md")
	require.NoError(t, os.WriteFile(md, []byte("### Say the file a result is in\nWhy: the owner looked twice\n"+
		"Applies to: every seat\nIn a file already: no\n"), 0o600))
	out, _, err = zm(t, file, "lesson", "add", "--file", md)
	require.NoError(t, err)
	assert.Equal(t, "LS-2\n", out)

	out, _, err = zm(t, file, "lesson", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "LS-1   new     dev        role         Run make lint before a commit")
	assert.Contains(t, out, "lessons: 2 waiting · triage off (lessons: on in the crew file)")

	out, _, err = zm(t, file, "lesson", "show", "ls-1")
	require.NoError(t, err)
	assert.Contains(t, out, "from dev T-1")
	assert.True(t, strings.HasPrefix(out, "LS-1 · "), "shown as LS-1 whatever way it was asked for: %q", out)

	out, _, err = zm(t, file, "lesson", "show", "1")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(out, "LS-1 · "), "a bare number is read, and shown, as LS-1: %q", out)

	_, _, err = zm(t, file, "lesson", "triage")
	require.Error(t, err, "off by default: a run by hand says so")
	assert.Contains(t, err.Error(), "lessons: on")
}

// The same rule from the same role is the lesson it filed already: its id again, nothing new, a word on stderr. Another
// role's same rule is its own lesson.
func TestLessonAddDedupesTheSameRuleFromTheSameRole(t *testing.T) {
	file := testCrew(t, "  dev:\n  qa:\n")
	t.Setenv("ZMINA_ROLE", "dev")

	out, _, err := zm(t, file, "lesson", "add", "Run make lint before a commit", "--why", "CI failed twice")
	require.NoError(t, err)
	assert.Equal(t, "LS-1\n", out)

	out, errOut, err := zm(t, file, "lesson", "add", "  run make lint  before a commit.", "--why", "again")
	require.NoError(t, err)
	assert.Equal(t, "LS-1\n", out)
	assert.Contains(t, errOut, "LS-1: you filed this rule already (new); nothing new is filed")

	// In one file twice: one lesson.
	md := filepath.Join(t.TempDir(), "l.md")
	require.NoError(t, os.WriteFile(md, []byte("### Say the file a result is in\nWhy: a\nApplies to: every seat\nIn a file already: no\n\n"+
		"### Say the file a result is in\nWhy: b\nApplies to: every seat\nIn a file already: no\n"), 0o600))
	out, _, err = zm(t, file, "lesson", "add", "--file", md)
	require.NoError(t, err)
	assert.Equal(t, "LS-2\nLS-2\n", out)

	t.Setenv("ZMINA_ROLE", "qa")
	out, _, err = zm(t, file, "lesson", "add", "Run make lint before a commit", "--why", "CI failed")
	require.NoError(t, err)
	assert.Equal(t, "LS-3\n", out, "another role's lesson")

	all, err := lessonStore(mustCrew(t, file)).All()
	require.NoError(t, err)
	assert.Len(t, all, 3)

	out, _, err = zm(t, file, "log", "--full")
	require.NoError(t, err)
	assert.Equal(t, 2, strings.Count(out, "lesson-dup"))
}

// A checkpoint's lessons section is filed as lessons and does not stay in the record.
func TestCheckpointLessonsSection(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	_, _, err := zm(t, file, "task", "new", "dev", "Fix the build")
	require.NoError(t, err)

	body := filepath.Join(t.TempDir(), "cp.json")
	raw, err := json.Marshal(map[string]string{"summary": "halfway", "done": "x", "remaining": "x",
		"open_questions": "none", "artifacts": "x", "next_step": "x",
		"lessons": "### Pin the Go version\nWhy: a bump raised go.mod\nApplies to: one task\n"})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(body, raw, 0o600))

	_, _, err = zm(t, file, "task", "checkpoint", "1", "--file", body)
	require.NoError(t, err)

	out, _, err := zm(t, file, "lesson", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "LS-1   new     dev        task         Pin the Go version")

	out, _, err = zm(t, file, "task", "checkpoint", "1", "--json")
	require.NoError(t, err)
	assert.Contains(t, out, "halfway")
	assert.NotContains(t, out, "Pin the Go version", "filed, not kept in the record")
}

// A crew whose handoff shape names a lessons section asks its roles for lessons: the record is held to the shape
// without it, so a checkpoint with lessons, with none, and with the section left out are all saved.
func TestCheckpointLessonsSectionNamedByTheShape(t *testing.T) {
	file := testCrew(t, "  dev:\n    handoff: {sections: [{name: summary, guidance: state}, {name: lessons, guidance: rules}]}\n")
	_, _, err := zm(t, file, "task", "new", "dev", "Fix the build")
	require.NoError(t, err)

	save := func(values map[string]string) error {
		body := filepath.Join(t.TempDir(), "cp.json")
		raw, err := json.Marshal(values)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(body, raw, 0o600))

		_, _, err = zm(t, file, "task", "checkpoint", "1", "--file", body)

		return err
	}

	require.NoError(t, save(map[string]string{"summary": "one",
		"lessons": "### Pin the Go version\nWhy: a bump raised go.mod\nApplies to: one task\n"}))
	require.NoError(t, save(map[string]string{"summary": "two", "lessons": "none"}))
	require.NoError(t, save(map[string]string{"summary": "three", "lessons": ""}))
	require.NoError(t, save(map[string]string{"summary": "four"}))

	out, _, err := zm(t, file, "lesson", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "LS-1   new     dev        task         Pin the Go version")
	assert.NotContains(t, out, "LS-2", "none and an empty section file nothing")

	out, _, err = zm(t, file, "task", "checkpoint", "1", "--json")
	require.NoError(t, err)
	assert.Contains(t, out, "four")
	assert.NotContains(t, out, "lessons", "the record carries no lessons section")

	// The packet still asks for it.
	out, _, err = zm(t, file, "task", "handoff", "1", "--json")
	require.NoError(t, err)
	assert.Contains(t, out, "lessons")
}

func TestLessonsDue(t *testing.T) {
	c := &crew.Crew{Lessons: crew.Lessons{On: true, At: "06:00"}}
	morning := time.Date(2026, 11, 9, 6, 30, 0, 0, c.Location())

	assert.True(t, lesson.Due(c, lesson.RunState{}, 3, morning))
	assert.False(t, lesson.Due(c, lesson.RunState{}, 0, morning), "nothing waits")
	assert.False(t, lesson.Due(c, lesson.RunState{}, 3, morning.Add(-time.Hour)), "before its time")
	assert.False(t, lesson.Due(c, lesson.RunState{LastRun: morning.Add(-10 * time.Minute)}, 3, morning), "ran today")
	assert.True(t, lesson.Due(c, lesson.RunState{LastRun: morning.Add(-24 * time.Hour)}, 3, morning), "ran yesterday")
	assert.True(t, lesson.Due(c, lesson.RunState{Open: &lesson.Open{Branch: "lessons/x"}}, 3, morning), "an open MR takes them")
	assert.False(t, lesson.Due(c, lesson.RunState{Running: morning.Add(-5 * time.Minute)}, 3, morning), "one is going")

	off := &crew.Crew{Lessons: crew.Lessons{}}
	assert.False(t, lesson.Due(off, lesson.RunState{}, 3, morning), "off")
}

// A spent week skips the day's run once: the ticker's start records the day, so it is not due again at the next beat.
func TestLessonsSpentWeekSkipsTheDayOnce(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	_, checkout := lessonsRepo(t)
	withTop(t, file, "agents: "+filepath.Join(checkout, "agents")+"\nlessons:\n  enabled: true\n  at: \"00:00\"\n  week_budget: 0.4\n")
	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err := zm(t, file, "lesson", "add", "Say which file a result is in", "--why", "the owner asked", "--applies", "every")
	require.NoError(t, err)

	_, _, err = zm(t, file, "lesson", "triage")
	require.Error(t, err, "by hand the spent week is said")
	assert.Contains(t, err.Error(), "budget is spent")

	c := mustCrew(t, file)
	st, err := lesson.LoadState(lessonDir(c))
	require.NoError(t, err)
	assert.True(t, st.LastRun.IsZero(), "a run by hand leaves the day's run due")

	_, _, err = zm(t, file, "lesson", "triage", "--scheduled")
	require.NoError(t, err, "the ticker's start is quiet")

	st, err = lesson.LoadState(lessonDir(c))
	require.NoError(t, err)
	assert.False(t, st.LastRun.IsZero(), "the skipped day is recorded")
	assert.False(t, lesson.Due(c, st, 1, time.Now()), "not due again at the next beat")
}

// lessonsRepo is an agentic-os with an origin, the crew's agents dir in it.
func lessonsRepo(t *testing.T) (origin, checkout string) {
	t.Helper()

	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "alex")
	t.Setenv("GIT_AUTHOR_EMAIL", "alex@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "alex")
	t.Setenv("GIT_COMMITTER_EMAIL", "alex@example.com")

	root := t.TempDir()
	origin, checkout = filepath.Join(root, "origin.git"), filepath.Join(root, "agentic-os")

	run := func(dir string, args ...string) {
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		require.NoError(t, err, "%v: %s", args, out)
	}

	run(root, "init", "-q", "--bare", "-b", "main", origin)
	run(root, "clone", "-q", origin, checkout)
	run(checkout, "checkout", "-q", "-b", "main")
	require.NoError(t, os.MkdirAll(filepath.Join(checkout, "agents", "dev"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(checkout, "CLAUDE.md"), []byte("# Rules\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(checkout, "agents", "dev", "AGENT.md"), []byte("# dev\n"), 0o644))
	run(checkout, "add", ".")
	run(checkout, "commit", "-q", "-m", "start")
	run(checkout, "push", "-q", "origin", "main")
	run(checkout, "remote", "set-head", "origin", "main")

	return origin, checkout
}

// A run by hand on a crew with lessons on: the branch is pushed, the lessons ride in it, the owner gets one todo
// with the MR and the waiting count; when the MR is merged the todo is done and the checkout catches up.
func TestLessonTriageEndToEnd(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	origin, checkout := lessonsRepo(t)
	withTop(t, file, "agents: "+filepath.Join(checkout, "agents")+"\nlessons: on\n")
	t.Setenv("ZMINA_ROLE", "dev")

	for _, rule := range []string{"Say which file a result is in", "Reply short"} {
		_, _, err := zm(t, file, "lesson", "add", rule, "--why", "the owner asked", "--applies", "every")
		require.NoError(t, err)
	}

	was := lessonSeat
	t.Cleanup(func() { lessonSeat = was })

	lessonSeat = func(string) lesson.Seat {
		return func(_ context.Context, _, prompt, schema string, _ float64) ([]byte, error) {
			var structured any = lesson.Plan{Items: []lesson.Item{
				{ID: "LS-1", Verdict: "every", File: "CLAUDE.md", New: "- Say which file a result is in.", Reason: "all"},
				{ID: "LS-2", Verdict: "written", Reason: "said in CLAUDE.md"},
			}}
			if schema == lesson.CheckSchema {
				structured = map[string]any{"checks": []lesson.Check{{ID: "LS-1", OK: true, Reason: "fine"}}}
			}

			// The second run has the third lesson alone.
			if strings.Contains(prompt, `"LS-3"`) {
				structured = lesson.Plan{Items: []lesson.Item{{ID: "LS-3", Verdict: "every", File: "CLAUDE.md", New: "- A third.", Reason: "all"}}}
				if schema == lesson.CheckSchema {
					structured = map[string]any{"checks": []lesson.Check{{ID: "LS-3", OK: true, Reason: "fine"}}}
				}
			}

			raw, _ := json.Marshal(structured)

			return json.Marshal(map[string]any{"subtype": "success", "total_cost_usd": 0.4,
				"structured_output": json.RawMessage(raw)})
		}
	}

	out, _, err := zm(t, file, "lesson", "triage")
	require.NoError(t, err)
	assert.Contains(t, out, "LS-1 -> CLAUDE.md")
	assert.Contains(t, out, "cost $0.80")

	_, _, err = zm(t, file, "lesson", "add", "A third", "--why", "later", "--applies", "unsure")
	require.NoError(t, err)

	out, _, err = zm(t, file, "lesson", "ls", "--all")
	require.NoError(t, err)
	assert.Contains(t, out, "LS-1   in-mr")
	assert.Contains(t, out, "LS-2   dropped")
	assert.Contains(t, out, "lessons: 1 waiting · branch lessons/")

	todo, _, err := zm(t, file, "todo", "ls")
	require.NoError(t, err)
	assert.Contains(t, todo, "Lessons MR to review")

	branch := gitOut(t, origin, "for-each-ref", "--format=%(refname:short)", "refs/heads/lessons/")
	require.NotEmpty(t, branch)

	a := &app{out: os.Stdout, err: os.Stderr, crew: file}

	// While it is open the todo learns how many lessons wait.
	a.lessonsFollow(mustCrew(t, file), mustLessonState(t, file), 1, time.Now())

	var st lesson.RunState
	require.NoError(t, a.readState(func(s *shift.Shift) error {
		st, _ = lesson.LoadState(lessonDir(s.Crew))
		assert.Equal(t, []string{"LS-1"}, st.Open.Applied, "only committed lessons: a squash is known by their names")
		ask, err := askStore(s.Crew).Get(st.Open.Todo)
		require.NoError(t, err)
		assert.Contains(t, ask.Text, "1 new lessons wait for this MR.")

		return nil
	}))

	// The next run adds them to the open MR: its branch moves on, its todo says what was added, no second MR or todo.
	out, _, err = zm(t, file, "lesson", "triage")
	require.NoError(t, err)
	assert.Contains(t, out, "LS-3 -> CLAUDE.md")
	assert.Equal(t, []string{branch}, strings.Fields(gitOut(t, origin, "for-each-ref", "--format=%(refname:short)", "refs/heads/lessons/")))
	assert.Equal(t, "2", gitOut(t, origin, "rev-list", "--count", "main.."+branch))

	require.NoError(t, a.readState(func(s *shift.Shift) error {
		st, _ = lesson.LoadState(lessonDir(s.Crew))
		assert.Equal(t, []string{"LS-1", "LS-3"}, st.Open.Applied)
		assert.Equal(t, gitOut(t, origin, "rev-parse", branch), st.Open.Tip)
		ask, err := askStore(s.Crew).Get(st.Open.Todo)
		require.NoError(t, err)
		assert.Contains(t, ask.Text, "LS-3 -> CLAUDE.md: A third")
		assert.NotContains(t, ask.Text, "new lessons wait for this MR.")

		return nil
	}))

	todo, _, err = zm(t, file, "todo", "ls")
	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(todo, "Lessons MR to review"))

	// The owner merges it on the forge and the source branch goes.
	other := filepath.Join(t.TempDir(), "other")
	gitOut(t, filepath.Dir(other), "clone", "-q", origin, other)
	gitOut(t, other, "merge", "-q", "--no-ff", "-m", "Merge lessons", "origin/"+branch)
	gitOut(t, other, "push", "-q", "origin", "main", ":"+branch)

	// He ticks the todo before the hourly check: the forge still says it was merged, and the checkout catches up.
	_, _, err = zm(t, file, "todo", "done", st.Open.Todo)
	require.NoError(t, err)
	a.lessonsBeat(time.Now().Add(lesson.Recheck))

	out, _, err = zm(t, file, "lesson", "ls", "--all")
	require.NoError(t, err)
	assert.Contains(t, out, "LS-1   merged")
	assert.Contains(t, out, "LS-3   merged")
	assert.NotContains(t, out, "branch lessons/")

	todo, _, err = zm(t, file, "todo", "ls")
	require.NoError(t, err)
	assert.NotContains(t, todo, "Lessons MR to review", "done once merged")
	assert.Contains(t, gitOut(t, checkout, "show", "HEAD:CLAUDE.md"), "Say which file a result is in", "caught up")

	usage, _, err := zm(t, file, "usage", "--since", "24h")
	require.NoError(t, err)
	assert.Contains(t, usage, "Lessons triage $1.60")
}

// mustLessonState is the crew's lessons run state.
func mustLessonState(t *testing.T, file string) lesson.RunState {
	t.Helper()

	st, err := lesson.LoadState(lessonDir(mustCrew(t, file)))
	require.NoError(t, err)

	return st
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()

	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	require.NoError(t, err, "%v: %s", args, out)

	return strings.TrimSpace(string(out))
}

func TestLessonDraftLine(t *testing.T) {
	r := lesson.Result{Branch: "lessons/2026-11-09"}
	assert.Equal(t, "pushed origin refs/heads/lessons/2026-11-09 (no MR url in the push reply)", lesson.DraftLine(r, ""))

	r.MRURL = "https://gitlab.com/acme/agentic-os/-/merge_requests/12"
	assert.Contains(t, lesson.DraftLine(r, "origin"), "not read back")

	r.Draft, r.DraftVia = "yes", "glab"
	assert.Equal(t, "draft https://gitlab.com/acme/agentic-os/-/merge_requests/12 (read by glab)", lesson.DraftLine(r, "origin"))

	r.Draft = "no"
	assert.Contains(t, lesson.DraftLine(r, "origin"), "NOT A DRAFT")

	r.Pushed = true
	assert.True(t, strings.HasPrefix(lesson.TodoText(r, lesson.Run{}, 0), "NOT A DRAFT: GitLab holds "+r.MRURL),
		"the owner reads the todo, not the log")
	assert.Contains(t, lesson.TodoText(r, lesson.Run{}, 0), "by mistake. MR "+r.MRURL+" on")
}

// A deny file that is named but cannot be read refuses lessons instead of letting them through unchecked.
func TestLessonDenyFailsClosed(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	withTop(t, file, "lessons:\n  enabled: false\n  deny: "+filepath.Join(t.TempDir(), "missing")+"\n")
	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err := zm(t, file, "lesson", "add", "Reply short", "--why", "asked")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot be read")
}

// A push the remote refuses holds the daily run: the same refusal would cost the seats again each day.
func TestLessonsHeldAfterARefusedPush(t *testing.T) {
	c := &crew.Crew{Lessons: crew.Lessons{On: true, At: "06:00"}}
	morning := time.Date(2026, 11, 9, 6, 30, 0, 0, c.Location())

	assert.False(t, lesson.Due(c, lesson.RunState{Held: "push refused"}, 3, morning))
}

// A role with its own AGENT.md keeps it; one without goes to the crew file's target, else the repository's AGENTS.md, else
// its CLAUDE.md.
func TestLessonTargets(t *testing.T) {
	file := testCrew(t, "  dev:\n  ops:\n  qa:\n")
	_, checkout := lessonsRepo(t)
	withTop(t, file, "agents: "+filepath.Join(checkout, "agents")+"\nlessons:\n  targets: {qa: docs/qa.md}\n")

	got := lesson.Targets(mustCrew(t, file), checkout)
	assert.NotContains(t, got, "dev", "it has its AGENT.md")
	assert.Equal(t, "CLAUDE.md", got["ops"], "no AGENTS.md in the repository")
	assert.Equal(t, "docs/qa.md", got["qa"])

	require.NoError(t, os.WriteFile(filepath.Join(checkout, "AGENTS.md"), []byte("# Agents\n"), 0o644))
	assert.Equal(t, "AGENTS.md", lesson.Targets(mustCrew(t, file), checkout)["ops"])
}

// questionSeat is a lessons seat that answers every lesson in its prompt as a conflict, with the question asks gives
// its rule (default: the rule's own words turned into a question), and commits nothing.
func questionSeat(t *testing.T, asks func(rule string) string) {
	t.Helper()

	was := lessonSeat
	t.Cleanup(func() { lessonSeat = was })

	itemRe := regexp.MustCompile(`"id": "(LS-[0-9]+)",\s*"rule": "([^"]*)"`)

	lessonSeat = func(string) lesson.Seat {
		return func(_ context.Context, _, prompt, _ string, _ float64) ([]byte, error) {
			var items []lesson.Item

			for _, m := range itemRe.FindAllStringSubmatch(prompt, -1) {
				q := asks(m[2])
				if q == "" {
					q = "should " + strings.ToLower(m[2]) + " hold everywhere?"
				}

				items = append(items, lesson.Item{ID: m[1], Verdict: "conflict", Question: q})
			}

			raw, _ := json.Marshal(lesson.Plan{Items: items})

			return json.Marshal(map[string]any{"subtype": "success", "total_cost_usd": 0.1, "structured_output": json.RawMessage(raw)})
		}
	}
}

// A question asked is not asked again when the same rule comes back; the same words about another rule are another
// question. Each run's new questions go to the dispatcher as a note of their own, never to the owner's todo or the
// plugins: they are hygiene.
func TestLessonQuestionsAreNotAskedTwice(t *testing.T) {
	file := pluginCrew(t, "  dev:\n  ops:\n", "  - {name: pager, quiet_when_active: off}\n")
	pager := recorder(t, file, "pager", "")
	_, checkout := lessonsRepo(t)
	withTop(t, file, "agents: "+filepath.Join(checkout, "agents")+"\nlessons: on\n")

	shared := "Should this apply to every role?"
	questionSeat(t, func(rule string) string {
		if strings.HasPrefix(rule, "Use ") {
			return shared
		}

		return ""
	})

	triage := func(role, rule string) {
		t.Helper()
		t.Setenv("ZMINA_ROLE", role)

		_, _, err := zm(t, file, "lesson", "add", rule, "--why", "it broke", "--applies", "role")
		require.NoError(t, err)
		_, _, err = zm(t, file, "lesson", "triage")
		require.NoError(t, err)
	}

	questions := func() []string {
		var out []string

		for _, n := range signalsOf(t, mustCrew(t, file)) {
			if strings.Contains(n, lesson.QuestionsTitle) {
				out = append(out, n)
			}
		}

		return out
	}

	at := time.Now()
	deliver(t, file, at)
	triage("dev", "Check the ops host after an outage")
	require.Len(t, questions(), 1)
	assert.Contains(t, questions()[0], "check the ops host after an outage")
	assert.Contains(t, questions()[0], "zmina todo add", "the note says how to put one to the owner")
	assert.Empty(t, askStore(mustCrew(t, file)).Pending(), "nothing on the owner's todo")

	// The same rule filed again by another role asks nothing new, and its lesson is settled.
	triage("ops", "Check the ops host after an outage")
	assert.Len(t, questions(), 1)

	out, _, err := zm(t, file, "log", "--full")
	require.NoError(t, err)
	assert.Contains(t, out, "1 questions not asked again")

	l, err := lessonStore(mustCrew(t, file)).Get("LS-2")
	require.NoError(t, err)
	assert.Equal(t, lesson.Dropped, l.State, "its lesson is settled all the same")
	assert.Contains(t, l.Reason, "asked before")

	// Two rules asked in the same words are two questions, both told, each in a note of its own.
	triage("dev", "Use Python for services")
	require.Len(t, questions(), 2)
	assert.Contains(t, questions()[1], "Use Python for services")

	triage("dev", "Use Go for services")
	require.Len(t, questions(), 3)
	assert.Contains(t, questions()[2], "Use Go for services")
	assert.NotContains(t, questions()[2], "Python")

	deliver(t, file, at.Add(time.Minute))
	assert.Empty(t, told(t, pager), "the plugins are told of none of them")
}

// A question whose note could not be queued is not remembered as asked, and its lesson stays new: the next run asks it.
func TestLessonQuestionIsAskedAgainWhenItsTodoFailed(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	_, checkout := lessonsRepo(t)
	withTop(t, file, "agents: "+filepath.Join(checkout, "agents")+"\nlessons: on\n")
	t.Setenv("ZMINA_ROLE", "dev")
	questionSeat(t, func(string) string { return "" })

	c := mustCrew(t, file)
	a := &app{crew: file, out: io.Discard, err: io.Discard}

	// The dispatcher's notes at their cap: no note can be queued.
	signals := func(n int) {
		require.NoError(t, a.withState(func(s *shift.Shift) error {
			s.State.Signals = nil
			for i := range n {
				s.State.Signals = append(s.State.Signals, fmt.Sprintf("dev: note %d", i))
			}

			return nil
		}))
	}

	_, _, err := zm(t, file, "lesson", "add", "Check the ops host after an outage", "--why", "it broke", "--applies", "role")
	require.NoError(t, err)

	signals(shift.SignalsMax)

	_, _, err = zm(t, file, "lesson", "triage")
	require.Error(t, err)
	assert.ErrorContains(t, err, "the dispatcher's note with the questions")

	st := mustLessonState(t, file)
	assert.Empty(t, st.Asked, "not asked: not remembered")

	l, err := lessonStore(c).Get("LS-1")
	require.NoError(t, err)
	assert.Equal(t, lesson.New, l.State, "kept for the next run")

	signals(0)

	_, _, err = zm(t, file, "lesson", "triage")
	require.NoError(t, err)

	assert.Contains(t, strings.Join(signalsOf(t, c), "\n"), "check the ops host after an outage")
	assert.Empty(t, askStore(c).Pending())
	assert.Len(t, mustLessonState(t, file).Asked, 1)

	l, err = lessonStore(c).Get("LS-1")
	require.NoError(t, err)
	assert.Equal(t, lesson.Dropped, l.State)
}

// A lessons run's questions an earlier build put on the owner's todo go to the dispatcher on the beat, whole, and the
// todo closes as moved; a todo of the same title from anyone but the ticker stays.
func TestOldLessonQuestionsLeaveTheOwnersTodo(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	c := mustCrew(t, file)
	store := askStore(c)

	old, err := store.Add(asks.Ask{Kind: asks.Check, Title: lesson.QuestionsTitle, Text: "The lessons run committed nothing; it has questions for you.\nQuestion: LS-4 (Use Go): every role?",
		Role: "ticker", By: "ticker"}, time.Now().Add(-48*time.Hour))
	require.NoError(t, err)
	mine, err := store.Add(asks.Ask{Kind: asks.Check, Title: lesson.QuestionsTitle, Text: "my own list", Role: "dev", By: "dev", Class: asks.Look}, time.Now())
	require.NoError(t, err)

	a := &app{out: io.Discard, err: io.Discard, crew: file}
	a.todoBeat(time.Now())

	got, err := store.Get(old.ID)
	require.NoError(t, err)
	assert.Equal(t, asks.Done, got.State)
	assert.Equal(t, lesson.QuestionsMoved, got.Answer)
	assert.Contains(t, strings.Join(signalsOf(t, c), "\n"), old.ID+", from the owner's todo: The lessons run committed nothing; it has questions for you. Question: LS-4 (Use Go): every role?")

	got, err = store.Get(mine.ID)
	require.NoError(t, err)
	assert.True(t, got.Open())

	a.todoBeat(time.Now())
	assert.Len(t, slices.DeleteFunc(signalsOf(t, c), func(n string) bool { return !strings.Contains(n, old.ID) }), 1, "once")
}

// A question's lesson is settled only once it is asked, whatever the run did besides: folded into the open MR or
// committed nothing (the dispatcher's note is written), or opened a new one (the MR's todo is). One that could not be
// asked stays new and out of the MR's lessons, so that the MR's settling leaves it alone, and the next run asks it;
// the MR's own record is kept.
func TestLessonQuestionStaysRetryableUntilItsTodoIsWritten(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only directory")
	}

	for _, mode := range []string{"fold", "new MR", "questions only"} {
		for _, fail := range []bool{false, true} {
			name := mode + "/written"
			if fail {
				name = mode + "/failed"
			}

			t.Run(name, func(t *testing.T) {
				file := testCrew(t, "  dev: {}\n")
				c := mustCrew(t, file)
				c.Lessons.Repo = t.TempDir()
				now := time.Now()
				a := &app{crew: file, out: io.Discard, err: io.Discard}

				q, err := lessonStore(c).Add(lesson.Lesson{Role: "dev", Rule: "Use Go for services"}, now)
				require.NoError(t, err)
				ap, err := lessonStore(c).Add(lesson.Lesson{Role: "dev", Rule: "Keep test fixtures neutral"}, now)
				require.NoError(t, err)

				question := q.ID + " (" + q.Rule + "): Should this apply to every role?"
				run := lesson.Run{Dir: lessonDir(c), Crew: c, Cfg: lesson.Config{Branch: "main"}, Lessons: []lesson.Lesson{q}}
				res := lesson.Result{Questions: []string{question}}
				pushed := mode != "questions only"

				if pushed {
					run.Lessons = append(run.Lessons, ap)
					res.Pushed, res.Branch, res.Base, res.Tip = true, "lessons/review", "base", "new-tip"
					res.Applied = []lesson.Applied{{ID: ap.ID, File: "AGENTS.md", Commit: "new-tip"}}
				}

				if mode == "fold" {
					mrTodo, err := askStore(c).Add(asks.Ask{Kind: asks.Check, Title: "Lessons MR to review"}, now)
					require.NoError(t, err)

					open := &lesson.Open{Branch: "lessons/review", Target: "main", Base: "base", Tip: "old-tip",
						Todo: mrTodo.ID}
					require.NoError(t, lesson.SaveState(lessonDir(c), lesson.RunState{Open: open}))

					run.Cfg.Onto = open
				}

				// full: the dispatcher's notes are at their cap, so a note cannot be queued; else they are emptied.
				finish := func(run lesson.Run, res lesson.Result, full bool) error {
					return a.withState(func(s *shift.Shift) error {
						s.State.Signals = nil
						for i := 0; full && i < shift.SignalsMax; i++ {
							s.State.Signals = append(s.State.Signals, fmt.Sprintf("dev: note %d", i))
						}

						return lesson.Finish(s, run, res, nil, false)
					})
				}

				stateOf := func(id string) lesson.State {
					l, err := lessonStore(c).Get(id)
					require.NoError(t, err)

					return l.State
				}

				// Asked: in the dispatcher's notes (fold, questions only), or on the new MR's todo; never a todo of its own.
				asking := func() bool {
					if mode == "new MR" {
						for _, p := range askStore(c).Pending() {
							if strings.Contains(p.Text, question) {
								return true
							}
						}

						return false
					}

					for _, p := range askStore(c).Pending() {
						assert.NotEqual(t, lesson.QuestionsTitle, p.Title, "no todo of its own for the owner")
					}

					return strings.Contains(strings.Join(signalsOf(t, c), "\n"), question)
				}

				was := lessonFinished
				t.Cleanup(func() { lessonFinished = was })
				lessonFinished = func(string, string, string, string, string, string, []string) (bool, bool, error) {
					return true, true, nil
				}

				settle := func() {
					a.lessonsFollow(c, mustLessonState(t, file), 0, now.Add(2*time.Hour))
					require.Nil(t, mustLessonState(t, file).Open, "the MR is settled")
					assert.Equal(t, lesson.Merged, stateOf(ap.ID), "the applied lesson is merged with it")
				}

				if !fail {
					require.NoError(t, finish(run, res, false))
					assert.True(t, asking(), "the question is asked")
					assert.Len(t, mustLessonState(t, file).Asked, 1)

					if !pushed {
						assert.Equal(t, lesson.Dropped, stateOf(q.ID), "asked: settled")

						return
					}

					st := mustLessonState(t, file)
					require.NotNil(t, st.Open)
					assert.Contains(t, st.Open.IDs, q.ID, "it rides with the MR")
					assert.Equal(t, lesson.InMR, stateOf(q.ID))

					settle()
					assert.Equal(t, lesson.Dropped, stateOf(q.ID), "settled with the MR, not merged")

					return
				}

				if mode == "new MR" {
					readOnly(t, c.Layout().Asks())
					require.Error(t, finish(run, res, false))
					require.NoError(t, os.Chmod(c.Layout().Asks(), 0o700))
				} else {
					require.Error(t, finish(run, res, true))
				}

				st := mustLessonState(t, file)
				assert.Empty(t, st.Asked, "not asked: not remembered")
				assert.Equal(t, lesson.New, stateOf(q.ID), "kept for the next run")
				assert.False(t, asking())

				if pushed {
					require.NotNil(t, st.Open, "the pushed MR is recorded all the same")
					assert.Equal(t, "new-tip", st.Open.Tip)
					assert.Contains(t, st.Open.Applied, ap.ID)
					assert.NotContains(t, st.Open.IDs, q.ID, "an unasked question does not ride with the MR")

					settle()
					assert.Equal(t, lesson.New, stateOf(q.ID), "the MR's settling leaves an unasked question alone")
				}

				// The next run, the todo writable again and the notes read, asks it.
				q, err = lessonStore(c).Get(q.ID)
				require.NoError(t, err)
				require.NoError(t, finish(lesson.Run{Dir: lessonDir(c), Crew: c, Cfg: lesson.Config{Branch: "main"},
					Lessons: []lesson.Lesson{q}}, lesson.Result{Questions: []string{question}}, false))
				mode = "questions only" // a run with nothing pushed: its questions go to the dispatcher
				assert.True(t, asking(), "asked by the next run")
				assert.Equal(t, lesson.Dropped, stateOf(q.ID))
				assert.Len(t, mustLessonState(t, file).Asked, 1)
			})
		}
	}
}

// A question in the run's own words keeps the lesson id it starts with: two about two lessons, alike but for the id,
// are two questions, each told to the dispatcher.
func TestLessonFreeQuestionsAboutTwoLessonsAreBothAsked(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	c := mustCrew(t, file)
	a := &app{crew: file, out: io.Discard, err: io.Discard}

	for _, rule := range []string{"Use Python for services", "Use Go for services"} {
		l, err := lessonStore(c).Add(lesson.Lesson{Role: "dev", Rule: rule}, time.Now())
		require.NoError(t, err)

		res := lesson.Result{Questions: []string{l.ID + " needs confirmation: should this apply to every role?"}}
		require.NoError(t, a.withState(func(s *shift.Shift) error {
			return lesson.Finish(s, lesson.Run{Dir: lessonDir(c), Crew: c, Lessons: []lesson.Lesson{l}}, res, nil, false)
		}))
	}

	assert.Empty(t, askStore(c).Pending(), "nothing on the owner's todo")

	notes := strings.Join(signalsOf(t, c), "\n")
	assert.Contains(t, notes, "LS-1 needs confirmation")
	assert.Contains(t, notes, "LS-2 needs confirmation")
}

// The remote's answer is about the MR as it was read: when a run folded new lessons into it meanwhile, the answer
// settles nothing, and the next beat asks again about what the MR is now.
func TestLessonsFollowDoesNotSettleWhatWasFoldedInMeanwhile(t *testing.T) {
	file, _, c := lessonsCrew(t, nil)

	_, _, err := zm(t, file, "lesson", "triage")
	require.NoError(t, err)

	before := mustLessonState(t, file)
	require.NotNil(t, before.Open)

	was := lessonFinished
	t.Cleanup(func() { lessonFinished = was })

	asked := []string{}
	lessonFinished = func(_, _, _, _, _, tip string, _ []string) (bool, bool, error) {
		asked = append(asked, tip)

		// The first time, a triage run folds a lesson in while the remote is asked about the old tip.
		if len(asked) == 1 {
			st := mustLessonState(t, file)
			st.Open.Tip = "b" + st.Open.Tip[1:]
			st.Open.IDs = append(st.Open.IDs, "LS-9")
			st.Open.Applied = append(st.Open.Applied, "LS-9")
			require.NoError(t, lesson.SaveState(lessonDir(c), st))
		}

		return true, true, nil
	}

	a := &app{out: io.Discard, err: os.Stderr, crew: file}
	later := time.Now().Add(lesson.CheckEvery)

	a.lessonsBeat(later)

	st := mustLessonState(t, file)
	require.NotNil(t, st.Open, "not settled on an answer about the old tip")
	assert.Contains(t, st.Open.Applied, "LS-9")
	assert.Equal(t, before.Checked, st.Checked, "not recorded as looked at")

	l, err := lessonStore(c).Get("LS-1")
	require.NoError(t, err)
	assert.Equal(t, lesson.InMR, l.State)

	log, _, err := zm(t, file, "log", "--full")
	require.NoError(t, err)
	assert.Contains(t, log, "lessons-recheck")
	assert.NotContains(t, log, "lessons-merged")

	// The next beat asks about the tip as it is now.
	a.lessonsBeat(later)
	require.Len(t, asked, 2)
	assert.Equal(t, st.Open.Tip, asked[1])
	assert.Nil(t, mustLessonState(t, file).Open)
}
