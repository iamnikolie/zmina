package crew

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/donecheck"
)

func write(t *testing.T, body string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "crew.yaml")
	require.NoError(t, os.WriteFile(p, []byte(body), 0o600))

	return p
}

func TestLoadDefaults(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "agents/designer"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "agents/designer/AGENT.md"), []byte("x"), 0o600))

	crewFile := filepath.Join(root, "crew.yaml")
	require.NoError(t, os.WriteFile(crewFile, []byte("dir: "+root+"\nroles:\n  dispatcher:\n    keep: manual\n  designer:\n  dev:\n    session: zm-dev-x\n"), 0o600))

	c, err := Load(crewFile)
	require.NoError(t, err)

	assert.Equal(t, []string{"dispatcher", "designer", "dev"}, c.Names())
	assert.Equal(t, KeepAlways, c.Roles["dispatcher"].Keep, "the dispatcher is always kept up")
	assert.Equal(t, KeepManual, c.Roles["designer"].Keep)
	assert.Equal(t, "zm-designer", c.Roles["designer"].Session)
	assert.Equal(t, "read agents/designer/AGENT.md and boot", c.Roles["designer"].Boot, "agents/ sits next to the crew file")
	assert.Equal(t, ExpandHome("~/.claude"), c.Namespace)
	assert.Empty(t, c.Roles["dev"].Boot, "no AGENT.md, no boot")
	assert.Equal(t, root, c.Roles["dev"].Dir)
	assert.Equal(t, 90, c.StuckMinutes)

	t.Setenv("CLAUDE_CONFIG_DIR", "/tmp/ns-of-caller")

	c, err = Load(crewFile)
	require.NoError(t, err)
	assert.Equal(t, ExpandHome("~/.claude"), c.Namespace, "one default for every caller")
	require.Len(t, c.Warnings, 1)
	assert.Contains(t, c.Warnings[0], "while this session runs in /tmp/ns-of-caller")
}

func TestUnknownKeysAreWarnings(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	dir := t.TempDir()

	c, err := Load(write(t, "dir: "+dir+"\nnamespce: /x\nroles:\n  dispatcher:\n  dev:\n    scheduel: \"0 1 * * *\"\n"))
	require.NoError(t, err)
	require.Len(t, c.Warnings, 2)
	assert.Contains(t, c.Warnings[0], `line 2: unknown key "namespce", ignored`)
	assert.Contains(t, c.Warnings[1], `line 6: unknown key "scheduel", ignored`)

	_, err = Load(write(t, "dir: "+dir+"\nroles:\n  dispatcher:\n    keep: [x]\n"))
	assert.Error(t, err, "a wrong type is still an error")
}

// A top-level key named x-<something> is the owner's own: never read, never warned of.
func TestOwnKeysAreNoWarnings(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	dir := t.TempDir()
	body := "dir: " + dir + "\n" +
		"x-people:\n  alex:\n    about: the owner\n    zones: [one, two]\n" +
		"x-notes: moved the crew here in spring\n" +
		"roles:\n  dispatcher:\n  dev:\n    about: code\n"

	c, err := Load(write(t, body))
	require.NoError(t, err)
	assert.Empty(t, c.Warnings, "x- keys are accepted silently")
	assert.Equal(t, []string{"dispatcher", "dev"}, c.Names(), "the roles still load")
	assert.Equal(t, "code", c.Roles["dev"].About)

	// A typo beside them is the one warning, and it says how to name a key of one's own.
	c, err = Load(write(t, body+"namespce: /x\n"))
	require.NoError(t, err)
	require.Len(t, c.Warnings, 1)
	assert.Contains(t, c.Warnings[0], `unknown key "namespce", ignored`)
	assert.Contains(t, c.Warnings[0], "(a key of your own is named x-<name>)")
	assert.NotContains(t, c.Warnings[0], "x-people")

	// The hint is for top-level keys only: a typo inside a role gets none.
	c, err = Load(write(t, "dir: "+dir+"\nroles:\n  dispatcher:\n    scheduel: x\n"))
	require.NoError(t, err)
	require.Len(t, c.Warnings, 1)
	assert.Contains(t, c.Warnings[0], `unknown key "scheduel", ignored`)
	assert.NotContains(t, c.Warnings[0], "x-<name>")
}

func TestOwnKeysOnlyOnTopLevelAndOnlyWhenWhole(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	dir := t.TempDir()

	// x- inside a role is not covered: roles have a fixed set of keys.
	c, err := Load(write(t, "dir: "+dir+"\nroles:\n  dispatcher:\n    x-pin: 1\n"))
	require.NoError(t, err)
	require.Len(t, c.Warnings, 1)
	assert.Contains(t, c.Warnings[0], `unknown key "x-pin", ignored`)
	assert.NotContains(t, c.Warnings[0], "x-<name>", "no hint inside a role")

	// A bare x- and an upper-case X- are not the owner's convention.
	c, err = Load(write(t, "dir: "+dir+"\nx-: 1\nX-foo: 2\nroles:\n  dispatcher:\n"))
	require.NoError(t, err)
	require.Len(t, c.Warnings, 2)
	assert.Contains(t, c.Warnings[0], `unknown key "x-", ignored`)
	assert.Contains(t, c.Warnings[1], `unknown key "X-foo", ignored`)

	// A key of the same name twice is still a YAML error.
	_, err = Load(write(t, "dir: "+dir+"\nx-a: 1\nx-a: 2\nroles:\n  dispatcher:\n"))
	assert.Error(t, err)
}

// zmina seat edits the file as a tree: the owner's own keys are kept, and so is an anchor under one.
func TestOwnKeysSurviveASeatEdit(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	dir := t.TempDir()
	path := write(t, "dir: "+dir+"\n"+
		"x-people:  # who is who\n  alex:\n    about: the owner\n"+
		"x-notes: kept as text\n"+
		"roles:\n  dispatcher:\n")

	e, err := Open(path)
	require.NoError(t, err)
	require.NoError(t, e.Add("dev", map[string]string{"about": "code"}))
	require.NoError(t, e.Save())

	raw, err := os.ReadFile(path)
	require.NoError(t, err)

	body := string(raw)
	assert.Contains(t, body, "x-people: # who is who\n  alex:\n    about: the owner")
	assert.Contains(t, body, "x-notes: kept as text")

	c, err := Load(path)
	require.NoError(t, err)
	assert.Empty(t, c.Warnings)
	assert.Equal(t, []string{"dispatcher", "dev"}, c.Names())

	// Set round-trips it as well.
	e, err = Open(path)
	require.NoError(t, err)
	require.NoError(t, e.Set("dev", map[string]string{"model": "opus"}))
	require.NoError(t, e.Save())

	raw, err = os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "x-notes: kept as text")
}

// An anchor kept under an x- key is merged into a role with <<, and the merge survives a seat edit.
func TestOwnKeyHoldsAnAnchorForARole(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	dir := t.TempDir()
	path := write(t, "dir: "+dir+"\n"+
		"x-defaults: &defaults\n  model: opus\n  keep: manual\n"+
		"roles:\n  dispatcher:\n  dev:\n    <<: *defaults\n    about: code\n")

	c, err := Load(path)
	require.NoError(t, err)
	assert.Empty(t, c.Warnings)
	assert.Equal(t, "opus", c.Roles["dev"].Model)
	assert.Equal(t, KeepManual, c.Roles["dev"].Keep)
	assert.Equal(t, "code", c.Roles["dev"].About)

	e, err := Open(path)
	require.NoError(t, err)
	require.NoError(t, e.Add("scribe", map[string]string{"about": "notes"}))
	require.NoError(t, e.Save())

	c, err = Load(path)
	require.NoError(t, err)
	assert.Empty(t, c.Warnings)
	assert.Equal(t, "opus", c.Roles["dev"].Model, "the merge is still there after a save")
	assert.Equal(t, "notes", c.Roles["scribe"].About)
}

