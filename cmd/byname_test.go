package cmd

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/creack/pty"
	"github.com/iamnikolie/zmina/internal/crewname"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// nameWorld is node alpha with organization acme (its main crew acme and acme-office here, acme-lab on beta), a lone
// crew solo and a lone crew peek that the command shadows.
func nameWorld(t *testing.T) {
	t.Helper()

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ZMINA_ROLE", "")
	t.Setenv("ZMINA_CREW", "")
	t.Setenv("CODEX_THREAD_ID", "")

	for _, name := range []string{"acme", "acme-office", "solo", "peek"} {
		path := filepath.Join(home, ".zmina", name, "crew.yaml")
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte("name: "+name+"\nnamespace: "+filepath.Join(home, "ns")+"\ndir: "+home+
			"\nclaude: /usr/bin/true\nremote_control: false\nroles:\n  dispatcher:\n    boot: hello\n  alex: {}\n"), 0o600))
	}

	first := filepath.Join(home, ".zmina", "acme", "crew.yaml")

	_, _, err := zm(t, first, "node", "init", "--name", "alpha", "--owner")
	require.NoError(t, err)

	_, _, err = zm(t, first, "org", "set", "acme", "--home", "alpha", "--member", "acme=alpha", "--member", "acme-office=alpha",
		"--member", "acme-lab=beta")
	require.NoError(t, err)
}

// zmLine runs a command line as zmina's main does, a name first read by byName.
func zmLine(args ...string) (string, string, error) {
	var out, errb bytes.Buffer

	err := runLine(NewRoot(&out, &errb), args)

	return out.String(), errb.String(), err
}

// A name first runs the command in that crew, as --config does: an organization's crew by its short, its main crew, a
// lone crew.
func TestNameRunsTheCommandInThatCrew(t *testing.T) {
	nameWorld(t)

	_, _, err := zmLine("--config", "acme-office", "todo", "add", "check the invoices", "--title", "invoices")
	require.NoError(t, err)

	for _, c := range []struct{ line, config []string }{
		{[]string{"acme", "office", "todo"}, []string{"--config", "acme-office", "todo"}},
		{[]string{"acme", "office", "todo", "ls"}, []string{"--config", "acme-office", "todo", "ls"}},
		{[]string{"acme", "acme-office", "todo", "ls", "--json"}, []string{"--config", "acme-office", "todo", "ls", "--json"}},
		{[]string{"acme", "todo", "ls"}, []string{"--config", "acme", "todo", "ls"}},
		{[]string{"solo", "ls"}, []string{"--config", "solo", "ls"}},
	} {
		out, errOut, err := zmLine(c.line...)
		wantOut, wantErr, wantE := zmLine(c.config...)

		assert.Equal(t, wantOut, out, "%v", c.line)
		assert.Equal(t, wantErr, errOut, "%v", c.line)
		assert.Equal(t, wantE == nil, err == nil, "%v: %v", c.line, err)
	}

	out, _, err := zmLine("acme", "office", "todo", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "invoices")

	out, _, err = zmLine("acme", "todo", "ls")
	require.NoError(t, err)
	assert.NotContains(t, out, "invoices")
}

