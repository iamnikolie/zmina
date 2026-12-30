package crew

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const pluginRoles = "namespace: /ns\nroles:\n  dispatcher:\n"

// No plugins is the crew as it was; a plugin with only a name takes the defaults.
func TestPluginsDefaults(t *testing.T) {
	c, err := Load(write(t, pluginRoles))
	require.NoError(t, err)
	assert.Empty(t, c.Plugins)

	c, err = Load(write(t, "plugins:\n  - name: pager\n"+pluginRoles))
	require.NoError(t, err)
	require.Len(t, c.Plugins, 1)
	assert.Empty(t, c.Warnings)

	p, ok := c.PluginNamed("pager")
	require.True(t, ok)
	assert.Equal(t, []string{"ask", "blocking", "dialog", "answered"}, p.Events())
	assert.False(t, p.Takes("reminder"), "a reminder is asked for")
	assert.Equal(t, 5*time.Minute, p.QuietD())
	assert.Equal(t, 10*time.Second, p.TimeoutD())
	assert.Equal(t, time.Minute, p.DialogAfterD())

	_, ok = c.PluginNamed("other")
	assert.False(t, ok)
}

func TestPluginsKeys(t *testing.T) {
	c, err := Load(write(t, `plugins:
  - name: pager
    run: [zmina-plugin-pager, --quiet]
    on: [reminder, answered, ask]
    quiet_when_active: off
    timeout: 45s
    dialog_after: 90s
  - name: log
    quiet_when_active: 1h
    dialog_after: 0s
`+pluginRoles))
	require.NoError(t, err)

	p, _ := c.PluginNamed("pager")
	assert.Equal(t, []string{"zmina-plugin-pager", "--quiet"}, p.Run)
	assert.Equal(t, []string{"ask", "reminder", "answered"}, p.Events(), "in the documented order, whatever the file's")
	assert.Zero(t, p.QuietD(), "off")
	assert.Equal(t, 45*time.Second, p.TimeoutD())
	assert.Equal(t, 90*time.Second, p.DialogAfterD())

	l, _ := c.PluginNamed("log")
	assert.Equal(t, time.Hour, l.QuietD())
	assert.Zero(t, l.DialogAfterD(), "a dialog may be told at once")

	assert.Equal(t, []string{"pager"}, names(c.PluginsTaking("reminder")))
	assert.Equal(t, []string{"pager", "log"}, names(c.PluginsTaking("ask")))
}

func names(ps []Plugin) []string {
	var out []string
	for _, p := range ps {
		out = append(out, p.Name)
	}

	return out
}

// The crew check refuses what a plugin cannot work with.
func TestPluginsCheck(t *testing.T) {
	for name, tc := range map[string]struct{ body, want string }{
		"no name":         {"plugins:\n  - on: [ask]\n", "name is a plain word"},
		"not a word":      {"plugins:\n  - name: Pager Two\n", `name "Pager Two": a lowercase word`},
		"a path":          {"plugins:\n  - name: ../pager\n", `name "../pager"`},
		"given twice":     {"plugins:\n  - name: pager\n  - name: pager\n", "plugin pager: the name is given twice"},
		"empty run word":  {"plugins:\n  - name: pager\n    run: [pager, \"\"]\n", "no word of it is empty"},
		"unknown event":   {"plugins:\n  - name: pager\n    on: [ask, shout]\n", `on "shout": one of ask, blocking, dialog, reminder, answered`},
		"bad quiet":       {"plugins:\n  - name: pager\n    quiet_when_active: soon\n", `quiet_when_active "soon"`},
		"timeout zero":    {"plugins:\n  - name: pager\n    timeout: 0s\n", `timeout "0s": a span from 1s to 1m0s`},
		"timeout too big": {"plugins:\n  - name: pager\n    timeout: 61s\n", `timeout "61s"`},
		"timeout bad":     {"plugins:\n  - name: pager\n    timeout: long\n", `timeout "long"`},
		"dialog_after":    {"plugins:\n  - name: pager\n    dialog_after: 2h\n", `dialog_after "2h"`},
		"dialog bad":      {"plugins:\n  - name: pager\n    dialog_after: soon\n", `dialog_after "soon"`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Load(write(t, tc.body+pluginRoles))
			require.Error(t, err)
			assert.ErrorContains(t, err, tc.want)
		})
	}

	// The edges that are allowed.
	_, err := Load(write(t, "plugins:\n  - {name: a, timeout: 1s, dialog_after: 1h, quiet_when_active: 0}\n  - {name: b, timeout: 60s}\n"+pluginRoles))
	require.NoError(t, err)
}

// notify keeps working beside plugins, unchanged.
func TestPluginsBesideNotify(t *testing.T) {
	c, err := Load(write(t, "notify: [push, --title, zmina]\nnotify_on: [ask]\nplugins:\n  - name: pager\n"+pluginRoles))
	require.NoError(t, err)
	assert.True(t, c.NotifiesOn(NotifyAsk))
	assert.Len(t, c.Plugins, 1)
}

func TestPluginLayout(t *testing.T) {
	l := Layout{Dir: "/crew"}
	assert.Equal(t, "/crew/plugins", l.Plugins())
	assert.Equal(t, "/crew/plugins/pager.told.json", l.PluginTold("pager"))
	assert.Equal(t, "/crew/plugins/pager.lock", l.PluginLock("pager"))
	assert.Equal(t, "/crew/plugins/owner.json", l.PluginOwner())
}

