package crew

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestLessonsKey(t *testing.T) {
	dir := t.TempDir()

	c, err := Load(write(t, "dir: "+dir+"\nroles:\n  dispatcher:\n"))
	require.NoError(t, err)
	assert.False(t, c.Lessons.On, "off unless the crew file says so")

	c, err = Load(write(t, "dir: "+dir+"\nlessons: on\nroles:\n  dispatcher:\n"))
	require.NoError(t, err)
	assert.True(t, c.Lessons.On)
	assert.Equal(t, "opus", c.Lessons.RunModel())
	assert.InDelta(t, 8.0, c.Lessons.RunBudget(), 0.001)
	assert.InDelta(t, 50.0, c.Lessons.RunWeekBudget(), 0.001)
	h, m := c.Lessons.RunAt()
	assert.Equal(t, [2]int{6, 0}, [2]int{h, m})

	c, err = Load(write(t, "dir: "+dir+"\nlessons: off\nroles:\n  dispatcher:\n"))
	require.NoError(t, err)
	assert.False(t, c.Lessons.On)

	path := write(t, "dir: "+dir+"\nlessons:\n  repo: os\n  branch: trunk\n  at: \"07:30\"\n  model: sonnet\n  budget: 1.5\n"+
		"roles:\n  dispatcher:\n")
	c, err = Load(path)
	require.NoError(t, err)
	assert.True(t, c.Lessons.On, "a block is on")
	assert.Equal(t, filepath.Join(filepath.Dir(path), "os"), c.Lessons.Repo, "relative to the crew file, as agents is")
	assert.Equal(t, "trunk", c.Lessons.Branch)
	assert.Equal(t, "sonnet", c.Lessons.RunModel())
	h, m = c.Lessons.RunAt()
	assert.Equal(t, [2]int{7, 30}, [2]int{h, m})

	c, err = Load(write(t, "dir: "+dir+"\nlessons:\n  enabled: false\n  budget: 2\nroles:\n  dispatcher:\n"))
	require.NoError(t, err)
	assert.False(t, c.Lessons.On, "enabled: false keeps the block, off")

	// A role with no AGENT.md names where its lessons go.
	c, err = Load(write(t, "dir: "+dir+"\nlessons:\n  targets: {ops: docs/ops.md}\nroles:\n  dispatcher:\n  ops:\n"))
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"ops": "docs/ops.md"}, c.Lessons.Targets)

	c, err = Load(write(t, "dir: "+dir+"\nlessons: on\nroles:\n  dispatcher:\n"))
	require.NoError(t, err)
	assert.False(t, c.Lessons.AutoMerge(), "the draft MR unless the crew says auto")

	c, err = Load(write(t, "dir: "+dir+"\nlessons:\n  merge: auto\nroles:\n  dispatcher:\n"))
	require.NoError(t, err)
	assert.True(t, c.Lessons.On)
	assert.True(t, c.Lessons.AutoMerge())

	out, err := c.Lessons.MarshalYAML()
	require.NoError(t, err)
	assert.NotEqual(t, "on", out, "a block with merge is written as a block")

	for _, body := range []string{"lessons:\n  merge: yolo\n", "lessons: maybe\n", "lessons:\n  at: soon\n", "lessons:\n  budget: -1\n", "lessons:\n  week_budget: -5\n",
		"lessons:\n  targets: {dispatcher: ../x.md}\n", "lessons:\n  targets: {dispatcher: /etc/x.md}\n",
		"lessons:\n  targets: {dispatcher: docs/*.md}\n", "lessons:\n  targets: {dispatcher: run.sh}\n", "lessons:\n  targets: {ghost: x.md}\n"} {
		_, err := Load(write(t, "dir: "+dir+"\n"+body+"roles:\n  dispatcher:\n"))
		assert.ErrorContains(t, err, "lessons", body)
	}
}

