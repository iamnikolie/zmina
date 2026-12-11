package transcript

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const sid = "0b9a2f4e-1c2d-4e5f-8a9b-0c1d2e3f4a5b"

// node is one side of a hop: its home, the role's working directory there, and the namespace.
type node struct{ home, dir, ns string }

func newNode(t *testing.T, name string) node {
	t.Helper()

	home := filepath.Join(RealDir(t.TempDir()), name)

	return node{home: home, dir: filepath.Join(home, "work", "acme"), ns: filepath.Join(home, ".claude-"+name)}
}

func (n node) proj(t *testing.T) string {
	t.Helper()

	p, err := ProjectDir(n.ns, n.dir)
	require.NoError(t, err)

	return p
}

// line is one transcript line as Claude Code writes it: cwd at the top level, with the rest given.
func line(t *testing.T, cwd string, rest map[string]any) string {
	t.Helper()

	m := map[string]any{"type": "assistant", "sessionId": sid}
	for k, v := range rest {
		m[k] = v
	}

	if cwd != "" {
		m["cwd"] = cwd
	}

	raw, err := json.Marshal(m)
	require.NoError(t, err)

	return string(raw) + "\n"
}

func write(t *testing.T, p, body string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
	require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
}

// seed writes a conversation on n: the jsonl, a subagent's jsonl and its meta, a tool result, and a file of a workflow folder.
func seed(t *testing.T, n node, main string) {
	t.Helper()

	proj := n.proj(t)
	write(t, filepath.Join(proj, sid+".jsonl"), main)
	write(t, filepath.Join(proj, sid, "subagents", "agent-a1.jsonl"), line(t, n.dir, map[string]any{"isSidechain": true}))
	write(t, filepath.Join(proj, sid, "subagents", "agent-a1.meta.json"), `{"agentType":"Explore"}`)
	write(t, filepath.Join(proj, sid, "tool-results", "b1.txt"), "output of "+n.dir+"\n")
	write(t, filepath.Join(proj, sid, "subagents", "workflows", "wf_1", "agent-a2.jsonl"), line(t, n.dir, nil))
}

func read(t *testing.T, p string) string {
	t.Helper()

	raw, err := os.ReadFile(p)
	require.NoError(t, err)

	return string(raw)
}

// A conversation packed on one node and placed on another is there under the other's namespace, in the folder its working directory
// names, every file of it; the working directory each line records is the other node's, by the role's dir or by home; nothing else of
// a line changes, the old path inside a message or a thinking block included.
func TestPackAndPlaceMoveAConversationToAnotherNamespaceAndDir(t *testing.T) {
	a, b := newNode(t, "alpha"), newNode(t, "beta")

	thinking := line(t, a.dir, map[string]any{"message": map[string]any{"content": []any{
		map[string]any{"type": "thinking", "thinking": "look in " + a.dir + " first", "signature": "c2lnbmF0dXJl"}}}})
	other := filepath.Join(a.home, ".zmina", "worktrees", "acme-T-1")
	main := line(t, a.dir, map[string]any{"type": "user"}) + thinking + line(t, other, nil) + line(t, "/opt/elsewhere", nil) +
		`{"type":"summary","summary":"no cwd here"}` + "\n"
	seed(t, a, main)

	bundle, err := Pack(a.ns, a.dir, a.home, sid)
	require.NoError(t, err)
	assert.Equal(t, Sum(bundle.Data), bundle.Sum)

	placed, err := Place(b.ns, b.dir, b.home, bundle.Data, bundle.Sum, nil)
	require.NoError(t, err)

	proj := b.proj(t)
	assert.Equal(t, filepath.Join(proj, sid+".jsonl"), placed.Path)
	assert.Empty(t, placed.Aside)

	got := strings.Split(strings.TrimSuffix(read(t, placed.Path), "\n"), "\n")
	want := strings.Split(strings.TrimSuffix(main, "\n"), "\n")
	require.Len(t, got, len(want))

	cwds := []string{b.dir, b.dir, filepath.Join(b.home, ".zmina", "worktrees", "acme-T-1"), "/opt/elsewhere", ""}
	for i := range got {
		var m map[string]any
		require.NoError(t, json.Unmarshal([]byte(got[i]), &m))

		if cwds[i] == "" {
			assert.NotContains(t, m, "cwd")
		} else {
			assert.Equal(t, cwds[i], m["cwd"], "line %d", i)
		}

		// Everything but the cwd is the line as it was, byte for byte.
		assert.Equal(t, strings.Replace(want[i], `"cwd":"`+cwdOf(t, want[i])+`"`, `"cwd":"`+cwdOf(t, got[i])+`"`, 1), got[i])
	}

	assert.Contains(t, got[1], "look in "+a.dir+" first", "a thinking block is signed: its text never changes")

	assert.Contains(t, read(t, filepath.Join(proj, sid, "subagents", "agent-a1.jsonl")), `"cwd":"`+b.dir+`"`)
	assert.Contains(t, read(t, filepath.Join(proj, sid, "subagents", "workflows", "wf_1", "agent-a2.jsonl")), `"cwd":"`+b.dir+`"`)
	assert.JSONEq(t, `{"agentType":"Explore"}`, read(t, filepath.Join(proj, sid, "subagents", "agent-a1.meta.json")))
	assert.Equal(t, "output of "+a.dir+"\n", read(t, filepath.Join(proj, sid, "tool-results", "b1.txt")), "a tool's output is what it was")

	// The node it left keeps everything.
	assert.Equal(t, main, read(t, filepath.Join(a.proj(t), sid+".jsonl")))

	left, err := filepath.Glob(filepath.Join(proj, stagingPrefix+"*"))
	require.NoError(t, err)
	assert.Empty(t, left, "no staging folder is left")
}