// A first word that names nothing is cobra's, with the command meant; a command name beats a crew of that name; what
// is not built yet or not on this node says so.
func TestNameLineRefusals(t *testing.T) {
	nameWorld(t)

	_, errOut, err := zmLine("lss")
	require.Error(t, err)
	assert.Contains(t, errOut, "unknown command \"lss\"")
	assert.Contains(t, errOut, "Did you mean this?\n")
	assert.Contains(t, errOut, "\tls\n")

	// A word close to an old name, hidden from cobra's suggestions, is told the command it is now.
	_, errOut, err = zmLine("tock")
	require.Error(t, err)
	assert.True(t, strings.HasPrefix(errOut, "Error: unknown command \"tock\" for \"zmina\"\n\nDid you mean this?\n"), errOut)
	assert.Contains(t, errOut, "\tsys lock\n")
	assert.Contains(t, errOut, "\tsys tick\n")
	assert.True(t, strings.HasSuffix(errOut, "\n\nRun 'zmina --help' for usage.\n"), errOut)

	// The same word after the crew flags gets the same hint; an old name there still runs.
	for _, line := range [][]string{{"--crew", "f", "tock"}, {"--crew=f", "tock"}, {"--config", "acme-office", "tock"}} {
		_, errOut, err = zmLine(line...)
		require.Error(t, err)
		assert.Contains(t, errOut, "\tsys lock\n", line)
		assert.Contains(t, errOut, "\tsys tick\n", line)
	}

	_, errOut, err = zmLine("--config", "acme-office", "lock", "--help")
	require.NoError(t, err)
	assert.NotContains(t, errOut, "unknown command")

	_, _, err = zmLine("acme", "lab", "todo")
	require.ErrorContains(t, err, "crew acme-lab of organization acme is not on this node")

	// A member's whole name as the first word names the line it meant: the organization's name comes first.
	_, _, err = zmLine("acme-office", "ls")
	require.EqualError(t, err, "acme-office is a crew of organization acme, named after it: zmina acme office ls")

	_, _, err = zmLine("acme", "office", "nobody")
	require.ErrorContains(t, err, "acme-office has no role \"nobody\"")
}

// A role before the command goes where the command takes one: its first argument, or --role at the end. A command
// that takes no role is refused, naming the line without it; a word that is no command is cobra's.
func TestNameRoleThenCommand(t *testing.T) {
	nameWorld(t)

	for _, c := range []struct{ line, want []string }{
		{[]string{"acme", "office", "alex", "peek"}, []string{"--config", "acme-office", "peek", "alex"}},
		{[]string{"acme", "office", "alex", "peek", "--lines", "5"}, []string{"--config", "acme-office", "peek", "alex", "--lines", "5"}},
		{[]string{"acme", "office", "alex", "log"}, []string{"--config", "acme-office", "log", "--role", "alex"}},
		{[]string{"acme", "office", "alex", "usage", "--json", "--", "x"}, []string{"--config", "acme-office", "usage", "--json", "--role", "alex", "--", "x"}},
		{[]string{"acme", "office", "alex", "task", "new", "fix it"}, []string{"--config", "acme-office", "task", "new", "alex", "fix it"}},
		{[]string{"acme", "office", "alex", "send", "--when-idle", "hi"}, []string{"--config", "acme-office", "send", "alex", "--when-idle", "hi"}},
		{[]string{"acme", "alex", "peek"}, []string{"--config", "acme", "peek", "alex"}},
		{[]string{"solo", "alex#2", "restart"}, []string{"--config", "solo", "restart", "alex#2"}},
		{[]string{"acme", "office", "alex", "attach", "--raw"}, []string{"--config", "acme-office", "attach", "alex", "--raw"}},
		{[]string{"acme", "office", "alex"}, []string{"--config", "acme-office", "attach", "alex"}},
	} {
		line, err := byName(NewRoot(io.Discard, io.Discard), c.line)
		require.NoError(t, err, "%v", c.line)
		assert.Equal(t, c.want, line, "%v", c.line)
	}

	out, errOut, err := zmLine("acme", "office", "alex", "log")
	wantOut, wantErr, wantE := zmLine("--config", "acme-office", "log", "--role", "alex")
	assert.Equal(t, wantOut, out)
	assert.Equal(t, wantErr, errOut)
	assert.Equal(t, wantE == nil, err == nil, "%v", err)

	_, errOut, err = zmLine("acme", "office", "alex", "todo")
	require.EqualError(t, err, "todo takes no role: zmina acme office todo")
	assert.Equal(t, "Error: todo takes no role: zmina acme office todo\n", errOut)

	_, _, err = zmLine("acme", "alex", "todo", "ls", "--json")
	require.EqualError(t, err, "todo ls takes no role: zmina acme todo ls --json")

	// A flag before the command never runs it without the role: not the role's log as everyone's, not a crew-wide stop.
	for _, c := range []struct {
		line []string
		want string
	}{
		{[]string{"acme", "office", "alex", "--json=true", "log"}, "zmina acme office alex <command> --json=true"},
		{[]string{"acme", "office", "alex", "--clear=true", "stop"}, "zmina acme office alex <command> --clear=true"},
		{[]string{"acme", "office", "alex", "--json", "todo", "ls"}, "zmina acme office alex <command> --json"},
		{[]string{"acme", "alex", "-h", "peek"}, "zmina acme alex <command> -h"},
	} {
		_, _, err = zmLine(c.line...)
		require.EqualError(t, err, "zmina "+strings.Join(c.line, " ")+": the command goes right after the role, its flags after the command: "+c.want, "%v", c.line)
	}

	// The shift was not stopped by any of them.
	out, _, err = zmLine("--config", "acme-office", "state", "show")
	require.NoError(t, err)
	assert.NotContains(t, out, `"stopped"`)

	_, errOut, err = zmLine("acme", "office", "alex", "lss")
	require.Error(t, err)
	assert.Contains(t, errOut, "unknown command \"lss\"")
	assert.Contains(t, errOut, "\tls\n")
}

