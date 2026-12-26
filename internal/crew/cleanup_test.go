package crew

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// cleanup is off unless the crew file gives a block with something to do; a block reads its spans, its leftovers and
// its daily commands.
func TestCleanupKey(t *testing.T) {
	base := "dir: " + t.TempDir() + "\nroles:\n  dispatcher:\n"

	c, err := Load(write(t, base))
	require.NoError(t, err)
	assert.False(t, c.Cleanup.On())
	assert.Equal(t, DefaultCleanupAfter, c.Cleanup.AfterD())

	c, err = Load(write(t, base+"cleanup: off\n"))
	require.NoError(t, err)
	assert.False(t, c.Cleanup.On())

	c, err = Load(write(t, base+"cleanup: {after: 3d}\n"))
	require.NoError(t, err)
	assert.False(t, c.Cleanup.On(), "a span alone leaves the pass nothing to do")

	c, err = Load(write(t, base+`cleanup:
  after: 14d
  timeout: 90s
  leftovers:
    db:
      list: docker ps -a --format '{{.Names}}'
      name: "db-t{task}"
      remove: docker rm -v {name}
    stand:
      list: [ls, ~/stands]
      name: "t{task}*"
      remove: [~/bin/stand, rm, "{name}"]
  daily:
    - docker volume prune -f
    - [~/bin/sweep, --all]
`))
	require.NoError(t, err)
	assert.True(t, c.Cleanup.On())
	assert.Equal(t, 14*24*time.Hour, c.Cleanup.AfterD())
	assert.Equal(t, 90*time.Second, c.Cleanup.TimeoutD())
	assert.Equal(t, []string{"db", "stand"}, c.Cleanup.Kinds())
	assert.Len(t, c.Cleanup.Daily, 2)

	c, err = Load(write(t, base+"cleanup:\n  daily: [\"true\"]\n"))
	require.NoError(t, err)
	assert.True(t, c.Cleanup.On(), "daily commands alone are a pass")
	assert.Equal(t, DefaultCleanupTimeout, c.Cleanup.TimeoutD())
}

// A cleanup that could remove the wrong thing, or nothing, refuses the file with the key that is wrong.
func TestCleanupKeyRefused(t *testing.T) {
	base := "dir: " + t.TempDir() + "\nroles:\n  dispatcher:\n"
	left := func(name, remove string) string {
		return "cleanup:\n  leftovers:\n    db: {list: ls, name: \"" + name + "\", remove: \"" + remove + "\"}\n"
	}

	for _, tc := range []struct{ body, want string }{
		{"cleanup: daily\n", "a block or off"},
		{"cleanup: {after: 2h, daily: [\"true\"]}\n", "1d at least"},
		{"cleanup: {after: soon, daily: [\"true\"]}\n", "cleanup.after"},
		{"cleanup: {timeout: never, daily: [\"true\"]}\n", "cleanup.timeout"},
		{"cleanup: {daily: [\"\"]}\n", "command 1 is empty"},
		{"cleanup:\n  leftovers:\n    Big Db: {list: ls, name: \"db-t{task}\", remove: \"rm {name}\"}\n", "small letters"},
		{"cleanup:\n  leftovers:\n    db: {name: \"db-t{task}\", remove: \"rm {name}\"}\n", "db.list"},
		{"cleanup:\n  leftovers:\n    db: {list: ls, name: \"db-t{task}\"}\n", "db.remove"},
		{left("db-t{task}", "rm -rf /srv/db"), "has no {name}"},
		{left("", "rm {name}"), "db.name"},
		{left("db-*", "rm {name}"), "{task} once"},
		{left("t{task}-{task}", "rm {name}"), "{task} once"},
		{left("{task}", "rm {name}"), "right before {task}"},
		{left("*{task}", "rm {name}"), "right before {task}"},
		{left("db-1{task}", "rm {name}"), "right before {task}"},
		{left("db-t{task}1", "rm {name}"), "right after {task}"},
		{left("db t{task}", "rm {name}"), "only"},
		{left("db-t{task}/x", "rm {name}"), "only"},
		{left("*-t{task}-*", "rm {name}"), "not both"},
		{left("*t{task}*", "rm {name}"), "not both"},
		{left("t{task}*5", "rm {name}"), "right after {task}"},
		{left("t{task}**7", "rm {name}"), "right after {task}"},
		{left("db-t{task}", "rm -rf ~/stands/${name}"), "a variable of its own"},
		{left("db-t{task}", "rm -rf /data/$STAND_{name}"), "a variable of its own"},
		{left("db-t{task}", "rm -rf /data/${STAND:-{name}}"), "a variable of its own"},
		{"cleanup:\n  leftovers:\n    db: {list: ls, name: \"db-t{task}\", remove: [/bin/sh, -c, \"rm -rf /data/${name}\"]}\n", "a variable of its own"},
		{left(".chrome-t{task}", "rm {name}"), "would match none"},
		{left("-t{task}", "rm {name}"), "would match none"},
		{"x: &after afer\ncleanup: {*after : 30d, daily: [\"true\"]}\n", "no key"},
		{"cleanup: {afer: 30d, daily: [\"true\"]}\n", "no key \"afer\""},
		{"cleanup:\n  leftover:\n    db: {list: ls, name: \"db-t{task}\", remove: \"rm {name}\"}\n", "no key \"leftover\""},
		{"cleanup:\n  leftovers:\n    db: {list: ls, name: \"db-t{task}\", remove: \"rm {name}\", after: 1d}\n", "no key \"after\""},
		{"cleanup:\n  leftovers:\n    db: rm\n", "a block with list, name and remove"},
	} {
		_, err := Load(write(t, base+tc.body))
		require.Error(t, err, tc.body)
		assert.Contains(t, err.Error(), tc.want, tc.body)
	}
}