func cwdOf(t *testing.T, l string) string {
	t.Helper()

	var m map[string]any
	require.NoError(t, json.Unmarshal([]byte(l), &m))

	s, _ := m["cwd"].(string)

	return s
}

// Placing the same bundle again gives the same files: a retry after a placing whose answer was lost is harmless.
func TestPlaceTwiceIsTheSame(t *testing.T) {
	a, b := newNode(t, "alpha"), newNode(t, "beta")
	seed(t, a, line(t, a.dir, nil))

	bundle, err := Pack(a.ns, a.dir, a.home, sid)
	require.NoError(t, err)

	first, err := Place(b.ns, b.dir, b.home, bundle.Data, bundle.Sum, nil)
	require.NoError(t, err)

	body := read(t, first.Path)

	again, err := Place(b.ns, b.dir, b.home, bundle.Data, bundle.Sum, nil)
	require.NoError(t, err)
	assert.Empty(t, again.Aside, "the copy held is the one that came: nothing to keep aside")
	assert.Equal(t, body, read(t, again.Path))

	_, err = os.Stat(filepath.Join(b.ns, "zmina-replaced"))
	assert.ErrorIs(t, err, os.ErrNotExist)
}

// The conversation comes back after a hop: what this node held is the start of what comes, so it is replaced and nothing is kept aside.
// One that does not go on from the copy held (it went on here too) keeps that copy aside, whole.
func TestPlaceKeepsAsideOnlyACopyTheConversationDoesNotGoOnFrom(t *testing.T) {
	a, b := newNode(t, "alpha"), newNode(t, "beta")

	first := line(t, a.dir, map[string]any{"n": 1})
	seed(t, a, first)

	out, err := Pack(a.ns, a.dir, a.home, sid)
	require.NoError(t, err)

	_, err = Place(b.ns, b.dir, b.home, out.Data, out.Sum, nil)
	require.NoError(t, err)

	// On beta it goes on; it comes back to alpha.
	bp := filepath.Join(b.proj(t), sid+".jsonl")
	write(t, bp, read(t, bp)+line(t, b.dir, map[string]any{"n": 2}))
	write(t, filepath.Join(b.proj(t), sid, "tool-results", "b2.txt"), "new\n")

	back, err := Pack(b.ns, b.dir, b.home, sid)
	require.NoError(t, err)

	placed, err := Place(a.ns, a.dir, a.home, back.Data, back.Sum, nil)
	require.NoError(t, err)
	assert.Empty(t, placed.Aside)
	assert.Equal(t, first+line(t, a.dir, map[string]any{"n": 2}), read(t, placed.Path), "the round trip gives alpha's own paths back")
	assert.Equal(t, "new\n", read(t, filepath.Join(a.proj(t), sid, "tool-results", "b2.txt")))

	// Now alpha's copy goes on by itself, and an older one from beta comes: alpha's is kept aside.
	mine := read(t, placed.Path) + line(t, a.dir, map[string]any{"n": 3})
	write(t, placed.Path, mine)

	diverged, err := Place(a.ns, a.dir, a.home, out.Data, out.Sum, nil)
	require.NoError(t, err)
	require.NotEmpty(t, diverged.Aside)
	assert.True(t, strings.HasPrefix(diverged.Aside, filepath.Join(a.ns, "zmina-replaced")+string(filepath.Separator)))
	assert.Equal(t, mine, read(t, filepath.Join(diverged.Aside, sid+".jsonl")))
	assert.Equal(t, "new\n", read(t, filepath.Join(diverged.Aside, sid, "tool-results", "b2.txt")))
	assert.Equal(t, first, read(t, diverged.Path))
}