func TestRelativePathsFollowTheCrewFileAndRoleDirFollowsCrewDir(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "work", "api"), 0o700))

	crewFile := filepath.Join(root, "crew.yaml")
	require.NoError(t, os.WriteFile(crewFile, []byte("dir: work\nroles:\n  dispatcher:\n  dev:\n    dir: api\n"),
		0o600))

	t.Chdir(t.TempDir())

	c, err := Load(crewFile)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(root, "work"), c.Dir)
	assert.Equal(t, filepath.Join(root, "work", "api"), c.Roles["dev"].Dir)
	assert.Equal(t, filepath.Join(root, "agents"), c.Agents)
	assert.True(t, filepath.IsAbs(c.Path))
}

func TestCrewOfItsOwnDirectoryIsNamed(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	dir := filepath.Join(home, ".zmina", "example")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "crew.yaml"), []byte("dir: "+home+"\nroles:\n  dispatcher:\n"),
		0o600))

	c, err := Load(filepath.Join(dir, "crew.yaml"))
	require.NoError(t, err)
	assert.Equal(t, "example", c.Name, "never the default crew's tmux server and ticker")
	assert.Equal(t, "zmina-example", c.Socket())
	assert.Equal(t, "example-dispatcher", c.Roles["dispatcher"].Session)

	require.NoError(t, os.WriteFile(filepath.Join(home, ".zmina", "crew.yaml"), []byte("dir: "+home+"\nroles:\n  dispatcher:\n"),
		0o600))

	c, err = Load(filepath.Join(home, ".zmina", "crew.yaml"))
	require.NoError(t, err)
	assert.Empty(t, c.Name, "the default crew keeps no name")
	assert.Equal(t, "zm-dispatcher", c.Roles["dispatcher"].Session)
}

func TestLoadRefuses(t *testing.T) {
	dir := t.TempDir()

	cases := map[string]string{
		"no dispatcher":  "dir: " + dir + "\nroles:\n  designer:\n",
		"flag boot":      "dir: " + dir + "\nroles:\n  dispatcher:\n    boot: --dangerously\n",
		"shared session": "dir: " + dir + "\nroles:\n  dispatcher:\n  a:\n    session: zm-dispatcher\n",
		"bad keep":       "dir: " + dir + "\nroles:\n  dispatcher:\n  a:\n    keep: sometimes\n",
		"bad name":       "dir: " + dir + "\nroles:\n  dispatcher:\n  Designer:\n",
		"bad timezone":   "dir: " + dir + "\ntimezone: Mars/Base\nroles:\n  dispatcher:\n",
		"bad day_start":  "dir: " + dir + "\nday_start: 9am\nroles:\n  dispatcher:\n",
	}

	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Load(write(t, body))
			assert.Error(t, err)
		})
	}
}

func TestReminderClock(t *testing.T) {
	dir := t.TempDir()

	c, err := Load(write(t, "dir: "+dir+"\ntimezone: Europe/Warsaw\nday_start: \"10:00\"\n"+
		"notify: [push, send]\nroles:\n  dispatcher:\n"))
	require.NoError(t, err)
	assert.Equal(t, "Europe/Warsaw", c.Location().String())
	assert.Equal(t, "10:00", c.DayStart)
	assert.Equal(t, []string{"push", "send"}, c.Notify.Line())

	c, err = Load(write(t, "dir: "+dir+"\nroles:\n  dispatcher:\n"))
	require.NoError(t, err)
	assert.Equal(t, time.Local, c.Location())
	assert.True(t, c.Notify.Empty())
}

func TestMissingDirStopsOnlyThatRole(t *testing.T) {
	dir := t.TempDir()
	path := write(t, "dir: "+dir+"\nroles:\n  dispatcher:\n  stale:\n    dir: "+dir+"/gone\n")

	c, err := Load(path)
	require.NoError(t, err, "one stale seat does not stop the crew")
	assert.NoError(t, c.Roles["dispatcher"].DirErr())
	assert.Error(t, c.Roles["stale"].DirErr())

	_, err = LoadStrict(path)
	assert.Error(t, err)

	e, err := Open(path)
	require.NoError(t, err)
	require.NoError(t, e.Remove("stale"))
	require.NoError(t, e.Save(), "removing the stale seat is allowed")
}

func TestStarterLoads(t *testing.T) {
	agents := t.TempDir()
	for _, r := range []string{"designer", "harvester", "dispatcher"} {
		require.NoError(t, os.MkdirAll(filepath.Join(agents, r), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(agents, r, "AGENT.md"), []byte("x"), 0o600))
	}

	body := strings.Replace(Starter(agents), "dir: "+defaultDir, "dir: "+t.TempDir(), 1)

	c, err := Load(write(t, body))
	require.NoError(t, err)
	assert.Equal(t, []string{"dispatcher", "designer", "harvester"}, c.Names())
}

func TestNamedCrew(t *testing.T) {
	dir := t.TempDir()

	c, err := Load(write(t, "dir: "+dir+"\nroles:\n  dispatcher:\n"))
	require.NoError(t, err)
	assert.Equal(t, "zmina", c.Socket())
	assert.Equal(t, "io.iamnikolie.zmina", c.LaunchdLabel())

	c, err = Load(write(t, "name: ops\nprefix: ops-\ndir: "+dir+"\nroles:\n  dispatcher:\n"))
	require.NoError(t, err)
	assert.Equal(t, "zmina-ops", c.Socket(), "a second crew runs its own tmux server")
	assert.Equal(t, "io.iamnikolie.zmina.ops", c.LaunchdLabel(), "and its own ticker")
	assert.Equal(t, "ops-dispatcher", c.Roles["dispatcher"].Session)

	_, err = Load(write(t, "name: Ops X\ndir: "+dir+"\nroles:\n  dispatcher:\n"))
	assert.Error(t, err)
}

func TestConfigPath(t *testing.T) {
	assert.Equal(t, ExpandHome("~/.zmina/ops/crew.yaml"), ConfigPath("ops"))
	assert.Equal(t, ExpandHome("~/.zmina/ops/crew.yaml"), ConfigPath("../ops"), "a config is a subdirectory, never a path")
	assert.Equal(t, ExpandHome("~/.zmina/default/crew.yaml"), ConfigPath("default"), "a config named default is its subdirectory too")
}

func TestSeatEditKeepsComments(t *testing.T) {
	dir := t.TempDir()
	path := write(t, "# the crew\ndir: "+dir+"\nroles:\n  dispatcher:   # never sleeps\n    about: routes\n  designer:\n    keep: manual   # manual | always\n")

	e, err := Open(path)
	require.NoError(t, err)
	require.NoError(t, e.Add("dev", map[string]string{"about": "code", "model": "opus", "args": "--chrome,--verbose",
		"expires": "2026-11-01"}))
	require.NoError(t, e.Set("designer", map[string]string{"keep": "always", "model": "sonnet"}))
	require.NoError(t, e.Save())

	raw, _ := os.ReadFile(path)
	body := string(raw)
	assert.Contains(t, body, "# the crew")
	assert.Contains(t, body, "# never sleeps")
	assert.Contains(t, body, "keep: always # manual | always", "the comment on a changed value stays")
	assert.Contains(t, body, "args: [--chrome, --verbose]")

	_, err = os.Stat(path + ".bak")
	assert.Error(t, err, "the previous version goes to the history, not to a single .bak")

	c, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, "sonnet", c.Roles["designer"].Model)
	assert.Equal(t, []string{"--chrome", "--verbose"}, c.Roles["dev"].Args)
	assert.False(t, c.Roles["dev"].ExpiresAt().IsZero())

	e, err = Open(path)
	require.NoError(t, err)
	require.NoError(t, e.Set("dev", map[string]string{"model": ""}))
	require.NoError(t, e.Remove("designer"))
	require.NoError(t, e.Save())

	c, err = Load(path)
	require.NoError(t, err)
	assert.Empty(t, c.Roles["dev"].Model)
	assert.NotContains(t, c.Roles, "designer")
}