func TestLessonsPruneKey(t *testing.T) {
	dir := t.TempDir()

	c, err := Load(write(t, "dir: "+dir+"\nlessons: on\nroles:\n  dispatcher:\n"))
	require.NoError(t, err)
	assert.False(t, c.Lessons.Prune.On, "off unless the lessons block turns it on")

	c, err = Load(write(t, "dir: "+dir+"\nlessons:\n  prune: on\nroles:\n  dispatcher:\n"))
	require.NoError(t, err)
	assert.True(t, c.Lessons.Prune.On)
	assert.Equal(t, time.Monday, c.Lessons.Prune.RunDay())
	assert.InDelta(t, 8.0, c.Lessons.Prune.RunBudget(), 0.001)
	assert.Equal(t, 60, c.Lessons.Prune.RunMax())
	assert.False(t, c.Lessons.Prune.Hand, "the hand-written rules are a second step, asked for")

	c, err = Load(write(t, "dir: "+dir+"\nlessons:\n  prune: {day: sunday, budget: 3, hand: true, max: 20}\nroles:\n  dispatcher:\n"))
	require.NoError(t, err)
	assert.True(t, c.Lessons.Prune.On, "a block is on")
	assert.Equal(t, time.Sunday, c.Lessons.Prune.RunDay())
	assert.True(t, c.Lessons.Prune.Hand)
	assert.Equal(t, 20, c.Lessons.Prune.RunMax())

	c, err = Load(write(t, "dir: "+dir+"\nlessons:\n  prune: {enabled: false, day: tue}\nroles:\n  dispatcher:\n"))
	require.NoError(t, err)
	assert.False(t, c.Lessons.Prune.On)

	out, err := yaml.Marshal(Lessons{On: true, Prune: Prune{On: true}})
	require.NoError(t, err)
	assert.Contains(t, string(out), "prune: \"on\"\n", "a lessons block that only turns pruning on")

	out, err = yaml.Marshal(Lessons{On: true})
	require.NoError(t, err)
	assert.Equal(t, "\"on\"\n", string(out))

	for _, body := range []string{"lessons:\n  prune: maybe\n", "lessons:\n  prune: {day: someday}\n",
		"lessons:\n  prune: {budget: -1}\n", "lessons:\n  prune: {max: -2}\n"} {
		_, err := Load(write(t, "dir: "+dir+"\n"+body+"roles:\n  dispatcher:\n"))
		assert.ErrorContains(t, err, "lessons", body)
	}
}

// The file a role's lessons land in: its own AGENT.md or AGENTS.md in the agents dir, else the crew file's target, else
// the repository's AGENTS.md, else its CLAUDE.md; the repository is lessons.repo, else the one the agents dir is in.
func TestLessonFile(t *testing.T) {
	repo := t.TempDir()
	real, err := filepath.EvalSymlinks(repo)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(repo, ".git"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(repo, "agents", "dev"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(repo, "agents", "qa"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(repo, "agents", "dev", "AGENT.md"), nil, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(repo, "agents", "qa", "AGENTS.md"), nil, 0o644))

	path := write(t, "dir: "+t.TempDir()+"\nagents: "+filepath.Join(repo, "agents")+"\nlessons:\n  targets: {ops: docs/ops.md, dev: docs/dev.md}\n"+
		"roles:\n  dispatcher:\n  dev:\n  qa:\n  ops:\n  seo:\n")
	c, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, real, c.LessonsRepo(), "the repository the agents dir is in")

	file, own := c.LessonFile("dev", real)
	assert.True(t, own, "its AGENT.md wins over a target")
	assert.Equal(t, filepath.Join(repo, "agents", "dev", "AGENT.md"), file)

	file, own = c.LessonFile("qa#2", real)
	assert.True(t, own, "AGENTS.md too, and a copy follows its role")
	assert.Equal(t, filepath.Join(repo, "agents", "qa", "AGENTS.md"), file)

	file, own = c.LessonFile("ops", real)
	assert.False(t, own)
	assert.Equal(t, "docs/ops.md", file)

	file, _ = c.LessonFile("seo", real)
	assert.Equal(t, "CLAUDE.md", file)

	require.NoError(t, os.WriteFile(filepath.Join(repo, "AGENTS.md"), nil, 0o644))
	file, _ = c.LessonFile("seo", real)
	assert.Equal(t, "AGENTS.md", file)

	c.Lessons.Repo = "/elsewhere"
	assert.Equal(t, "/elsewhere", c.LessonsRepo(), "lessons.repo names it")
}

// The file a lesson for every seat lands in: the repository's AGENTS.md when it has one, else its CLAUDE.md, whatever a
// role's own file or lessons.targets entry is.
func TestSharedLessonFile(t *testing.T) {
	repo := t.TempDir()
	assert.Equal(t, "CLAUDE.md", SharedLessonFile(repo))
	assert.Equal(t, "CLAUDE.md", SharedLessonFile(""), "no repository: the default name")

	require.NoError(t, os.WriteFile(filepath.Join(repo, "AGENTS.md"), nil, 0o644))
	assert.Equal(t, "AGENTS.md", SharedLessonFile(repo))
}