// A conversation a claude of this namespace runs now is not placed under it.
func TestPlaceRefusesAConversationThatRunsHere(t *testing.T) {
	a, b := newNode(t, "alpha"), newNode(t, "beta")
	seed(t, a, line(t, a.dir, nil))

	bundle, err := Pack(a.ns, a.dir, a.home, sid)
	require.NoError(t, err)

	_, err = Place(b.ns, b.dir, b.home, bundle.Data, bundle.Sum, func(id string) bool { return id == sid })
	require.ErrorContains(t, err, "runs here now")

	_, err = os.Stat(filepath.Join(b.proj(t), sid+".jsonl"))
	assert.ErrorIs(t, err, os.ErrNotExist)
}

// A placing cut short leaves its staging folder; the next one clears it, and a staging folder is never a conversation.
func TestPlaceClearsWhatACutPlacingLeft(t *testing.T) {
	a, b := newNode(t, "alpha"), newNode(t, "beta")
	seed(t, a, line(t, a.dir, nil))

	cut := filepath.Join(b.proj(t), stagingPrefix+"123", "new", sid+".jsonl")
	write(t, cut, "half")

	bundle, err := Pack(a.ns, a.dir, a.home, sid)
	require.NoError(t, err)

	_, err = Place(b.ns, b.dir, b.home, bundle.Data, bundle.Sum, nil)
	require.NoError(t, err)

	_, err = os.Stat(filepath.Dir(filepath.Dir(cut)))
	assert.ErrorIs(t, err, os.ErrNotExist)
}

// A line being written as the conversation is packed does not travel half.
func TestPackCutsAHalfWrittenLine(t *testing.T) {
	a := newNode(t, "alpha")
	whole := line(t, a.dir, nil)
	seed(t, a, whole+`{"type":"assistant","cwd":"`)

	bundle, err := Pack(a.ns, a.dir, a.home, sid)
	require.NoError(t, err)

	_, files, err := Read(bundle.Data, bundle.Sum)
	require.NoError(t, err)
	assert.Equal(t, whole, string(files[sid+".jsonl"]))
}

// A conversation over Max is refused by its size, before it is read; so is one that is not there, and a dir Claude Code would name by a
// hash.
func TestPackRefuses(t *testing.T) {
	a := newNode(t, "alpha")
	seed(t, a, line(t, a.dir, nil))

	big := filepath.Join(a.proj(t), sid, "tool-results", "big.txt")
	f, err := os.Create(big)
	require.NoError(t, err)
	require.NoError(t, f.Truncate(Max))
	require.NoError(t, f.Close())

	_, err = Pack(a.ns, a.dir, a.home, sid)
	require.ErrorContains(t, err, "at most")

	_, err = Pack(a.ns, a.dir, a.home, "11111111-2222-3333-4444-555555555555")
	require.ErrorContains(t, err, "no conversation")

	_, err = Pack(a.ns, a.dir, a.home, "../x")
	require.ErrorContains(t, err, "letters, digits and dashes")

	_, err = Pack(a.ns, "/"+strings.Repeat("d", 201), a.home, sid)
	require.ErrorContains(t, err, "longer than")

	_, err = Pack(a.ns, "work/acme", a.home, sid)
	require.ErrorContains(t, err, "not an absolute path")
}

