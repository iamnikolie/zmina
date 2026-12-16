package crew

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A role's builtin: that names no text zmina ships fails the crew check, naming the value and the known ones.
func TestUnknownBuiltinFailsTheCheck(t *testing.T) {
	_, err := Load(write(t, "dir: "+t.TempDir()+"\nroles:\n  dispatcher:\n  plans:\n    builtin: archivist\n"))
	require.ErrorContains(t, err, `role plans: builtin "archivist": zmina ships no such role text; known: planner, dev, reviewer`)
}

// A role with builtin: planner and a planner: block reads the values; a relative specs is in the crew file's
// directory; the role's own boot comes after the planner's start line.
func TestPlannerBlockReadsItsValues(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "") // no warning of a namespace this session runs in

	dir := t.TempDir()
	path := write(t, "dir: "+dir+"\nplanner:\n  slice: half a day, one screen\n  specs: plans/specs\n  answer_by: \"17:30\"\n"+
		"roles:\n  dispatcher:\n  planner:\n    builtin: planner\n    boot: read the plan, then wait\n")

	c, err := Load(path)
	require.NoError(t, err)
	assert.Empty(t, c.Warnings)
	assert.Equal(t, BuiltinPlanner, c.Roles["planner"].Builtin)
	assert.Equal(t, c.plannerBoot()+"; then, this crew's own instructions, which win where they differ: read the plan, then wait",
		c.Roles["planner"].Boot, "a boot of its own follows the shipped text")
	assert.Empty(t, c.Roles["dispatcher"].Builtin)
	assert.Equal(t, "half a day, one screen", c.PlannerSlice())
	assert.Equal(t, filepath.Join(filepath.Dir(path), "plans", "specs"), c.PlannerSpecs())
	assert.Equal(t, "17:30", c.PlannerAnswerBy())

	c, err = Load(write(t, "dir: "+dir+"\nplanner:\n  specs: /srv/specs\nroles:\n  dispatcher:\n"))
	require.NoError(t, err)
	assert.Equal(t, "/srv/specs", c.PlannerSpecs(), "an absolute specs stays")
}

// Values the crew file leaves out are the defaults: with no planner: block, and with a block that names only some.
func TestPlannerDefaults(t *testing.T) {
	dir := t.TempDir()

	for _, block := range []string{"", "planner: {}\n", "planner:\n  slice: \" \"\n"} {
		path := write(t, "dir: "+dir+"\n"+block+"roles:\n  dispatcher:\n  planner:\n    builtin: planner\n")

		c, err := Load(path)
		require.NoError(t, err, block)
		assert.Equal(t, "about an hour of one seat's work, one behaviour, useful merged alone", c.PlannerSlice(), block)
		assert.Equal(t, filepath.Join(filepath.Dir(path), "specs"), c.PlannerSpecs(), block)
		assert.Equal(t, "18:00", c.PlannerAnswerBy(), block)
	}
}

// An answer_by that is no HH:MM fails the crew check, naming the field.
func TestPlannerAnswerByMustBeATimeOfDay(t *testing.T) {
	for _, bad := range []string{"6pm", "25:00", "18", "evening"} {
		_, err := Load(write(t, "dir: "+t.TempDir()+"\nplanner:\n  answer_by: "+bad+"\nroles:\n  dispatcher:\n"))
		require.ErrorContains(t, err, `planner.answer_by "`+bad+`": a local time HH:MM, such as 18:00`, bad)
	}
}

// A crew file without builtin: and planner: reads as before, and a seat edit that changes nothing writes it back byte
// for byte.
func TestCrewWithoutPlannerReadsAndWritesAsBefore(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "") // no warning of a namespace this session runs in

	body := "dir: " + t.TempDir() + "\nroles:\n  dispatcher:\n    about: routes\n  dev:\n    boot: read AGENTS.md\n    model: opus\n"
	path := write(t, body)

	c, err := Load(path)
	require.NoError(t, err)
	assert.Empty(t, c.Warnings)
	assert.Nil(t, c.Planner)

	for _, name := range c.Names() {
		assert.Empty(t, c.Roles[name].Builtin, name)
	}

	assert.Equal(t, "read AGENTS.md", c.Roles["dev"].Boot)

	e, err := Open(path)
	require.NoError(t, err)
	require.NoError(t, e.Set("dev", map[string]string{"model": "opus"}))
	require.NoError(t, e.Save())

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, body, string(raw))
}

// zmina seat set takes builtin like any other seat key, and refuses a value that names no shipped text.
func TestSeatSetBuiltin(t *testing.T) {
	path := write(t, "dir: "+t.TempDir()+"\nroles:\n  dispatcher:\n  plans:\n    about: plans\n")

	e, err := Open(path)
	require.NoError(t, err)
	require.NoError(t, e.Set("plans", map[string]string{"builtin": "planner"}))
	require.NoError(t, e.Save())

	c, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, BuiltinPlanner, c.Roles["plans"].Builtin)

	e, err = Open(path)
	require.NoError(t, err)
	require.NoError(t, e.Set("plans", map[string]string{"builtin": "archivist"}))
	require.ErrorContains(t, e.Save(), `builtin "archivist"`)

	c, err = Load(path)
	require.NoError(t, err)
	assert.Equal(t, BuiltinPlanner, c.Roles["plans"].Builtin, "the refused edit left the file as it was")
}