func TestSeatEditRefusesBrokenCrew(t *testing.T) {
	dir := t.TempDir()
	path := write(t, "dir: "+dir+"\nroles:\n  dispatcher:\n")
	before, _ := os.ReadFile(path)

	e, err := Open(path)
	require.NoError(t, err)
	require.NoError(t, e.Add("bad", map[string]string{"keep": "sometimes"}))
	assert.Error(t, e.Save())

	after, _ := os.ReadFile(path)
	assert.Equal(t, string(before), string(after), "a crew that would not load is not written")

	require.Error(t, e.Add("dispatcher", nil), "an existing role is not added twice")
	assert.Error(t, e.Set("ghost", map[string]string{"about": "x"}))
	assert.Error(t, e.Set("dispatcher", map[string]string{"colour": "red"}))
}

func TestScheduleAndExpiresChecked(t *testing.T) {
	dir := t.TempDir()

	for name, body := range map[string]string{
		"bad cron":           "  a:\n    schedule: \"61 * * * *\"\n    prompt: x\n",
		"schedule no prompt": "  a:\n    schedule: \"0 22 * * *\"\n",
		"prompt no schedule": "  a:\n    prompt: x\n",
		"slash prompt":       "  a:\n    schedule: \"0 22 * * *\"\n    prompt: /exit\n",
		"bad expires":        "  a:\n    expires: soon\n",
		"bad resume":         "  a:\n    resume: sometimes\n",
		"bad context_max":    "  a:\n    context_max: lots\n",
		"tiny context_max":   "  a:\n    context_max: 20k\n",
		"bad context_action": "  a:\n    context_max: 150k\n    context_action: restart\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Load(write(t, "dir: "+dir+"\nroles:\n  dispatcher:\n"+body))
			assert.Error(t, err)
		})
	}

	c, err := Load(write(t, "dir: "+dir+"\nroles:\n  dispatcher:\n  a:\n    schedule: \"0 22 * * *\"\n    prompt: harvest\n    expires: 2026-11-01 18:00\n"))
	require.NoError(t, err)
	assert.NotNil(t, c.Roles["a"].Scheduled())
	assert.Equal(t, 18, c.Roles["a"].ExpiresAt().Hour())
	assert.Equal(t, "a#2", c.Roles["a"].Instance(2).Name)
	assert.Nil(t, c.Roles["a"].Instance(2).Scheduled(), "an instance is never scheduled")
}

func TestContextMax(t *testing.T) {
	for in, want := range map[string]int{"": 0, "150k": 150_000, "1.5m": 1_500_000, "200000": 200_000, "120_000": 120_000, "80K": 80_000, "50k": 50_000} {
		n, err := ParseTokens(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, n, in)
	}

	c, err := Load(write(t, "dir: "+t.TempDir()+"\nroles:\n  dispatcher:\n    context_max: 150k\n  dev:\n    context_max: 1m\n    context_action: clear\n"))
	require.NoError(t, err)
	assert.Equal(t, 150_000, c.Roles["dispatcher"].ContextLimit())
	assert.Equal(t, ContextCompact, c.Roles["dispatcher"].ContextDo())
	assert.Equal(t, ContextClear, c.Roles["dev"].ContextDo())
	assert.Equal(t, 1_000_000, c.Roles["dev"].Instance(2).ContextLimit(), "a copy keeps its role's limit")

	c, err = Load(write(t, "dir: "+t.TempDir()+"\ncontext_max: 400k\ncontext_action: clear\nroles:\n  dispatcher:\n"+
		"    context_max: 150k\n    context_action: compact\n  dev:\n  scribe:\n    context_max: off\n"))
	require.NoError(t, err)
	assert.Equal(t, 150_000, c.Roles["dispatcher"].ContextLimit(), "a role's own value wins")
	assert.Equal(t, ContextCompact, c.Roles["dispatcher"].ContextDo())
	assert.Equal(t, 400_000, c.Roles["dev"].ContextLimit(), "the crew's value")
	assert.Equal(t, ContextClear, c.Roles["dev"].ContextDo())
	assert.Zero(t, c.Roles["scribe"].ContextLimit(), "off")

	for _, body := range []string{"context_max: off\n", "context_max: 5k\n", "context_action: restart\n",
		"context_max: nan\n", "context_max: inf\n"} {
		_, err := Load(write(t, "dir: "+t.TempDir()+"\n"+body+"roles:\n  dispatcher:\n"))
		assert.Error(t, err, body)
	}
}

func TestExampleCrewLoads(t *testing.T) {
	raw, err := os.ReadFile("../../examples/crew.yaml")
	require.NoError(t, err)

	work := t.TempDir()
	body := strings.Replace(string(raw), "dir: ~/work ", "dir: "+work+" ", 1)
	require.NotEqual(t, string(raw), body, "the example's dir line changed; update this test")

	c, err := LoadStrict(write(t, body))
	require.NoError(t, err)
	assert.Equal(t, []string{"dispatcher", "designer", "dev", "reviewer", "scribe"}, c.Names())
	assert.Equal(t, "ex-dev", c.Roles["dev"].Session)
	assert.NotNil(t, c.Roles["scribe"].Scheduled())

	for _, r := range c.Names() {
		_, err := os.Stat(filepath.Join("../../examples/agents", r, "AGENT.md"))
		assert.NoError(t, err, "every example role has a boot document")
	}
}

func TestWatchValidation(t *testing.T) {
	base := "namespace: /ns\nroles:\n  dispatcher:\n    boot: b\nwatch:\n"

	for name, body := range map[string]string{
		"unknown kind":       "  x:\n    kind: rss\n    every: 5m\n",
		"no kind":            "  x:\n    every: 5m\n",
		"bad duration":       "  x:\n    kind: exec\n    every: 5 minutes\n    run: [a]\n",
		"too often":          "  x:\n    kind: exec\n    every: 30s\n    run: [a]\n",
		"exec needs run":     "  x:\n    kind: exec\n    every: 5m\n",
		"gl needs a profile": "  x:\n    kind: gitlab-mr\n    every: 5m\n",
		"bad voices":         "  x:\n    kind: gitlab-mr\n    every: 5m\n    gl_config: w\n    voices: all\n",
		"duplicate name":     "  x:\n    kind: exec\n    every: 5m\n    run: [a]\n  x:\n    kind: exec\n    every: 5m\n    run: [b]\n",
		"bad name":           "  X_1:\n    kind: exec\n    every: 5m\n    run: [a]\n",
		"bad renotify":       "  x:\n    kind: exec\n    every: 5m\n    run: [a]\n    renotify: soon\n",
		"renotify < every":   "  x:\n    kind: exec\n    every: 1h\n    run: [a]\n    renotify: 30m\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Load(write(t, base+body))
			require.Error(t, err)
		})
	}

	c, err := Load(write(t, base+"  mrs:\n    kind: gitlab-mr\n    every: 10m\n    quiet: 10m\n    forget_after: 14d\n    gl_config: work\n  ci:\n    kind: exec\n    every: 1m\n    run: my-detector --json | tail -5\n"))
	require.NoError(t, err)

	mrs := c.Watches["mrs"]
	assert.Equal(t, "me", mrs.Author)
	assert.Equal(t, VoicesReviewers, mrs.Voices)
	assert.Equal(t, "/agent", mrs.CommandPrefix())
	assert.True(t, mrs.NotesConflicts())
	assert.True(t, mrs.Baselines())
	assert.Equal(t, 14*24*time.Hour, mrs.ForgetAfterD())
	assert.Equal(t, 2*time.Minute, mrs.TimeoutD())
	assert.Equal(t, 30*time.Minute, mrs.RenotifyD(), "a noted key is said again after 30m by default")
	assert.Equal(t, []string{"/bin/sh", "-c", "my-detector --json | tail -5"}, c.Watches["ci"].Run.Line())

	c, err = Load(write(t, base+"  a:\n    kind: exec\n    every: 5m\n    run: [a]\n    renotify: off\n"+
		"  b:\n    kind: exec\n    every: 5m\n    run: [b]\n    renotify: 1d\n"))
	require.NoError(t, err)
	assert.Zero(t, c.Watches["a"].RenotifyD())
	assert.Equal(t, 24*time.Hour, c.Watches["b"].RenotifyD())

	c, err = Load(write(t, base+"  slow:\n    kind: exec\n    every: 1h\n    run: [a]\n"))
	require.NoError(t, err)
	assert.Equal(t, time.Hour, c.Watches["slow"].RenotifyD(), "the default is every when every is longer than 30m")
}

