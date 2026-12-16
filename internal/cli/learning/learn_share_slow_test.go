//go:build slow

package learning_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/learning"
	"github.com/iamnikolie/zmina/internal/cli/ops/itemview"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/retro"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/stretchr/testify/require"
)

func learnAppendConfig(t *testing.T, path, block string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, append(raw, []byte(block)...), 0o600))
}

func learnShareSource(t *testing.T, path string) (lesson.Lesson, string) {
	t.Helper()
	repo := t.TempDir()
	git := testgit.In(t, repo)
	git("init", "-q", "-b", "main")
	file := filepath.Join(repo, "AGENTS.md")
	rule := "Include a reproducible example."
	require.NoError(t, os.WriteFile(file, []byte("Instructions\n"), 0o600))
	git("add", "AGENTS.md")
	git("commit", "-qm", "Start instructions")
	require.NoError(t, os.WriteFile(file, []byte("Instructions\n- "+rule+"\n"), 0o600))
	git("commit", "-qam", "Record instruction")
	learnAppendConfig(t, path, "lessons:\n  repo: "+repo+"\n  branch: main\n")
	c := mustCrew(t, path)
	lock, err := shift.Lock(c.StateDir())
	require.NoError(t, err)
	defer lock.Release()
	store := itemview.LessonStore(c)
	now := time.Now().UTC().AddDate(0, 0, -18)
	item, err := store.Add(lesson.Lesson{Rule: rule, Role: "dispatcher", Why: "private rationale", Task: "T-5", Applies: lesson.Every}, now)
	require.NoError(t, err)
	item.State = lesson.Merged
	item.Commit = git("rev-parse", "HEAD")
	item.Reason = "AGENTS.md"
	item.Landed = now
	item.Verdict = "applied"
	require.NoError(t, store.Put(item))
	return item, repo
}

func TestLearnShareVerifiedCandidateAndRetry(t *testing.T) {
	file, ops := nodeHome(t)
	t.Setenv("CODEX_THREAD_ID", "")
	source, repo := learnShareSource(t, ops)
	args := []string{"learn", "share", "ops", "LS-1", "--as", "dispatcher", "--json"}
	dst := itemview.LessonStore(mustCrew(t, file))
	out := coordRun(t, file, args...)
	var preview learning.ShareResult
	require.NoError(t, json.Unmarshal([]byte(out), &preview))
	require.Equal(t, source.Rule, preview.Source.Rule)
	require.Equal(t, "laptop/ops", preview.Source.Place)
	require.Len(t, preview.Receipt, 64)
	require.NotContains(t, out, "private")
	require.NotContains(t, out, "T-5")
	require.NoDirExists(t, dst.Dir)
	_, _, err := zm(t, file, append(args, "--approve", strings.Repeat("a", 64))...)
	require.ErrorContains(t, err, "approval differs")
	require.NoDirExists(t, dst.Dir)
	approve := append(args, "--approve", preview.Receipt)
	for i := range 2 {
		out = coordRun(t, file, approve...)
		var result learning.ShareResult
		require.NoError(t, json.Unmarshal([]byte(out), &result))
		require.Equal(t, i == 0, result.Added)
		require.Equal(t, "LS-1", result.LocalID)
		require.Equal(t, lesson.New, result.State)
	}
	all, err := dst.All()
	require.NoError(t, err)
	require.Len(t, all, 1)
	require.Equal(t, source.Commit, all[0].Origin.Commit)
	require.Equal(t, preview.Receipt, all[0].Origin.Receipt)
	require.Equal(t, lesson.Unsure, all[0].Applies)
	require.Empty(t, all[0].Commit)
	require.Empty(t, all[0].Task)
	require.False(t, all[0].Relapsed)
	require.NotContains(t, all[0].Why, "private")
	require.NoError(t, os.WriteFile(filepath.Join(dst.Dir, "LS-99.json"), []byte("{"), 0o600))
	_, _, err = zm(t, file, approve...)
	require.ErrorContains(t, err, "LS-99")
	git := testgit.In(t, repo)
	git("revert", "--no-edit", source.Commit)
	_, _, err = zm(t, file, approve...)
	require.ErrorContains(t, err, "no longer")
	require.Empty(t, outboxBodies(t))
}