// A role with builtin: planner and no boot: of its own starts on a line that runs zmina skill planner and states the
// crew's slice (on one line), the absolute specs directory and answer_by; with no planner: block, the defaults.
func TestPlannerBootLine(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "") // no warning of a namespace this session runs in

	dir := t.TempDir()
	path := write(t, "dir: "+dir+"\nplanner:\n  slice: |\n    half a day,\n    one screen\n  specs: plans/specs\n"+
		"  answer_by: \"17:30\"\nroles:\n  dispatcher:\n  plans:\n    builtin: planner\n")

	c, err := Load(path)
	require.NoError(t, err)
	assert.Empty(t, c.Warnings)
	assert.Equal(t, "run zmina skill planner and work by the text it prints; this crew's values: slice: half a day, "+
		"one screen; specs: "+filepath.Join(filepath.Dir(path), "plans", "specs")+"; answer_by: 17:30",
		c.Roles["plans"].Boot)
	assert.True(t, filepath.IsAbs(c.PlannerSpecs()))

	path = write(t, "dir: "+dir+"\nroles:\n  dispatcher:\n  plans:\n    builtin: planner\n")
	c, err = Load(path)
	require.NoError(t, err)
	assert.Equal(t, "run zmina skill planner and work by the text it prints; this crew's values: slice: about an "+
		"hour of one seat's work, one behaviour, useful merged alone; specs: "+filepath.Join(filepath.Dir(path), "specs")+
		"; answer_by: 18:00", c.Roles["plans"].Boot)
	assert.Empty(t, c.Roles["dispatcher"].Boot, "a role without builtin: gets no planner line")
}

// A planner role with a boot: of its own, or with an AGENT.md in the agents directory, runs the planner's text first
// and its own after it; a role without builtin: keeps its AGENT.md boot alone.
func TestPlannerBootKeepsABootOfItsOwn(t *testing.T) {
	dir := t.TempDir()
	agents := t.TempDir()

	for _, name := range []string{"plans", "drafts", "dev"} {
		require.NoError(t, os.MkdirAll(filepath.Join(agents, name), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(agents, name, "AGENT.md"), []byte("x"), 0o600))
	}

	c, err := Load(write(t, "dir: "+dir+"\nagents: "+agents+"\nplanner:\n  slice: small\nroles:\n  dispatcher:\n"+
		"  plans:\n    builtin: planner\n    boot: read the plan, then wait\n  drafts:\n    builtin: planner\n  dev:\n"))
	require.NoError(t, err)

	const then = "; then, this crew's own instructions, which win where they differ: "

	assert.Equal(t, c.plannerBoot()+then+"read the plan, then wait", c.Roles["plans"].Boot)
	assert.Equal(t, c.plannerBoot()+then+"read "+filepath.Join(agents, "drafts", "AGENT.md")+" and boot", c.Roles["drafts"].Boot)
	assert.Equal(t, "read "+filepath.Join(agents, "dev", "AGENT.md")+" and boot", c.Roles["dev"].Boot)
}

// A planner: block that no role uses (no builtin: planner) loads, with a warning that says so; doctor shows the
// crew's warnings.
func TestPlannerBlockWithoutAPlannerRoleWarns(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "") // no warning of a namespace this session runs in

	c, err := Load(write(t, "dir: "+t.TempDir()+"\nplanner:\n  slice: small\nroles:\n  dispatcher:\n  plans:\n"))
	require.NoError(t, err)
	assert.Equal(t, []string{"planner: is set but no role has builtin: planner, so nothing uses it"}, c.Warnings)
	assert.Empty(t, c.Roles["plans"].Boot)
}

// answer_by takes a one-digit hour as well (8:05); it is kept as written.
func TestPlannerAnswerByTakesAOneDigitHour(t *testing.T) {
	c, err := Load(write(t, "dir: "+t.TempDir()+"\nplanner:\n  answer_by: \"8:05\"\nroles:\n  dispatcher:\n"+
		"  plans:\n    builtin: planner\n"))
	require.NoError(t, err)
	assert.Equal(t, "8:05", c.PlannerAnswerBy())
	assert.Contains(t, c.Roles["plans"].Boot, "; answer_by: 8:05")
}

// The three ways a role runs a text: built-in alone (builtin: and no text of its own), mixed (builtin: and its own
// boot: or AGENT.md, which come after the built-in start line), and its own alone (no builtin:).
func TestBuiltinRoleModes(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	dir := t.TempDir()
	agents := filepath.Join(dir, "agents")
	require.NoError(t, os.MkdirAll(filepath.Join(agents, "checker"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(agents, "checker", "AGENT.md"), []byte("# checker\n"), 0o644))

	c, err := Load(write(t, "dir: "+dir+"\nagents: "+agents+"\nroles:\n  dispatcher:\n"+
		"  builder:\n    builtin: dev\n"+
		"  mixed:\n    builtin: dev\n    boot: checks run through make check\n"+
		"  checker:\n    builtin: reviewer\n"+
		"  own:\n    boot: read AGENTS.md\n"))
	require.NoError(t, err)

	const then = "; then, this crew's own instructions, which win where they differ: "

	assert.Equal(t, "run zmina skill dev and work by the rules it prints", c.Roles["builder"].Boot)
	assert.Equal(t, "run zmina skill dev and work by the rules it prints"+then+"checks run through make check",
		c.Roles["mixed"].Boot)
	assert.Equal(t, "run zmina skill reviewer and work by the rules it prints"+then+"read agents/checker/AGENT.md and boot",
		c.Roles["checker"].Boot, "a role's AGENT.md is its own text")
	assert.Equal(t, "read AGENTS.md", c.Roles["own"].Boot)
}
