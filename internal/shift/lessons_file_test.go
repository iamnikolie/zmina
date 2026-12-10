package shift

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// lessonsCrew is a crew whose lessons repository is repo (agents inside it) and a seat's boot, as a typed-to Claude role.
func lessonsCrew(t *testing.T, repo, lessons string) fix {
	t.Helper()

	body := "agents: " + filepath.Join(repo, "agents") + "\nlessons:\n  repo: " + repo + "\n" + lessons + crewYAML
	f := fixtureWith(t, body)
	f.s.Crew.Roles["designer"].Boot = "read AGENTS.md"

	return f
}

func writeFile(t *testing.T, path string) {
	t.Helper()

	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte("# rules\n"), 0o644))
}

// A role of a crew with lessons on is told where its landed lessons are, as an absolute path, after the lesson rule and
// before the command sheet; the same file a lesson lands in (lesson.Targets): the repository's CLAUDE.md, its AGENTS.md
// when it has one, the crew file's lessons.targets entry for the role.
func TestBootNamesTheFileOfTheRolesLessons(t *testing.T) {
	repo := t.TempDir()
	writeFile(t, filepath.Join(repo, "CLAUDE.md"))

	f := lessonsCrew(t, repo, "  targets:\n    harvester: docs/harvester.md\n")
	designer, harvester := f.s.Crew.Roles["designer"], f.s.Crew.Roles["harvester"]
	harvester.Boot = "read the brief"

	line := LessonsAtRule(filepath.Join(repo, "CLAUDE.md"))
	assert.Contains(t, line, "before your first task")
	assert.Contains(t, line, "another repository")

	boot := f.s.BootText(designer)
	assert.Equal(t, 1, strings.Count(boot, line))
	assert.Contains(t, boot, LessonRule+"\n\n"+line+"\n\n"+CommandSheet, "after the lesson rule, before the sheet")
	assert.Contains(t, f.s.bootText(designer, false), line, "the boot typed again after a /clear, too")

	designer.Runtime = "codex"
	assert.Contains(t, f.s.BootText(designer), line, "a Codex seat's too")
	designer.Runtime = ""

	assert.NotContains(t, f.s.BootText(harvester), line, "its target file is not there yet")
	assert.NotContains(t, f.s.BootText(harvester), "docs/harvester.md")

	writeFile(t, filepath.Join(repo, "docs", "harvester.md"))
	assert.Contains(t, f.s.BootText(harvester), LessonsAtRule(filepath.Join(repo, "docs", "harvester.md")), "the role's lessons.targets file")
	assert.NotContains(t, f.s.BootText(harvester), line, "not the repository's CLAUDE.md")
	assert.Contains(t, f.s.BootText(designer), line, "a role with no target keeps CLAUDE.md")

	writeFile(t, filepath.Join(repo, "AGENTS.md"))
	assert.Contains(t, f.s.BootText(designer), LessonsAtRule(filepath.Join(repo, "AGENTS.md")), "AGENTS.md first when the repository has it")
	assert.NotContains(t, f.s.BootText(designer), line)
}

// A role with its own AGENT.md in the agents dir has its lessons there, and the lessons for every seat, which land in the
// repository's shared file, are named too: the role may not load that file when it works in another repository. The
// shared file is the repository's AGENTS.md when it has one, else its CLAUDE.md.
func TestBootNamesTheRolesOwnAgentFileAndTheSharedOne(t *testing.T) {
	repo := t.TempDir()
	own := filepath.Join(repo, "agents", "designer", "AGENT.md")
	writeFile(t, filepath.Join(repo, "CLAUDE.md"))
	writeFile(t, own)

	f := lessonsCrew(t, repo, "")
	r := f.s.Crew.Roles["designer"]

	line := LessonsAtRule(own, filepath.Join(repo, "CLAUDE.md"))
	assert.Equal(t, 1, strings.Count(f.s.BootText(r), line))
	assert.Contains(t, f.s.BootText(r), LessonRule+"\n\n"+line+"\n\n"+CommandSheet, "one line, in the place of the one-file line")
	assert.Contains(t, line, "`"+own+"` and, for every seat, `"+filepath.Join(repo, "CLAUDE.md")+"`")

	writeFile(t, filepath.Join(repo, "AGENTS.md"))
	assert.Contains(t, f.s.BootText(r), LessonsAtRule(own, filepath.Join(repo, "AGENTS.md")), "the repository's AGENTS.md first, as for a role without a file")
	assert.NotContains(t, f.s.BootText(r), filepath.Join(repo, "CLAUDE.md"))

	d := f.s.Crew.Roles["dispatcher"]
	assert.NotContains(t, f.s.BootText(d), repo, "the dispatcher hears no pointer")

	f.s.Crew.Lessons.On = false
	assert.NotContains(t, f.s.BootText(r), "Your landed lessons are in", "lessons off")
}