// A link in the conversation's folder is not followed and does not travel.
func TestPackLeavesLinksOut(t *testing.T) {
	a := newNode(t, "alpha")
	seed(t, a, line(t, a.dir, nil))

	secret := filepath.Join(a.home, "secret.txt")
	write(t, secret, "key")
	require.NoError(t, os.Symlink(secret, filepath.Join(a.proj(t), sid, "tool-results", "link.txt")))

	bundle, err := Pack(a.ns, a.dir, a.home, sid)
	require.NoError(t, err)

	_, files, err := Read(bundle.Data, bundle.Sum)
	require.NoError(t, err)
	assert.NotContains(t, files, sid+"/tool-results/link.txt")
	assert.Contains(t, files, sid+"/tool-results/b1.txt")
}

// tarOf is a bundle made by hand: the manifest, then the entries given.
func tarOf(t *testing.T, man Manifest, entries ...*tar.Header) []byte {
	t.Helper()

	var buf bytes.Buffer

	tw := tar.NewWriter(&buf)
	raw, err := json.Marshal(man)
	require.NoError(t, err)
	require.NoError(t, addEntry(tw, manifestName, raw))

	for _, h := range entries {
		require.NoError(t, tw.WriteHeader(h))

		if h.Typeflag == tar.TypeReg {
			_, err := tw.Write(make([]byte, h.Size))
			require.NoError(t, err)
		}
	}

	require.NoError(t, tw.Close())

	return buf.Bytes()
}

// What another node sends is data: a bundle whose sum does not match, a name that is no file of the conversation, a link, a name twice,
// a manifest that is not one, or no jsonl, is refused before a file is written.
func TestReadRefusesWhatIsNoConversation(t *testing.T) {
	man := Manifest{V: 1, Session: sid, Cwd: "/home/alex/work", Home: "/home/alex"}
	reg := func(name string) *tar.Header {
		return &tar.Header{Name: name, Typeflag: tar.TypeReg, Size: 1, Mode: 0o600}
	}
	ok := reg(sid + ".jsonl")

	cases := map[string]struct {
		data []byte
		want string
	}{
		"step up":      {tarOf(t, man, ok, reg(sid+"/../../x")), "no file of conversation"},
		"absolute":     {tarOf(t, man, ok, reg("/etc/passwd")), "no file of conversation"},
		"another id":   {tarOf(t, man, ok, reg("other/x")), "no file of conversation"},
		"bare folder":  {tarOf(t, man, ok, reg(sid)), "no file of conversation"},
		"dot":          {tarOf(t, man, ok, reg(sid+"/./x")), "no file of conversation"},
		"link":         {tarOf(t, man, ok, &tar.Header{Name: sid + "/l", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}), "not a regular file"},
		"twice":        {tarOf(t, man, ok, reg(sid+".jsonl")), "twice"},
		"no jsonl":     {tarOf(t, man, reg(sid+"/x")), "holds no"},
		"bad session":  {tarOf(t, Manifest{V: 1, Session: "../x", Cwd: "/a", Home: "/b"}, ok), "letters, digits and dashes"},
		"version":      {tarOf(t, Manifest{V: 2, Session: sid, Cwd: "/a", Home: "/b"}, ok), "version 2"},
		"relative cwd": {tarOf(t, Manifest{V: 1, Session: sid, Cwd: "a", Home: "/b"}, ok), "absolute"},
		"no manifest": {func() []byte {
			var b bytes.Buffer
			tw := tar.NewWriter(&b)
			_ = addEntry(tw, sid+".jsonl", nil)
			_ = tw.Close()
			return b.Bytes()
		}(), "manifest"},
		"not a tar": {[]byte("hello"), "manifest"},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, err := Read(c.data, Sum(c.data))
			require.Error(t, err)
			assert.Contains(t, err.Error(), c.want)

			b := newNode(t, "beta")
			_, err = Place(b.ns, b.dir, b.home, c.data, Sum(c.data), nil)
			require.Error(t, err)

			_, err = os.Stat(filepath.Join(b.ns, "projects"))
			assert.ErrorIs(t, err, os.ErrNotExist, "nothing is written")
		})
	}

	good := tarOf(t, man, ok)
	_, _, err := Read(good, Sum([]byte("other")))
	require.ErrorContains(t, err, "sha256")
}