// An empty on: is no event at all; one left out is the default.
func TestPluginsOnEmpty(t *testing.T) {
	c, err := Load(write(t, "plugins:\n  - {name: a, on: []}\n  - {name: b}\n  - {name: c, on: }\n"+pluginRoles))
	require.NoError(t, err)

	a, _ := c.PluginNamed("a")
	assert.Empty(t, a.Events())
	assert.False(t, a.Takes("ask"))

	for _, name := range []string{"b", "c"} {
		p, _ := c.PluginNamed(name)
		assert.Equal(t, defaultPluginOn, p.Events(), name)
	}
}

const sourceRoles = "namespace: /ns\nroles:\n  dispatcher:\n  dev: {}\n  sales: {}\n"

func TestPluginSource(t *testing.T) {
	c, err := Load(write(t, `plugins:
  - name: tracker
    on: []
    source:
      every: 5m
      max_open: 2
      on: [ask, answered]
      accept:
        - {kind: code, project: acme, role: dev, asked: Do it., repo: acme, worktree: true, class: urgent, criteria: [it runs]}
        - {kind: code, role: sales, asked: Look at it.}
  - name: plain
    on: []
    source:
      accept:
        - {kind: call-prep, role: sales, asked: Prepare the call.}
`+sourceRoles))
	require.NoError(t, err)
	assert.Empty(t, c.Warnings)

	p, _ := c.PluginNamed("tracker")
	require.NotNil(t, p.Source)
	assert.Equal(t, 5*time.Minute, p.Source.EveryD())
	assert.Equal(t, 2, p.Source.MaxOpenN())

	a, ok := p.Source.Match("code", "acme")
	require.True(t, ok)
	assert.Equal(t, "dev", a.Role, "the first entry that fits")

	a, ok = p.Source.Match("code", "other")
	require.True(t, ok)
	assert.Equal(t, "sales", a.Role, "an entry with no project takes any")

	_, ok = p.Source.Match("call-prep", "acme")
	assert.False(t, ok, "nothing is taken that is not listed")

	d, _ := c.PluginNamed("plain")
	assert.Equal(t, time.Minute, d.Source.EveryD())
	assert.Equal(t, 3, d.Source.MaxOpenN())
}

func TestPluginSourceCheck(t *testing.T) {
	entry := "accept: [{kind: code, role: dev, asked: Do it.}]"

	for name, tc := range map[string]struct{ body, want string }{
		"on left out":        {"source: {" + entry + "}", "a plugin with source: says on: too"},
		"on with no value":   {"on: , source: {" + entry + "}", "a plugin with source: says on: too"},
		"nothing accepted":   {"on: [], source: {every: 1m}", "needs accept"},
		"too often":          {"on: [], source: {every: 30s, " + entry + "}", "every: at least 1m0s"},
		"every bad":          {"on: [], source: {every: soon, " + entry + "}", "every"},
		"max_open zero":      {"on: [], source: {max_open: 0, " + entry + "}", "max_open: a number from 1 to 50, not 0"},
		"a reminder":         {"on: [], source: {on: [reminder], " + entry + "}", `on "reminder": one of ask, blocking, dialog, answered`},
		"place, no nodes":    {"on: [], source: {place: beta, " + entry + "}", "place has no meaning in a crew with no nodes"},
		"no kind":            {"on: [], source: {accept: [{role: dev, asked: x}]}", "accept[0]: needs kind"},
		"no asked":           {"on: [], source: {accept: [{kind: code, role: dev}]}", "accept[0]: needs asked"},
		"worktree, no repo":  {"on: [], source: {accept: [{kind: code, role: dev, asked: x, worktree: true}]}", "worktree: true needs a repo"},
		"class":              {"on: [], source: {accept: [{kind: code, role: dev, asked: x, class: fast}]}", `not "fast"`},
		"empty criterion":    {"on: [], source: {accept: [{kind: code, role: dev, asked: x, criteria: [\"\"]}]}", "criteria: one line each"},
		"no such role":       {"on: [], source: {accept: [{kind: code, role: qa, asked: x}]}", `role "qa" is no role`},
		"the dispatcher":     {"on: [], source: {accept: [{kind: code, role: dispatcher, asked: x}]}", "the dispatcher hands work out"},
		"no role, no routes": {"on: [], source: {accept: [{kind: code, asked: x}]}", "needs role:, or routes:"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Load(write(t, "plugins:\n  - {name: tracker, "+tc.body+"}\n"+sourceRoles))
			require.Error(t, err)
			assert.ErrorContains(t, err, "plugin tracker: ")
			assert.ErrorContains(t, err, tc.want)
		})
	}
}

// In a crew over nodes one node asks the source, home unless placed, and the roles it feeds are on that node.
func TestPluginSourcePlace(t *testing.T) {
	load := func(source, role string) (*Crew, error) {
		return Load(write(t, "nodes: {alpha: {}, beta: {}}\nhome: alpha\nplugins:\n  - {name: tracker, on: [], source: {"+source+
			"accept: [{kind: code, role: "+role+", asked: x}]}}\n"+
			"namespace: /ns\nroles:\n  dispatcher:\n  dev: {}\n  ops: {place: beta}\n  hand: {lead: ops}\n"))
	}

	c, err := load("", "dev")
	require.NoError(t, err)
	assert.Equal(t, "alpha", c.SourcePlace(c.Plugins[0].Source))

	c, err = load("place: beta, ", "ops")
	require.NoError(t, err)
	assert.Equal(t, "beta", c.SourcePlace(c.Plugins[0].Source))

	_, err = load("", "ops")
	require.ErrorContains(t, err, "role ops is not placed on alpha")

	_, err = load("", "hand")
	require.ErrorContains(t, err, "role ops is not placed on alpha", "a worker's task is its lead's")

	_, err = load("place: gamma, ", "dev")
	require.ErrorContains(t, err, `place "gamma" is not one of nodes: (alpha, beta)`)
}