// Each command a role after a name goes to takes one there: as the first argument its Use names, after a node/crew
// that may come first, or as a --role flag.
func TestRoleTakersTakeARole(t *testing.T) {
	root := NewRoot(io.Discard, io.Discard)

	for path, take := range roleTakers {
		c := root
		for _, w := range strings.Fields(path) {
			c = subcommand(c, w)
			require.NotNil(t, c, "%s is no command", path)
		}

		require.Equal(t, path, commandPath(c))

		switch take {
		case roleArg:
			_, use, _ := strings.Cut(c.Use, " ")
			use = strings.TrimPrefix(use, "[<node>/<crew>] ")
			assert.True(t, strings.HasPrefix(use, "<role>") || strings.HasPrefix(use, "[role") || strings.HasPrefix(use, "[<role>"),
				"%s: %q takes no role first", path, c.Use)
		case roleFlag:
			assert.NotNil(t, c.Flags().Lookup("role"), "%s has no --role", path)
		default:
			t.Errorf("%s: take %d", path, take)
		}
	}
}

// zmina --help begins with the names to type, but one a command shadows; doctor warns of that one.
func TestNamesInHelpAndDoctor(t *testing.T) {
	nameWorld(t)

	out, _, err := zmLine("--help")
	require.NoError(t, err)
	assert.Contains(t, out, "\n\nNames to type, zmina <name> [<crew>] [<role> | <command>]: acme (lab, office) · solo\n\n")

	out, _, _ = zmLine("--config", "solo", "doctor")
	assert.Contains(t, out, "warn  names     peek is a command: zmina peek runs it, never organization or crew peek\n")
}

// ~/.zmina/crew.yaml and ~/.zmina/default/crew.yaml are both crew default: a name runs in neither, and doctor says so.
func TestNameOfTwoCrewsRunsInNeither(t *testing.T) {
	nameWorld(t)

	home := os.Getenv("HOME")
	primary := filepath.Join(home, ".zmina", "crew.yaml")
	second := filepath.Join(home, ".zmina", "default", "crew.yaml")

	for _, path := range []string{primary, second} {
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte("namespace: "+filepath.Join(home, "ns")+"\ndir: "+home+
			"\nclaude: /usr/bin/true\nremote_control: false\nroles:\n  dispatcher:\n    boot: hello\n"), 0o600))
	}

	_, _, err := zmLine("default", "todo", "add", "check the invoices", "--title", "invoices")
	require.ErrorContains(t, err, "two crews are named default here, "+primary+" and "+second+": name one with --crew <file>")

	for _, path := range []string{primary, second} {
		out, _, err := zmLine("--crew", path, "todo", "ls")
		require.NoError(t, err)
		assert.NotContains(t, out, "invoices", path)
	}

	out, _, _ := zmLine("--crew", primary, "doctor")
	assert.Contains(t, out, "warn  names     two crews are named default, "+primary+" and "+second+": zmina default runs in neither\n")
}