func TestDropTools(t *testing.T) {
	dir := t.TempDir()
	path := write(t, "dir: "+dir+"\ndrop_tools: [Artifact, Workflow]\nroles:\n  dispatcher:\n    drop_tools: [Agent, Artifact]\n"+
		"  designer:\n    keep_tools: [Artifact]\n  dev:\n")

	c, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, []string{"Artifact", "Workflow", "Agent"}, c.ToolsOff(c.Roles["dispatcher"]), "each once")
	assert.Equal(t, []string{"Workflow"}, c.ToolsOff(c.Roles["designer"]))
	assert.Equal(t, []string{"Artifact", "Workflow"}, c.ToolsOff(c.Roles["dev"]))
	assert.Equal(t, []string{"Workflow"}, c.ToolsOff(c.Roles["designer"].Instance(2)), "a copy keeps its role's tools")

	e, err := Open(path)
	require.NoError(t, err)
	require.NoError(t, e.Set("dev", map[string]string{"drop_tools": "Agent,mcp__claude-in-chrome"}))
	require.NoError(t, e.Save())

	c, err = Load(path)
	require.NoError(t, err)
	assert.Equal(t, []string{"Artifact", "Workflow", "Agent", "mcp__claude-in-chrome"}, c.ToolsOff(c.Roles["dev"]))

	for name, body := range map[string]string{
		"tool search":   "drop_tools: [ToolSearch]\nroles:\n  dispatcher:\n",
		"comma in name": "drop_tools: [\"Agent,Workflow\"]\nroles:\n  dispatcher:\n",
		"empty name":    "roles:\n  dispatcher:\n    keep_tools: [\"\"]\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Load(write(t, "dir: "+dir+"\n"+body))
			assert.Error(t, err)
		})
	}

	c, err = Load(write(t, "dir: "+dir+"\ndrop_tools: [Artifact]\nroles:\n  dispatcher:\n    args: [--disallowedTools=Agent]\n"))
	require.NoError(t, err, "a crew file from before drop_tools still loads")
	assert.Nil(t, c.ToolsOff(c.Roles["dispatcher"]), "its own flag stands alone")
	assert.Contains(t, strings.Join(c.Warnings, "\n"), "args has --disallowedTools")
}

func TestProjectTints(t *testing.T) {
	path := filepath.Join(t.TempDir(), "crew.yaml")
	require.NoError(t, os.WriteFile(path, []byte("dir: "+t.TempDir()+"\nprojects:\n  site:\n    tint: p2\n  app:\n"+
		"    tint: red\nroles:\n  dispatcher:\n"), 0o600))

	c, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"site": "p2"}, c.Tints())
	assert.Contains(t, strings.Join(c.Warnings, "\n"), `project app: tint "red" is not one of p1 … p5, ignored`)
}

func TestReleaseIdleMinutes(t *testing.T) {
	c, err := Load(write(t, "dir: "+t.TempDir()+"\nroles:\n  dispatcher:\n  dev:\n"))
	require.NoError(t, err)
	assert.Zero(t, c.Roles["dev"].ReleaseAfter(), "off by default")

	c, err = Load(write(t, "dir: "+t.TempDir()+"\nrelease_idle_minutes: 30\nroles:\n  dispatcher:\n  dev:\n"+
		"  scribe:\n    release_idle_minutes: off\n  ops:\n    release_idle_minutes: 90\n"))
	require.NoError(t, err)
	assert.Equal(t, 30*time.Minute, c.Roles["dev"].ReleaseAfter(), "the crew's value")
	assert.Equal(t, 30*time.Minute, c.Roles["dev"].Instance(2).ReleaseAfter(), "a copy keeps its role's")
	assert.Zero(t, c.Roles["scribe"].ReleaseAfter(), "off")
	assert.Equal(t, 90*time.Minute, c.Roles["ops"].ReleaseAfter(), "a role's own value wins")

	for _, body := range []string{"release_idle_minutes: soon\nroles:\n  dispatcher:\n",
		"release_idle_minutes: 0\nroles:\n  dispatcher:\n", "release_idle_minutes: -5\nroles:\n  dispatcher:\n",
		"roles:\n  dispatcher:\n  dev:\n    release_idle_minutes: 1h\n"} {
		_, err := Load(write(t, "dir: "+t.TempDir()+"\n"+body))
		assert.ErrorContains(t, err, "release_idle_minutes", body)
	}
}

func TestBudget(t *testing.T) {
	c, err := Load(write(t, "dir: "+t.TempDir()+"\nroles:\n  dispatcher:\n  dev:\n    budget: 20\n  ops:\n"))
	require.NoError(t, err)
	assert.InDelta(t, 20, c.Roles["dev"].Budget, 0)
	assert.Zero(t, c.Roles["ops"].Budget, "none by default")
	for _, w := range c.Warnings {
		assert.NotContains(t, w, "budget", "a known key")
	}

	_, err = Load(write(t, "dir: "+t.TempDir()+"\nroles:\n  dispatcher:\n  dev:\n    budget: -1\n"))
	assert.ErrorContains(t, err, "budget must be positive")

	assert.Contains(t, SeatKeys, "budget", "zmina seat set dev budget=20")
}