// The shared file missing, or the same file as the role's own: one path, the role's own.
func TestBootNamesOneFileWhenTheSharedOneIsMissingOrTheSame(t *testing.T) {
	repo := t.TempDir()
	own := filepath.Join(repo, "agents", "designer", "AGENT.md")
	writeFile(t, own)

	f := lessonsCrew(t, repo, "")
	r := f.s.Crew.Roles["designer"]

	boot := f.s.BootText(r)
	assert.Contains(t, boot, LessonsAtRule(own), "no CLAUDE.md or AGENTS.md in the repository: its own file only")
	assert.NotContains(t, boot, "for every seat")

	// The lessons repository is the role's own directory: its AGENTS.md is the role's file, said once.
	dir := filepath.Join(repo, "agents", "designer")
	require.NoError(t, os.Remove(own))

	ownAgents := filepath.Join(dir, "AGENTS.md")
	writeFile(t, ownAgents)

	same := fixtureWith(t, "agents: "+filepath.Join(repo, "agents")+"\nlessons:\n  repo: "+dir+"\n"+crewYAML)
	sr := same.s.Crew.Roles["designer"]
	sr.Boot = "read AGENTS.md"

	boot = same.s.BootText(sr)
	assert.Contains(t, boot, LessonsAtRule(ownAgents))
	assert.NotContains(t, boot, "for every seat")
	assert.Equal(t, 1, strings.Count(boot, ownAgents), "one path")

	// The shared file is a link to the role's own: the same file under another name is not a second file.
	link := filepath.Join(repo, "CLAUDE.md")
	require.NoError(t, os.Symlink(ownAgents, link))

	f = lessonsCrew(t, repo, "")
	boot = f.s.BootText(f.s.Crew.Roles["designer"])
	assert.Contains(t, boot, LessonsAtRule(ownAgents))
	assert.NotContains(t, boot, link)
}

// With no lessons.repo the repository is the one the agents dir is in.
func TestBootFindsTheLessonsRepositoryFromTheAgentsDir(t *testing.T) {
	repo := t.TempDir()
	real, err := filepath.EvalSymlinks(repo)
	require.NoError(t, err)

	require.NoError(t, os.MkdirAll(filepath.Join(repo, ".git"), 0o755))
	writeFile(t, filepath.Join(repo, "CLAUDE.md"))
	require.NoError(t, os.MkdirAll(filepath.Join(repo, "agents"), 0o755))

	f := fixtureWith(t, "agents: "+filepath.Join(repo, "agents")+"\nlessons: on\n"+crewYAML)
	r := f.s.Crew.Roles["designer"]
	r.Boot = "read AGENTS.md"

	assert.Contains(t, f.s.BootText(r), LessonsAtRule(filepath.Join(real, "CLAUDE.md")))
}

// Lessons off, the file missing, no repository, the dispatcher: no line.
func TestBootSaysNothingOfTheLessonsFileUnlessItIsThere(t *testing.T) {
	repo := t.TempDir()
	f := lessonsCrew(t, repo, "")
	r := f.s.Crew.Roles["designer"]

	assert.NotContains(t, f.s.BootText(r), "Your landed lessons are in", "no CLAUDE.md in the repository yet")

	writeFile(t, filepath.Join(repo, "CLAUDE.md"))

	d := f.s.Crew.Roles["dispatcher"]
	assert.Contains(t, f.s.BootText(r), "Your landed lessons are in")
	assert.NotContains(t, f.s.BootText(d), "Your landed lessons are in", "the dispatcher hears no sheet and no pointer")
	assert.NotContains(t, f.s.BootText(d), repo)

	f.s.Crew.Lessons.On = false
	assert.NotContains(t, f.s.BootText(r), "Your landed lessons are in", "lessons off")
	assert.NotContains(t, f.s.BootText(r), repo)

	f.s.Crew.Lessons.On = true
	require.NoError(t, os.Mkdir(filepath.Join(repo, "docs"), 0o755))
	f.s.Crew.Lessons.Targets = map[string]string{"designer": "docs"}
	assert.NotContains(t, f.s.BootText(r), "Your landed lessons are in", "a directory is no file")

	f.s.Crew.Lessons.Targets = nil
	f.s.Crew.Lessons.Repo = ""
	f.s.Crew.Agents = ""
	assert.NotContains(t, f.s.BootText(r), "Your landed lessons are in", "no lessons.repo and no agents dir to find a repository from")

	r.Boot = ""
	f.s.Crew.Lessons.Repo = repo
	assert.NotContains(t, f.s.BootText(r), "Your landed lessons are in", "a role with no boot hears none of the rules")
}

// The pointer is counted in the rules a fresh start carries (the size doctor shows), and it stays short: TestRulesSize
// keeps the bound on the whole. A role with its own file and the shared one names two paths, and the line grows by the
// words that say so and the second path, no more.
func TestLessonsFileLineIsCountedAndShort(t *testing.T) {
	repo := t.TempDir()
	writeFile(t, filepath.Join(repo, "CLAUDE.md"))

	body := "agents: " + filepath.Join(repo, "agents") + "\nlessons:\n  repo: " + repo + "\nread_guard: true\n" +
		strings.Replace(crewYAML, "  designer:\n", "  designer:\n    boot: read the brief\n", 1)
	f, _ := nativeFixture(t, body)
	r := f.s.Crew.Roles["designer"]

	with := f.s.RulesSize(r)
	f.s.Crew.Lessons.On = false
	without := f.s.RulesSize(r)

	file := filepath.Join(repo, "CLAUDE.md")
	line := LessonsAtRule(file)
	assert.Equal(t, len(LessonRule)+2+len(line)+2, with-without)
	assert.Less(t, len(line)-len(file), 180, "the line itself stays short: a path is all it grows by")

	f.s.Crew.Lessons.On = true
	assert.Equal(t, len(f.s.BootText(r))-len(r.Boot), f.s.RulesSize(r))

	own := filepath.Join(repo, "agents", "designer", "AGENT.md")
	writeFile(t, own)

	both := f.s.RulesSize(r)
	two := LessonsAtRule(own, file)
	assert.Equal(t, len(LessonRule)+2+len(two)+2, both-without)
	assert.Less(t, len(two)-len(own)-len(file), 200, "the two-path line stays short: two paths are all it grows by")
}