// A name with no command attaches: to the role named, else the crew's dispatcher, on the node the crew places it. A
// role placed here is this crew's attach; one placed on another node, and a crew on another node, go to attach
// <node>/<crew>, which asks that node over its address.
func TestNameAttachesByPlacement(t *testing.T) {
	nameWorld(t)

	home := os.Getenv("HOME")
	office := filepath.Join(home, ".zmina", "acme-office", "crew.yaml")
	require.NoError(t, os.WriteFile(office, []byte("name: acme-office\nnamespace: "+filepath.Join(home, "ns")+"\ndir: "+home+
		"\nclaude: /usr/bin/true\nremote_control: false\nhome: alpha\nnodes:\n  alpha: {}\n  beta: {}\nroles:\n"+
		"  dispatcher:\n    boot: hello\n  alex: {place: beta}\n  sam: {}\n"), 0o600))

	for _, c := range []struct{ line, want []string }{
		{[]string{"acme", "office"}, []string{"--config", "acme-office", "attach", "dispatcher"}},
		{[]string{"acme", "office", "sam"}, []string{"--config", "acme-office", "attach", "sam"}},
		{[]string{"acme", "office", "alex"}, []string{"attach", "beta/acme-office", "alex"}},
		{[]string{"acme", "office", "alex#2"}, []string{"attach", "beta/acme-office", "alex#2"}},
		{[]string{"acme", "office", "alex", "attach"}, []string{"attach", "beta/acme-office", "alex"}},
		{[]string{"acme", "office", "sam", "attach"}, []string{"--config", "acme-office", "attach", "sam"}},
		{[]string{"acme", "alex"}, []string{"--config", "acme", "attach", "alex"}},
		{[]string{"acme", "dispatcher"}, []string{"--config", "acme", "attach", "dispatcher"}},
		{[]string{"solo", "alex"}, []string{"--config", "solo", "attach", "alex"}},
		{[]string{"acme", "lab"}, []string{"attach", "beta/acme-lab", "--dispatcher"}},
		{[]string{"acme", "lab", "kim"}, []string{"attach", "beta/acme-lab", "kim"}},
	} {
		line, err := byName(NewRoot(io.Discard, io.Discard), c.line)
		require.NoError(t, err, "%v", c.line)
		assert.Equal(t, c.want, line, "%v", c.line)
	}

	_, _, err := zmLine("acme", "office", "nobody")
	require.ErrorContains(t, err, "acme-office has no role \"nobody\"")

	// Node beta is a fake address: it says its crews and logs every call. With no terminal the line stops before
	// attaching, naming the command to run in one; at a terminal it reaches beta's zmina, which picks the dispatcher.
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	far := filepath.Join(dir, "beta")
	require.NoError(t, os.WriteFile(far, []byte("#!/bin/sh\necho \"$*\" >> "+calls+"\n"+
		"echo '{\"name\":\"beta\",\"crews\":[\"acme-lab\",\"acme-office\"]}'\n"), 0o700))

	_, _, err = zm(t, office, "node", "peer", "add", "beta", "--cmd", far)
	require.NoError(t, err)

	for _, c := range []struct {
		line        []string
		run, called string
	}{
		{[]string{"acme", "lab"}, "zmina attach beta/acme-lab --dispatcher=true", "--config acme-lab attach --dispatcher=true"},
		{[]string{"acme", "lab", "kim"}, "zmina attach beta/acme-lab kim", "--config acme-lab attach kim"},
		{[]string{"acme", "office", "alex"}, "zmina attach beta/acme-office alex", "--config acme-office attach alex"},
	} {
		_ = os.Remove(calls)

		_, _, err = zmLine(c.line...)
		require.ErrorContains(t, err, "no terminal here; run it in one: "+c.run, "%v", c.line)

		asked, err := os.ReadFile(calls)
		require.NoError(t, err)
		assert.Equal(t, "node ls --json\n", string(asked), "%v", c.line)

		ptmx, tty, err := pty.Open()
		require.NoError(t, err)

		stdin := os.Stdin
		os.Stdin = tty

		_ = os.Remove(calls)
		_, _, err = zmLine(c.line...)

		os.Stdin = stdin
		_, _ = tty.Close(), ptmx.Close()

		require.NoError(t, err, "%v", c.line)

		asked, err = os.ReadFile(calls)
		require.NoError(t, err)
		assert.Equal(t, "node ls --json\n"+c.called+"\n", string(asked), "%v", c.line)
	}
}