func TestSeatSetWritesTypedValues(t *testing.T) {
	dir := t.TempDir()
	path := write(t, "dir: "+dir+"\nroles:\n  dispatcher:\n  dev:\n    budget: 5 # dollars a day\n  ops:\n")

	e, err := Open(path)
	require.NoError(t, err)
	require.NoError(t, e.Set("dev", map[string]string{"budget": "100"}))
	require.NoError(t, e.Set("ops", map[string]string{"budget": "12.5", "remote_control": "false",
		"release_idle_minutes": "120", "context_max": "400000", "args": "--chrome", "about": "123"}))
	require.NoError(t, e.Save(), "a budget seat set wrote loads again")

	raw, _ := os.ReadFile(path)
	body := string(raw)
	assert.Contains(t, body, "budget: 100 # dollars a day", "a number, unquoted, its comment kept")
	assert.Contains(t, body, "budget: 12.5")
	assert.Contains(t, body, "remote_control: false")

	c, err := Load(path)
	require.NoError(t, err)
	assert.InDelta(t, 100, c.Roles["dev"].Budget, 0)
	assert.InDelta(t, 12.5, c.Roles["ops"].Budget, 0)
	require.NotNil(t, c.Roles["ops"].RemoteControl)
	assert.False(t, *c.Roles["ops"].RemoteControl)
	assert.Equal(t, "120", c.Roles["ops"].ReleaseIdleMinutes)
	assert.Equal(t, "400000", c.Roles["ops"].ContextMax)
	assert.Equal(t, "123", c.Roles["ops"].About, "a text key stays text however it reads")

	for _, bad := range []string{"abc", "NaN", "Inf", "$20"} {
		assert.ErrorContains(t, e.Set("dev", map[string]string{"budget": bad}), "budget:", bad)
	}

	require.NoError(t, e.Set("dev", map[string]string{"budget": ""}))
	require.NoError(t, e.Save())
	c, err = Load(path)
	require.NoError(t, err)
	assert.Zero(t, c.Roles["dev"].Budget, "budget= removes it")
}

func TestDelivery(t *testing.T) {
	c, err := Load(write(t, "namespace: /ns\nroles:\n  dispatcher:\n  dev:\n    delivery: tmux\n  own:\n    args: [--settings, /x.json]\n"))
	require.NoError(t, err)
	assert.Equal(t, DeliveryNative, c.DeliveryFor(c.Roles["dispatcher"]), "socket by default")
	assert.Equal(t, DeliveryTmux, c.DeliveryFor(c.Roles["dev"]))
	assert.Equal(t, DeliveryTmux, c.DeliveryFor(c.Roles["own"]), "its own --settings: typed")
	assert.Contains(t, strings.Join(c.Warnings, "\n"), "role own: args has --settings")

	c, err = Load(write(t, "namespace: /ns\ndelivery: tmux\nroles:\n  dispatcher:\n"))
	require.NoError(t, err)
	assert.Equal(t, DeliveryTmux, c.DeliveryFor(c.Roles["dispatcher"]))

	_, err = Load(write(t, "namespace: /ns\nroles:\n  dispatcher:\n    delivery: pigeon\n"))
	require.Error(t, err)
}

// worktree_gc is off unless the crew file says daily; anything else is refused naming the two words.
func TestWorktreeGCKey(t *testing.T) {
	const roles = "namespace: /ns\nroles:\n  dispatcher:\n"

	for body, want := range map[string]bool{
		"":                       false,
		"worktree_gc: daily\n":   true,
		"worktree_gc: off\n":     false,
		"worktree_gc: \"off\"\n": false,
		"worktree_gc: \"\"\n":    false,
	} {
		c, err := Load(write(t, body+roles))
		require.NoError(t, err, body)
		assert.Equal(t, want, c.WorktreeGCOn(), body)
		assert.Empty(t, c.Warnings, body)
	}

	for _, bad := range []string{"weekly", "on", "true", "Daily", "1d"} {
		_, err := Load(write(t, "worktree_gc: "+bad+"\n"+roles))
		require.ErrorContains(t, err, "worktree_gc is daily or off", bad)
	}
}

// courier is on unless the crew file says off; anything else is refused naming the two words.
func TestCourierKey(t *testing.T) {
	const roles = "namespace: /ns\nroles:\n  dispatcher:\n"

	for body, want := range map[string]bool{
		"":                   true,
		"courier: on\n":      true,
		"courier: off\n":     false,
		"courier: \"off\"\n": false,
		"courier: \"\"\n":    true,
	} {
		c, err := Load(write(t, body+roles))
		require.NoError(t, err, body)
		assert.Equal(t, want, c.CourierOn(), body)
		assert.Empty(t, c.Warnings, body)
	}

	for _, bad := range []string{"false", "no", "true", "Off", "never"} {
		_, err := Load(write(t, "courier: "+bad+"\n"+roles))
		require.ErrorContains(t, err, "courier is on or off", bad)
	}
}

// The courier's unit and label belong to its crew alone: they differ from every crew's ticker unit and label, whatever
// the crews are named (a crew called courier, one that ends in -courier), and the default crew's carry no name.
func TestCourierNamesAreNobodysTickerNames(t *testing.T) {
	names := []string{"", "courier", "ops", "ops-courier", "courier-ops", "zmina"}

	tickers := map[string]string{}
	couriers := map[string]string{}

	for _, name := range names {
		c := &Crew{Name: name}

		for _, n := range []string{c.SystemdUnit(), c.LaunchdLabel()} {
			tickers[n] = name
		}

		for _, n := range []string{c.CourierUnit(), c.CourierLabel()} {
			_, clash := tickers[n]
			assert.False(t, clash, "the courier name %s of crew %q is a ticker's", n, name)
			assert.NotContains(t, couriers, n, "two crews share the courier name %s", n)
			couriers[n] = name
		}
	}

	// A ticker named after the couriers were listed does not meet them either.
	for _, name := range names {
		c := &Crew{Name: name}
		assert.NotContains(t, couriers, c.SystemdUnit())
		assert.NotContains(t, couriers, c.LaunchdLabel())
	}

	assert.Equal(t, "io.iamnikolie.zmina-courier", (&Crew{}).CourierLabel())
	assert.Equal(t, "io.iamnikolie.zmina-courier.ops", (&Crew{Name: "ops"}).CourierLabel())
	assert.Equal(t, "zmina.courier", (&Crew{}).CourierUnit())
	assert.Equal(t, "zmina-ops.courier", (&Crew{Name: "ops"}).CourierUnit())
	assert.Equal(t, "courier.log", filepath.Base(Layout{Dir: "/c"}.CourierLog()))
}

// A session name with '/' is refused naming the form to use: '/' is zmina's <node>/<crew>.
func TestSessionNameWithASlash(t *testing.T) {
	dir := t.TempDir()
	_, err := Load(write(t, "dir: "+dir+"\nprefix: box/acme-\nroles:\n  dispatcher:\n"))
	require.ErrorContains(t, err, `no '/' (it reads as a <node>/<crew> address); use "box-acme-dispatcher"`)
}