// A name belongs to a task only when the whole of it matches the pattern, and the number it carries is read whole:
// t12 is never T-1's or T-2's.
func TestLeftoverTaskOf(t *testing.T) {
	for _, tc := range []struct {
		pattern, name string
		want          int
	}{
		{"db-t{task}", "db-t27", 27},
		{"db-t{task}", "db-t027", 27},
		{"db-t{task}", "db-t27x", 0},
		{"db-t{task}", "db-t27-copy", 0},
		{"db-t{task}", "xdb-t27", 0},
		{"db-t{task}", "db-t", 0},
		{"db-t{task}", "db-t0", 0},
		{"db-t{task}", "db-tx", 0},
		{"db-t{task}", "DB-T27", 0},
		{"t{task}*", "t27", 27},
		{"t{task}*", "t489a", 489},
		{"t{task}*", "t4890", 4890},
		{"t{task}*", "t27-run.9", 27},
		{"t{task}*", "t", 0},
		{"t{task}*", "st27", 0},
		{"app-t{task}-*", "app-t27-run9", 27},
		{"app-t{task}-*", "app-t27-", 27},
		{"app-t{task}-*", "app-t27", 0},
		{"app-t{task}-*", "app-t27x-run9", 0},
		{"*-t{task}.db", "main-t5.db", 5},
		{"*-t{task}.db", "main-t5xdb", 0},
		{"t{task}*", "t27;reboot", 0},
		{"t{task}*", "t27 x", 0},
		{"t{task}*", "t27/..", 0},
		{"t{task}*", "t27$(x)", 0},
		{"t{task}*", "t99999999999999999999", 0},
		{"t{task}**", "t1234567890", 0},
		{"t{task}**", "t489a", 489},
		{"t{task}*-x", "t12-x", 12},
		{"t{task}*-x", "t12a-x", 12},
		{"t{task}*-x", "t125-x", 125},
		{"*-t{task}", "stand-t12-t2", 2},
		{"*-t{task}", "stand-t12-t2x", 0},
		{"*-t{task}", "-rf-t5", 0},
		{"*-t{task}", ".hidden-t5", 0},
	} {
		n, ok := TaskLeftover{Name: tc.pattern}.TaskOf(tc.name)
		assert.Equal(t, tc.want, n, "%s over %s", tc.pattern, tc.name)
		assert.Equal(t, tc.want > 0, ok, "%s over %s", tc.pattern, tc.name)
	}
}

// The pattern's own characters keep what is no name out of what follows the number; what a leading * may take is
// held to a name by TaskOf's check of the whole name (a first character that is a letter or a digit).
func TestLeftoverMatcherTakesOnlyNames(t *testing.T) {
	re, err := leftoverMatcher("t{task}*")
	require.NoError(t, err)

	for _, bad := range []string{"t27;reboot", "t27 x", "t27/..", "t27$(x)", "t27\nt28", "t270x;y"} {
		assert.False(t, re.MatchString(bad), bad)
	}

	assert.True(t, re.MatchString("t27-run.9"))
}

// A name next to a $ that is not its own is fine: $HOME/dumps/{name} and ${HOME}/{name} read as they are written.
func TestLeftoverRemoveBesideAVariable(t *testing.T) {
	for _, remove := range []string{
		`docker rm -v {name} && rm -rf "$HOME/dumps/{name}"`,
		`rm -rf "${HOME}/dumps/{name}"`,
		`rm -rf "$ZMINA_LEFTOVER" /data/{name}`,
	} {
		l := TaskLeftover{List: Command{Shell: "ls"}, Name: "t{task}", Remove: Command{Shell: remove}}
		require.NoError(t, l.check(), remove)
	}
}

// The remove command gets the name in every place it says {name}; an argv also gets its ~ turned into the home.
func TestLeftoverRemoveLine(t *testing.T) {
	sh := TaskLeftover{Remove: Command{Shell: "docker rm -v {name} && rm -rf ~/dumps/{name}"}}
	assert.Equal(t, []string{"/bin/sh", "-c", "docker rm -v db-t27 && rm -rf ~/dumps/db-t27"}, sh.RemoveLine("db-t27"))

	argv := TaskLeftover{Remove: Command{Argv: []string{"~/bin/stand", "rm", "--name={name}"}}}
	assert.Equal(t, []string{filepath.Join(ExpandHome("~"), "bin/stand"), "rm", "--name=t27"}, argv.RemoveLine("t27"))
	assert.Equal(t, []string{"~/bin/stand", "rm", "--name={name}"}, argv.Remove.Argv, "the crew's own command is not touched")
}

// A node sets its own cleanup over the crew's, the whole block: what a task leaves is on one machine.
func TestCleanupIsANodeKey(t *testing.T) {
	body := `name: acme
namespace: /ns
home: alpha
nodes:
  alpha:
    cleanup: off
  beta:
    cleanup:
      daily: [[docker, volume, prune, -f]]
  gamma: {}
cleanup:
  leftovers:
    db: {list: ls, name: "db-t{task}", remove: "rm {name}"}
roles:
  dispatcher: {}
`
	assert.False(t, loadFor(t, body, "alpha").Cleanup.On())

	beta := loadFor(t, body, "beta").Cleanup
	assert.True(t, beta.On())
	assert.Empty(t, beta.Leftovers)
	assert.Len(t, beta.Daily, 1)

	assert.Equal(t, []string{"db"}, loadFor(t, body, "gamma").Cleanup.Kinds())
}