// attach --dispatcher is the crew's dispatcher by the crew's own file, never a role that is only called dispatcher.
func TestAttachDispatcherIsTheCrewsOwn(t *testing.T) {
	file := testCrew(t, "  lead: {}\n  alex: {}\n")
	raw, err := os.ReadFile(file)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file, []byte("dispatcher: lead\n"+string(raw)), 0o600))

	input, output, err := os.Pipe()
	require.NoError(t, err)

	stdin := os.Stdin
	os.Stdin = input

	t.Cleanup(func() { os.Stdin = stdin; _, _ = input.Close(), output.Close() })

	_, _, err = zm(t, file, "attach", "--dispatcher")
	require.ErrorContains(t, err, "no terminal here; run it in one: 'zmina' '--crew' "+txt.QuoteArg(file)+" 'attach' 'lead'")

	_, _, err = zm(t, file, "attach", "alex", "--dispatcher")
	require.ErrorContains(t, err, "attach --dispatcher takes no role")

}

// The main crew's call word names it as default does: zmina hq ls is zmina --crew ~/.zmina/crew.yaml ls, default still
// works, and the help's names line shows hq, not default. A crew ~/.zmina/hq/ beside it makes hq name two crews; a call
// word that is a command, and another node's crew of that name, are doctor's lines.
func TestNameOfTheMainCrewByItsCallWord(t *testing.T) {
	nameWorld(t)

	home := os.Getenv("HOME")
	primary := filepath.Join(home, ".zmina", "crew.yaml")
	body := func(call string) []byte {
		return []byte("call: " + call + "\nnamespace: " + filepath.Join(home, "ns") + "\ndir: " + home +
			"\nclaude: /usr/bin/true\nremote_control: false\nroles:\n  dispatcher:\n    boot: hello\n  sam: {}\n")
	}
	require.NoError(t, os.WriteFile(primary, body("hq"), 0o600))

	_, _, err := zmLine("hq", "todo", "add", "check the invoices", "--title", "invoices")
	require.NoError(t, err)

	want, _, err := zmLine("--crew", primary, "todo", "ls")
	require.NoError(t, err)
	assert.Contains(t, want, "invoices")

	for _, line := range [][]string{{"hq", "todo", "ls"}, {"default", "todo", "ls"}} {
		out, _, err := zmLine(line...)
		require.NoError(t, err, "%v", line)
		assert.Equal(t, want, out, "%v", line)
	}

	for _, c := range []struct{ line, want []string }{
		{[]string{"hq", "ls"}, []string{"--crew", primary, "ls"}},
		{[]string{"default", "ls"}, []string{"--crew", primary, "ls"}},
		{[]string{"hq"}, []string{"org", "overview", "hq"}},
		{[]string{"hq", "dispatcher"}, []string{"--crew", primary, "attach", "dispatcher"}},
		{[]string{"hq", "sam"}, []string{"--crew", primary, "attach", "sam"}},
	} {
		line, err := byName(NewRoot(io.Discard, io.Discard), c.line)
		require.NoError(t, err, "%v", c.line)
		assert.Equal(t, c.want, line, "%v", c.line)
	}

	out, _, err := zmLine("hq")
	require.NoError(t, err)
	assert.Contains(t, out, "crew hq, in no organization\n")

	out, _, err = zmLine("--help")
	require.NoError(t, err)
	assert.Contains(t, out, "\n\nNames to type, zmina <name> [<crew>] [<role> | <command>]: acme (lab, office) · hq · solo\n\n")

	out, _, _ = zmLine("--crew", primary, "doctor")
	assert.NotContains(t, out, "zmina default")
	assert.NotContains(t, out, "here is the main crew")

	// Another node runs a crew hq: one line, no warning.
	me, err := mesh.Open(localnode.MeshDir())
	require.NoError(t, err)
	require.NoError(t, me.UpdatePeers(func(ps []mesh.Peer) []mesh.Peer {
		return append(ps, mesh.Peer{Name: "node1", Crews: []mesh.CrewHealth{{Crew: "hq"}}})
	}))

	out, _, _ = zmLine("--crew", primary, "doctor")
	assert.Contains(t, out, "ok    names     hq here is the main crew; node1's is node1/hq\n")

	// A role the main crew places on another node is that node's copy of the crew, which it knows as default, never as this
	// node's call word; a role named as a command is one warning, under the call word, not again under default.
	require.NoError(t, os.WriteFile(primary, []byte("call: hq\nnamespace: "+filepath.Join(home, "ns")+"\ndir: "+home+
		"\nclaude: /usr/bin/true\nremote_control: false\nhome: alpha\nnodes:\n  alpha: {}\n  beta: {}\nroles:\n"+
		"  dispatcher:\n    boot: hello\n  alex: {place: beta}\n  peek: {}\n"), 0o600))

	far, err := byName(NewRoot(io.Discard, io.Discard), []string{"hq", "alex"})
	require.NoError(t, err)
	assert.Equal(t, []string{"attach", "beta/default", "alex"}, far)

	out, _, _ = zmLine("--crew", primary, "doctor")
	assert.Equal(t, 1, strings.Count(out, "role peek of crew"), out)
	assert.Contains(t, out, "warn  names     role peek of crew hq is a command: zmina hq peek runs the command\n")

	require.NoError(t, os.WriteFile(primary, body("hq"), 0o600))

	// A crew ~/.zmina/hq/ beside the call word: hq names two crews and runs in neither.
	second := filepath.Join(home, ".zmina", "hq", "crew.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(second), 0o700))
	require.NoError(t, os.WriteFile(second, []byte("name: hq\nnamespace: "+filepath.Join(home, "ns")+"\ndir: "+home+
		"\nclaude: /usr/bin/true\nremote_control: false\nroles:\n  dispatcher:\n    boot: hello\n"), 0o600))

	_, _, err = zmLine("hq", "ls")
	require.ErrorContains(t, err, "two crews are named hq here, "+second+" and "+primary+": name one with --crew <file>")

	out, _, _ = zmLine("--crew", primary, "doctor")
	assert.Contains(t, out, "warn  names     two crews are named hq, "+second+" and "+primary+": zmina hq runs in neither\n")

	_, _, err = zmLine("default", "ls")
	require.NoError(t, err)

	require.NoError(t, os.RemoveAll(filepath.Dir(second)))

	// A call word that is a command: the command wins, doctor warns.
	require.NoError(t, os.WriteFile(primary, body("log"), 0o600))

	line, err := byName(NewRoot(io.Discard, io.Discard), []string{"log"})
	require.NoError(t, err)
	assert.Equal(t, []string{"log"}, line)

	out, _, _ = zmLine("--crew", primary, "doctor")
	assert.Contains(t, out, "warn  names     call word log of the main crew is a command: zmina log runs the command; zmina default names the crew\n")
}

// A member crew that is not here and that its organization binds to no node is refused as that, never as one on an empty
// list of nodes.
func TestNameAttachOfACrewBoundToNoNode(t *testing.T) {
	n := crewname.Index{Orgs: []org.Declaration{{Name: "acme", Crews: map[string]org.Crew{"acme": {Nodes: []string{"alpha"}}, "acme-lab": {}}}}}

	_, err := n.AttachLine(map[string][]string{}, crewname.Hit{Org: "acme", Crew: "acme-lab"})
	require.EqualError(t, err, "crew acme-lab of organization acme is not on this node, and the organization binds it to no node")
}