func TestRestartKeys(t *testing.T) {
	c, err := Load(write(t, "dir: "+t.TempDir()+"\nroles:\n  dispatcher:\n  dev:\n"))
	require.NoError(t, err)
	assert.Equal(t, 250_000, c.Roles["dev"].RestartContext(), "on by default")
	assert.Equal(t, time.Hour, c.Roles["dev"].RestartAfter())
	assert.Equal(t, 250_000, c.Roles["dev"].Instance(2).RestartContext(), "a copy keeps its role's")
	assert.Equal(t, 150_000, c.Roles["dev"].RestartDoneAt(), "restart_done on by default")
	assert.Equal(t, 150_000, c.Roles["dev"].Instance(2).RestartDoneAt())

	c, err = Load(write(t, "dir: "+t.TempDir()+"\nrestart_at: 300k\nrestart_idle: 90m\nrestart_done: 120k\nroles:\n"+
		"  dispatcher:\n  dev:\n  ops:\n    restart_at: off\n    restart_idle: off\n    restart_done: off\n"+
		"  backend:\n    restart_at: 200k\n    restart_idle: 2h\n    restart_done: 180k\n"))
	require.NoError(t, err)
	assert.Equal(t, 300_000, c.Roles["dev"].RestartContext(), "the crew's value")
	assert.Equal(t, 90*time.Minute, c.Roles["dev"].RestartAfter())
	assert.Zero(t, c.Roles["ops"].RestartContext(), "off")
	assert.Zero(t, c.Roles["ops"].RestartAfter())
	assert.Equal(t, 200_000, c.Roles["backend"].RestartContext(), "a role's own value wins")
	assert.Equal(t, 2*time.Hour, c.Roles["backend"].RestartAfter())
	assert.Equal(t, 120_000, c.Roles["dev"].RestartDoneAt())
	assert.Zero(t, c.Roles["ops"].RestartDoneAt())
	assert.Equal(t, 180_000, c.Roles["backend"].RestartDoneAt())
	assert.NotContains(t, strings.Join(c.Warnings, "\n"), "restart")

	for _, body := range []string{"restart_at: soon\nroles:\n  dispatcher:\n", "restart_at: 10k\nroles:\n  dispatcher:\n",
		"restart_idle: 10m\nroles:\n  dispatcher:\n", "restart_idle: 60\nroles:\n  dispatcher:\n",
		"roles:\n  dispatcher:\n  dev:\n    restart_idle: soon\n", "restart_done: lots\nroles:\n  dispatcher:\n",
		"roles:\n  dispatcher:\n  dev:\n    restart_done: soon\n"} {
		_, err := Load(write(t, "dir: "+t.TempDir()+"\n"+body))
		assert.ErrorContains(t, err, "restart_", body)
	}

	c, err = Load(write(t, "dir: "+t.TempDir()+"\nroles:\n  dispatcher:\n    restart_at: 200k\n"))
	require.NoError(t, err)
	assert.Contains(t, strings.Join(c.Warnings, "\n"), "role dispatcher is the dispatcher: it is never restarted")

	path := write(t, "dir: "+t.TempDir()+"\nroles:\n  dispatcher:\n  dev:\n")
	e, err := Open(path)
	require.NoError(t, err)
	require.NoError(t, e.Set("dev", map[string]string{"restart_at": "300k", "restart_idle": "2h", "restart_done": "100k"}))
	require.NoError(t, e.Save(), "seat set writes values that load")
	c, err = Load(path)
	require.NoError(t, err)
	assert.Equal(t, 300_000, c.Roles["dev"].RestartContext())
	assert.Equal(t, 2*time.Hour, c.Roles["dev"].RestartAfter())
	assert.Equal(t, 100_000, c.Roles["dev"].RestartDoneAt())
}

func TestReadGuard(t *testing.T) {
	dir := t.TempDir()
	path := write(t, "dir: "+dir+"\nread_guard: true\nroles:\n  dispatcher:\n  dev:\n  ops:\n    read_guard: false\n")

	c, err := Load(path)
	require.NoError(t, err)
	assert.True(t, c.ReadGuardFor(c.Roles["dev"]), "the crew's")
	assert.False(t, c.ReadGuardFor(c.Roles["ops"]), "the role's own wins")

	e, err := Open(path)
	require.NoError(t, err)
	require.NoError(t, e.Set("dev", map[string]string{"read_guard": "false"}))
	require.ErrorContains(t, e.Set("dev", map[string]string{"read_guard": "yes"}), "read_guard: true or false")
	require.NoError(t, e.Save())

	c, err = Load(path)
	require.NoError(t, err)
	assert.False(t, c.ReadGuardFor(c.Roles["dev"]))

	c, err = Load(write(t, "dir: "+dir+"\nroles:\n  dispatcher:\n"))
	require.NoError(t, err)
	assert.False(t, c.ReadGuardFor(c.Roles["dispatcher"]), "off unless asked")
}

func TestSkills(t *testing.T) {
	dir := t.TempDir()
	c, err := Load(write(t, "dir: "+dir+"\nskills:\n  listing: 9k\n  off: [kreida, anthropic-skills:docx]\nroles:\n"+
		"  dispatcher:\n  dev:\n    skills:\n      desc_max: 250\n      name_only: [oko]\n      user_only: [harvest]\n  ops:\n    skills:\n      off: []\n      listing: 12_000\n"))
	require.NoError(t, err)

	assert.Equal(t, SkillList{Listing: 9000, Off: []string{"kreida", "anthropic-skills:docx"}}, c.Roles["dispatcher"].SkillList(),
		"the crew's")
	assert.Equal(t, SkillList{Listing: 9000, DescMax: 250, Off: []string{"kreida", "anthropic-skills:docx"}, NameOnly: []string{"oko"},
		UserOnly: []string{"harvest"}}, c.Roles["dev"].SkillList(), "the role's fields over the crew's")
	assert.Equal(t, SkillList{Listing: 12000, Off: []string{}}, c.Roles["ops"].SkillList(), "off: [] clears the crew's list")

	dev := c.Roles["dev"].SkillList()
	assert.Equal(t, map[string]any{"skillListingMaxDescChars": 250, "skillOverrides": map[string]any{
		"kreida": "off", "anthropic-skills:docx": "off", "oko": "name-only", "harvest": "user-invocable-only"}}, dev.Settings())
	assert.Equal(t, []string{"SLASH_COMMAND_TOOL_CHAR_BUDGET=9000"}, dev.Env())

	c, err = Load(write(t, "dir: "+dir+"\nroles:\n  dispatcher:\n"))
	require.NoError(t, err)
	assert.True(t, c.Roles["dispatcher"].SkillList().Empty(), "Claude Code's own list unless asked")
	assert.Empty(t, c.Roles["dispatcher"].SkillList().Settings())
	assert.Empty(t, c.Roles["dispatcher"].SkillList().Env())

	c, err = Load(write(t, "dir: "+dir+"\nskills:\n  listing: 9k\n  off: [kreida]\nroles:\n  dispatcher:\n"+
		"  own:\n    delivery: tmux\n    args: [--settings, '{}']\n  cx:\n    runtime: codex\n"))
	require.NoError(t, err)
	assert.Equal(t, SkillList{Listing: 9000}, c.Roles["own"].SkillList(), "its own --settings: the listing only")
	assert.Contains(t, c.Warnings, "role own: args has --settings, so skills desc_max, off, name_only, user_only and output_cap.bash are not passed to it (listing, read_tokens and mcp_tokens are)")
	assert.True(t, c.Roles["cx"].SkillList().Empty(), "a Codex role has no skill list of Claude's")

	_, err = Load(write(t, "dir: "+dir+"\nroles:\n  dispatcher:\n  cx:\n    runtime: codex\n    skills: {listing: 9k}\n"))
	require.ErrorContains(t, err, "skills")

	for body, want := range map[string]string{
		"skills:\n  listing: 500\nroles:\n  dispatcher:\n":                         "skills.listing \"500\": a number of characters from 1k",
		"skills:\n  off: ['anthropic-skills:*']\nroles:\n  dispatcher:\n":          "exact names only",
		"skills:\n  off: [oko]\n  name_only: [oko]\nroles:\n  dispatcher:\n":       "oko is in off and name_only",
		"skills:\n  name_only: [oko]\n  user_only: [oko]\nroles:\n  dispatcher:\n": "oko is in name_only and user_only",
		"skills:\n  off: [oko, oko]\nroles:\n  dispatcher:\n":                      "skills.off: oko is listed twice",
		"roles:\n  dispatcher:\n    skills:\n      desc_max: -1\n":                 "role dispatcher: skills.desc_max -1",
		"roles:\n  dispatcher:\n    skills:\n      listing: lots\n":                "role dispatcher: skills.listing",
	} {
		_, err := Load(write(t, "dir: "+dir+"\n"+body))
		require.ErrorContains(t, err, want, body)
	}
}