func TestLearnShareRefusesUnverifiedSourcesAndDenyOnBothEnds(t *testing.T) {
	file, ops := nodeHome(t)
	t.Setenv("CODEX_THREAD_ID", "")
	source, repo := learnShareSource(t, ops)
	args := []string{"learn", "share", "ops", "LS-1", "--as", "dispatcher"}
	c := mustCrew(t, ops)
	put := func(item lesson.Lesson) {
		lock, err := shift.Lock(c.StateDir())
		require.NoError(t, err)
		defer lock.Release()
		require.NoError(t, itemview.LessonStore(c).Put(item))
	}
	for name, change := range map[string]func(*lesson.Lesson){
		"probation":       func(l *lesson.Lesson) { l.Landed = time.Now().UTC() },
		"relapse":         func(l *lesson.Lesson) { l.Relapsed = true },
		"task":            func(l *lesson.Lesson) { l.Applies = lesson.Task },
		"unlanded":        func(l *lesson.Lesson) { l.State = lesson.InMR },
		"wrong rule":      func(l *lesson.Lesson) { l.Rule = "Instructions" },
		"other commit":    func(l *lesson.Lesson) { l.Commit = testgit.Run(t, repo, "rev-parse", "HEAD^") },
		"wrong file":      func(l *lesson.Lesson) { l.Reason = "private.md" },
		"partial sha":     func(l *lesson.Lesson) { l.Commit = source.Commit[:12] },
		"unreachable sha": func(l *lesson.Lesson) { l.Commit = strings.Repeat("3", 40) },
	} {
		t.Run(name, func(t *testing.T) {
			item := source
			change(&item)
			put(item)
			_, _, err := zm(t, file, args...)
			require.Error(t, err)
		})
	}
	put(source)
	deny := filepath.Join(t.TempDir(), "deny")
	require.NoError(t, os.WriteFile(deny, []byte("reproducible\n"), 0o600))
	learnAppendConfig(t, file, "lessons:\n  deny: "+deny+"\n")
	_, _, err := zm(t, file, args...)
	require.ErrorContains(t, err, "withheld")
	require.NoError(t, os.WriteFile(deny, []byte("other\n"), 0o600))
	learnAppendConfig(t, ops, "  deny: "+deny+"\n")
	require.Contains(t, coordRun(t, file, args...), "Preview")
	require.NoError(t, os.WriteFile(deny, []byte("reproducible\n"), 0o600))
	_, _, err = zm(t, ops, "learn", "export-lesson", "LS-1", "--probe", "abc")
	require.ErrorContains(t, err, "withheld")
	require.NoDirExists(t, itemview.LessonStore(mustCrew(t, file)).Dir)
}

func TestLearnRetroAndShareCertifiedPeer(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "")
	file, _ := nodeHome(t)
	peer := farBox(t, os.Getenv("HOME"), file)
	retroFixture(t, peer)
	source, _ := learnShareSource(t, peer)
	coordRun(t, file, "org", "set", "acme", "--home", "laptop", "--member", "default=laptop", "--member", "ops=box")
	out := coordRun(t, file, "learn", "retro", "--week", "2026-01-05", "--weeks", "1", "--org", "acme", "--json")
	var report retro.Report
	require.NoError(t, json.Unmarshal([]byte(out), &report))
	require.Len(t, report.Crews, 2, out)
	require.Equal(t, 3, report.Totals[0].Done)
	require.NotContains(t, out, "private")
	require.Contains(t, out, "box/ops")
	require.Contains(t, out, "laptop/default")
	a := over(&cli.App{CrewFile: file})
	local, err := a.RetroReport(t.Context(), "acme", report.Window, time.Now(), false)
	require.NoError(t, err)
	require.Len(t, local.Crews, 1)
	require.Contains(t, strings.Join(local.Problems, " "), "remote member excluded")
	args := []string{"learn", "share", "box/ops", "LS-1", "--as", "dispatcher", "--json"}
	out = coordRun(t, file, args...)
	var preview learning.ShareResult
	require.NoError(t, json.Unmarshal([]byte(out), &preview))
	require.Equal(t, source.Commit, preview.Source.Commit)
	require.NotContains(t, out, "private")
	out = coordRun(t, file, append(args, "--approve", preview.Receipt)...)
	var result learning.ShareResult
	require.NoError(t, json.Unmarshal([]byte(out), &result))
	require.True(t, result.Added)
	require.Equal(t, "box/ops", result.Source.Place)
	require.Empty(t, outboxBodies(t))
}