// The rewrite moves only a top-level cwd, by whole path steps, and leaves every other byte of the line.
func TestRewriteMovesOnlyTheTopLevelCwd(t *testing.T) {
	rw := newRewriter(Prefix{From: "/home/alex/work", To: "/Users/alex/w"}, Prefix{From: "/home/alex", To: "/Users/alex"})

	cases := map[string]string{
		`{"cwd":"/home/alex/work","x":1}`:                                `{"cwd":"/Users/alex/w","x":1}`,
		`{"a":{"cwd":"/home/alex/work"},"cwd":"/home/alex/work/sub"}`:    `{"a":{"cwd":"/home/alex/work"},"cwd":"/Users/alex/w/sub"}`,
		`{"cwd" : "/home/alex/.zmina/wt", "b":[1,{"cwd":"/home/alex"}]}`: `{"cwd" : "/Users/alex/.zmina/wt", "b":[1,{"cwd":"/home/alex"}]}`,
		`{"cwd":"/home/alex/workshop"}`:                                  `{"cwd":"/Users/alex/workshop"}`,
		`{"cwd":"/opt/x"}`:                                               `{"cwd":"/opt/x"}`,
		`{"cwd":1}`:                                                      `{"cwd":1}`,
		`not json`:                                                       `not json`,
		`["cwd","/home/alex"]`:                                           `["cwd","/home/alex"]`,
		`{"x":"<a>&","cwd":"/home/alex"}`:                                `{"x":"<a>&","cwd":"/Users/alex"}`,
	}

	for in, want := range cases {
		assert.Equal(t, want, string(rw.line([]byte(in))), in)
	}

	assert.Equal(t, "{\"cwd\":\"/Users/alex\"}\n\n{\"cwd\":\"/Users/alex/w\"}",
		string(rw.jsonl([]byte("{\"cwd\":\"/home/alex\"}\n\n{\"cwd\":\"/home/alex/work\"}"))))

	assert.Empty(t, newRewriter(Prefix{From: "/a", To: "/a"}, Prefix{From: "/", To: "/b"}), "no prefix that moves nothing, or everything")
}

// A working directory named through a link is the path claude sees, its links resolved: the conversation is found and placed under
// the project folder of that path, and its cwd is rewritten to it.
func TestPackAndPlaceResolveLinksOfTheDir(t *testing.T) {
	a, b := newNode(t, "alpha"), newNode(t, "beta")
	seed(t, a, line(t, a.dir, nil))

	require.NoError(t, os.MkdirAll(a.dir, 0o700))
	require.NoError(t, os.MkdirAll(b.dir, 0o700))

	linkA, linkB := filepath.Join(a.home, "link"), filepath.Join(b.home, "link")
	require.NoError(t, os.Symlink(a.dir, linkA))
	require.NoError(t, os.Symlink(b.dir, linkB))

	bundle, err := Pack(a.ns, linkA, a.home, sid)
	require.NoError(t, err, "the conversation is under the real path's folder")

	placed, err := Place(b.ns, linkB, b.home, bundle.Data, bundle.Sum, nil)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(b.proj(t), sid+".jsonl"), placed.Path)
	assert.Equal(t, b.dir, cwdOf(t, read(t, placed.Path)))
}