func TestOutputCap(t *testing.T) {
	dir := t.TempDir()
	c, err := Load(write(t, "dir: "+dir+"\noutput_cap:\n  bash: 12k\n  read_tokens: 6k\nroles:\n  dispatcher:\n"+
		"  dev:\n    output_cap:\n      read_tokens: 'off'\n      mcp_tokens: 8_000\n  ops:\n    output_cap:\n      bash: 40k\n"+
		"  own:\n    delivery: tmux\n    args: [--settings, '{}']\n  cx:\n    runtime: codex\n"))
	require.NoError(t, err)

	assert.Equal(t, OutputCaps{Bash: 12000, ReadTokens: 6000}, c.Roles["dispatcher"].OutputCaps(), "the crew's")
	assert.Equal(t, OutputCaps{Bash: 12000, MCPTokens: 8000}, c.Roles["dev"].OutputCaps(), "the role's fields over the crew's; off drops one")
	assert.Equal(t, OutputCaps{Bash: 40000, ReadTokens: 6000}, c.Roles["ops"].OutputCaps())
	assert.Equal(t, OutputCaps{ReadTokens: 6000}, c.Roles["own"].OutputCaps(), "its own --settings: the env caps only")
	assert.Equal(t, OutputCaps{}, c.Roles["cx"].OutputCaps(), "a Codex role has no Claude Code caps")

	dev := c.Roles["dev"]
	assert.Equal(t, map[string]any{"bashOutputMaxChars": 12000}, dev.Settings())
	assert.Equal(t, []string{"MAX_MCP_OUTPUT_TOKENS=8000"}, dev.Env())
	assert.Equal(t, []string{"CLAUDE_CODE_FILE_READ_MAX_OUTPUT_TOKENS=6000"}, c.Roles["dispatcher"].Env())

	c, err = Load(write(t, "dir: "+dir+"\nroles:\n  dispatcher:\n"))
	require.NoError(t, err)
	assert.Empty(t, c.Roles["dispatcher"].Settings(), "Claude Code's own caps unless asked")
	assert.Empty(t, c.Roles["dispatcher"].Env())

	_, err = Load(write(t, "dir: "+dir+"\nroles:\n  dispatcher:\n  cx:\n    runtime: codex\n    output_cap: {bash: 12k}\n"))
	require.ErrorContains(t, err, "output_cap")

	for body, want := range map[string]string{
		"output_cap:\n  bash: 2k\nroles:\n  dispatcher:\n":                "output_cap.bash \"2k\": a number from 4k to 128k",
		"output_cap:\n  bash: 200k\nroles:\n  dispatcher:\n":              "output_cap.bash",
		"output_cap:\n  read_tokens: lots\nroles:\n  dispatcher:\n":       "output_cap.read_tokens",
		"roles:\n  dispatcher:\n    output_cap:\n      mcp_tokens: 500\n": "role dispatcher: output_cap.mcp_tokens",
	} {
		_, err := Load(write(t, "dir: "+dir+"\n"+body))
		require.ErrorContains(t, err, want, body)
	}
}

func TestMorning(t *testing.T) {
	dir := t.TempDir()

	c, err := Load(write(t, "dir: "+dir+"\nroles:\n  dispatcher:\n"))
	require.NoError(t, err)
	h, m, on := c.MorningAt()
	assert.True(t, on)
	assert.Equal(t, [2]int{8, 0}, [2]int{h, m}, "08:00 unless the crew file says otherwise")

	c, err = Load(write(t, "dir: "+dir+"\nmorning: 07:30\nroles:\n  dispatcher:\n"))
	require.NoError(t, err)
	h, m, _ = c.MorningAt()
	assert.Equal(t, [2]int{7, 30}, [2]int{h, m})

	c, err = Load(write(t, "dir: "+dir+"\nmorning: \"off\"\nroles:\n  dispatcher:\n"))
	require.NoError(t, err)
	_, _, on = c.MorningAt()
	assert.False(t, on)

	_, err = Load(write(t, "dir: "+dir+"\nmorning: soon\nroles:\n  dispatcher:\n"))
	require.ErrorContains(t, err, `morning "soon": a time of day such as 08:00, or off`)
}

// info_lines is on unless the crew file turns it off; yes/no words read as they do for every switch.
func TestInfoLinesSwitch(t *testing.T) {
	const roles = "namespace: /ns\nroles:\n  dispatcher:\n"

	for body, want := range map[string]bool{
		"":                    true,
		"info_lines: true\n":  true,
		"info_lines: on\n":    true,
		"info_lines: false\n": false,
		"info_lines: off\n":   false,
	} {
		c, err := Load(write(t, body+roles))
		require.NoError(t, err, body)
		assert.Equal(t, want, c.InfoLinesOn(), body)
		assert.Empty(t, c.Warnings, body)
	}

	_, err := Load(write(t, "info_lines: sometimes\n"+roles))
	assert.Error(t, err)
}

// doorbell is on unless the crew file turns it off, and is no unknown key.
func TestDoorbellSwitch(t *testing.T) {
	const roles = "namespace: /ns\nroles:\n  dispatcher:\n"

	for body, want := range map[string]bool{
		"":                  true,
		"doorbell: true\n":  true,
		"doorbell: on\n":    true,
		"doorbell: false\n": false,
		"doorbell: off\n":   false,
	} {
		c, err := Load(write(t, body+roles))
		require.NoError(t, err, body)
		assert.Equal(t, want, c.DoorbellOn(), body)
		assert.Empty(t, c.Warnings, body)
	}

	_, err := Load(write(t, "doorbell: sometimes\n"+roles))
	assert.Error(t, err)
}

// crossing is on unless the crew file turns it off, and is no unknown key.
func TestCrossingSwitch(t *testing.T) {
	const roles = "namespace: /ns\nroles:\n  dispatcher:\n"

	for body, want := range map[string]bool{
		"":                  true,
		"crossing: true\n":  true,
		"crossing: on\n":    true,
		"crossing: false\n": false,
		"crossing: off\n":   false,
	} {
		c, err := Load(write(t, body+roles))
		require.NoError(t, err, body)
		assert.Equal(t, want, c.CrossingOn(), body)
		assert.Empty(t, c.Warnings, body)
	}

	_, err := Load(write(t, "crossing: sometimes\n"+roles))
	assert.Error(t, err)
}

// decide is off unless the crew file turns it on, and is no unknown key.
func TestDecideSwitch(t *testing.T) {
	const roles = "namespace: /ns\nroles:\n  dispatcher:\n"

	for body, want := range map[string]bool{
		"":                false,
		"decide: true\n":  true,
		"decide: on\n":    true,
		"decide: false\n": false,
		"decide: off\n":   false,
	} {
		c, err := Load(write(t, body+roles))
		require.NoError(t, err, body)
		assert.Equal(t, want, c.DecideOn(), body)
		assert.Empty(t, c.Warnings, body)
	}

	_, err := Load(write(t, "decide: sometimes\n"+roles))
	assert.Error(t, err)
}

// done_check is a command line or its three keys; none is the default, and a bad one stops the load.
func TestDoneCheckKey(t *testing.T) {
	const roles = "namespace: /ns\nroles:\n  dispatcher:\n"

	c, err := Load(write(t, roles))
	require.NoError(t, err)
	assert.Nil(t, c.DoneCheck, "no check unless the crew file gives one")

	c, err = Load(write(t, "done_check: make test\n"+roles))
	require.NoError(t, err)
	assert.Equal(t, &donecheck.Spec{Run: "make test"}, c.DoneCheck)
	assert.Empty(t, c.Warnings, "it is no unknown key")

	c, err = Load(write(t, "done_check:\n  run: go test ./...\n  timeout: 20m\n  commit: true\n"+roles))
	require.NoError(t, err)
	assert.Equal(t, &donecheck.Spec{Run: "go test ./...", Timeout: "20m", Commit: true}, c.DoneCheck)
	assert.Empty(t, c.Warnings)

	// off, none and nothing are no check, as in the keys that take off.
	for _, off := range []string{"done_check: off\n", "done_check: none\n", "done_check: OFF\n", "done_check: \"\"\n", "done_check:\n",
		"done_check: {run: off}\n", "done_check: \" none \"\n"} {
		c, err = Load(write(t, off+roles))
		require.NoError(t, err, off)
		assert.Nil(t, c.DoneCheck, off)
		assert.Empty(t, c.Warnings, off)
	}

	for _, bad := range []string{"done_check: {timeout: 5m}\n",
		"done_check: \"make\\ntest\"\n", "done_check: \"make test \\u202e\"\n", "done_check: {run: x, timeout: 2h}\n",
		"done_check: {run: x, timeout: soon}\n", "done_check: [make, test]\n"} {
		_, err = Load(write(t, bad+roles))
		assert.Error(t, err, bad)
	}

	_, err = Load(write(t, "done_check: {run: x, timeot: 5m}\n"+roles))
	require.ErrorContains(t, err, `a check has no key "timeot"`, "a gate that silently asks for less is not a warning")
}

// A span that does not fit a time.Duration is refused, not wrapped round to a small or a negative one.
func TestParseSpanRefusesWhatOverflows(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"90s":     90 * time.Second,
		"14d":     14 * 24 * time.Hour,
		"0d":      0,
		"106751d": 106751 * 24 * time.Hour, // the most whole days a Duration holds
	} {
		got, err := ParseSpan(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, got, in)
	}

	for _, in := range []string{"106752d", "999999999d", "9223372036854775807d", "99999999999999999999d", "2562048h", "-3d", "d", "1.5d"} {
		_, err := ParseSpan(in)
		assert.Error(t, err, in)
	}
}

// The prefix is the lower-case x-: X-foo and a bare x- are unknown keys, and what follows the prefix may be of any case.
func TestOwnKeyPrefixIsLowerCase(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	dir := t.TempDir()
	c, err := Load(write(t, "dir: "+dir+"\nx-Notes: kept\nroles:\n  dispatcher:\n"))
	require.NoError(t, err)
	assert.Empty(t, c.Warnings, "x-Notes is the owner's own")

	for _, key := range []string{"X-foo", "x-"} {
		c, err := Load(write(t, "dir: "+dir+"\n"+key+": 1\nroles:\n  dispatcher:\n"))
		require.NoError(t, err)
		require.Len(t, c.Warnings, 1, key)
		assert.Contains(t, c.Warnings[0], "unknown key", key)
	}
}

func TestFreshEachRunNeedsASchedule(t *testing.T) {
	dir := t.TempDir()

	_, err := Load(write(t, "dir: "+dir+"\nroles:\n  dispatcher:\n  poller:\n    fresh_each_run: true\n"))
	require.ErrorContains(t, err, "fresh_each_run without a schedule")

	c, err := Load(write(t, "dir: "+dir+"\nroles:\n  dispatcher:\n  poller:\n    schedule: \"*/5 * * * *\"\n    prompt: look\n    fresh_each_run: true\n"))
	require.NoError(t, err)
	assert.True(t, c.Roles["poller"].FreshEachRun)
	assert.False(t, c.Roles["poller"].Instance(2).FreshEachRun, "a copy is never scheduled")
	assert.Contains(t, SeatKeys, "fresh_each_run")
}

// org: names an organization; the file says it, the owner's declaration does the rest (internal/org).
func TestOrgKey(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	c, err := Load(write(t, "org: acme\nroles:\n  dispatcher: {}\n"))
	require.NoError(t, err)
	assert.Equal(t, "acme", c.Org)
	assert.Empty(t, c.Warnings)

	c, err = Load(write(t, "roles:\n  dispatcher: {}\n"))
	require.NoError(t, err)
	assert.Empty(t, c.Org)

	_, err = Load(write(t, "org: ../acme\nroles:\n  dispatcher: {}\n"))
	require.ErrorContains(t, err, `org "../acme"`)
}

func TestOrgChange(t *testing.T) {
	none, acme, globex := []byte("roles: {}\n"), []byte("org: acme\nroles: {}\n"), []byte("org: globex\nroles: {}\n")

	assert.Empty(t, OrgChange(acme, []byte("org: acme\nroles:\n  dev: {}\n")))
	assert.Equal(t, "it adds org: acme", OrgChange(none, acme))
	assert.Equal(t, "it takes org: acme away", OrgChange(acme, none))
	assert.Equal(t, "it changes org: acme to globex", OrgChange(acme, globex))
	assert.Contains(t, OrgChange(none, []byte("org: [\n")), "may change org:")
}

// call: names the main crew for typing; a file without it reads as before, and a seat edit leaves it byte for byte.
func TestCallNamesTheMainCrew(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	dir := t.TempDir()
	old := "dir: " + dir + "\n" +
		"prefix: acme- # session names\n" +
		"roles:\n" +
		"  dispatcher:\n" +
		"    keep: always\n" +
		"  dev:\n" +
		"    model: opus\n"

	path := write(t, old)

	c, err := Load(path)
	require.NoError(t, err)
	assert.Empty(t, c.Call)
	assert.Empty(t, c.Warnings)

	e, err := Open(path)
	require.NoError(t, err)
	require.NoError(t, e.Set("dev", map[string]string{"model": "opus"}))
	require.NoError(t, e.Save())

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, old, string(raw), "a file without call is byte for byte the same after a seat edit")

	path = write(t, "call: acme\n"+old)

	c, err = Load(path)
	require.NoError(t, err)
	assert.Equal(t, "acme", c.Call)
	assert.Empty(t, c.Warnings)
	assert.Empty(t, c.Name, "a call word names no tmux server, ticker or session")
	assert.Equal(t, "zmina", c.Socket())

	e, err = Open(path)
	require.NoError(t, err)
	require.NoError(t, e.Set("dev", map[string]string{"model": "sonnet"}))
	require.NoError(t, e.Save())

	c, err = Load(path)
	require.NoError(t, err)
	assert.Equal(t, "acme", c.Call, "a seat edit keeps it")
}

func TestCallIsWarnedOfWhereItCannotBeTyped(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	dir := t.TempDir()
	roles := "dir: " + dir + "\nroles:\n  dispatcher:\n"

	for _, bad := range []string{"acme office", "Acme", "acme/office", "-acme"} {
		c, err := Load(write(t, "call: \""+bad+"\"\n"+roles))
		require.NoError(t, err, "a bad call word does not stop the crew")
		assert.Empty(t, c.Call, bad)
		require.Len(t, c.Warnings, 1, bad)
		assert.Contains(t, c.Warnings[0], "one word", bad)
	}

	c, err := Load(write(t, "name: office\ncall: acme\n"+roles))
	require.NoError(t, err)
	assert.Empty(t, c.Call)
	require.Len(t, c.Warnings, 1)
	assert.Equal(t, "call is for the main crew; this crew is called office, ignored", c.Warnings[0])

	// A crew of its own directory is named after it, so its call is warned of the same way.
	home := t.TempDir()
	t.Setenv("HOME", home)

	own := filepath.Join(home, ".zmina", "acme-office")
	require.NoError(t, os.MkdirAll(own, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(own, "crew.yaml"), []byte("call: acme\n"+roles), 0o600))

	c, err = Load(filepath.Join(own, "crew.yaml"))
	require.NoError(t, err)
	assert.Empty(t, c.Call)
	require.Len(t, c.Warnings, 1)
	assert.Contains(t, c.Warnings[0], "this crew is called acme-office")
}
