package imgpaste

import (
	"context"
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	begin = "\x1b[200~"
	end   = "\x1b[201~"
)

// fake is an Upload that records what it was asked for and answers with a path under /far.
type fake struct {
	paths []string
	datas [][]byte
	err   error
}

func (f *fake) upload(_ context.Context, path string, data []byte) (string, error) {
	f.paths = append(f.paths, path)
	f.datas = append(f.datas, data)
	if f.err != nil {
		return "", f.err
	}

	return "/far/" + filepath.Base(path), nil
}

// world is a pasting terminal in a temp dir: the root images may be sent from, an image in it, and a rewriter over a fake
// upload.
type world struct {
	t      *testing.T
	root   string
	other  string
	up     *fake
	failed []string
	r      *Rewriter
}

func newWorld(t *testing.T) *world {
	t.Helper()

	// The temp dir may sit behind a link (macOS /var): the roots and the paths pasted are compared by their real names.
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)

	w := &world{t: t, root: filepath.Join(base, "T"), other: filepath.Join(base, "elsewhere"), up: &fake{}}
	require.NoError(t, os.MkdirAll(w.root, 0o700))
	require.NoError(t, os.MkdirAll(w.other, 0o700))

	w.fresh()

	return w
}

// fresh is a new rewriter over the world: nothing kept back, nothing sent yet.
func (w *world) fresh() {
	w.r = New(Options{
		Upload:   w.up.upload,
		Roots:    []string{w.root},
		Home:     filepath.Dir(w.root),
		MaxBytes: 1 << 20,
		MaxPaste: 4096,
		Failed:   func(path string, err error) { w.failed = append(w.failed, filepath.Base(path)+": "+err.Error()) },
	})
}

// image writes a file of the given size into dir and returns its path. What is in it is made from its name, so two
// images of a world are the same image only when they are given the same name.
func (w *world) image(dir, name string, size int) string {
	w.t.Helper()

	path := filepath.Join(dir, name)
	data := make([]byte, size)

	for i := range data {
		data[i] = name[i%len(name)]
	}

	require.NoError(w.t, os.WriteFile(path, data, 0o600))

	return path
}

// feed puts the chunks through the rewriter and then waits out what it held, as the terminal loop does.
func (w *world) feed(chunks ...string) string {
	var out []byte

	for _, c := range chunks {
		out = append(out, w.r.Feed(context.Background(), []byte(c))...)
	}

	return string(append(out, w.r.Flush()...))
}

func TestBracketedPastePathIsRewritten(t *testing.T) {
	w := newWorld(t)
	png := w.image(w.root, "clipboard-2026-12-16-125823-ab12cd34.png", 100)

	got := w.feed("hi " + begin + Quote(png) + end + " there")

	assert.Equal(t, "hi "+begin+"/far/clipboard-2026-12-16-125823-ab12cd34.png"+end+" there", got)
	assert.Equal(t, []string{png}, w.up.paths)
	assert.Empty(t, w.failed)
}

// The same bytes come out however the terminal's writes are cut into reads: a mark or a path split between two reads
// changes nothing.
func TestEveryCutOfAPasteGivesTheSameOutput(t *testing.T) {
	// The input names the file of the world it is for.
	input := func(w *world) string {
		png := w.image(w.root, "a b.png", 10)

		return "x" + begin + "see " + Quote(png) + " and /etc/hosts" + end + "\x1b[A" + begin + "plain" + end + "y"
	}
	want := "x" + begin + "see /far/a\\ b.png and /etc/hosts" + end + "\x1b[A" + begin + "plain" + end + "y"

	w := newWorld(t)
	text := input(w)

	require.Equal(t, want, w.feed(text))

	for i := 0; i <= len(text); i++ {
		for j := i; j <= len(text); j++ {
			w.fresh()

			require.Equal(t, want, w.feed(text[:i], text[i:j], text[j:]), "cuts at %d and %d", i, j)
		}
	}
}

func TestEverythingElseIsByteForByte(t *testing.T) {
	rng := rand.New(rand.NewSource(1))

	for range 200 {
		w := newWorld(t)
		input := make([]byte, rng.Intn(300))

		for i := range input {
			// Mostly the bytes of keys and marks, so partial marks and escapes come up a lot.
			input[i] = "\x1b[20~01a/. \r\n\x00\xff"[rng.Intn(15)]
		}

		// No complete paste, so nothing may change whatever the cuts.
		text := string(input)
		for strings.Contains(text, begin) {
			text = strings.ReplaceAll(text, begin, "\x1b[2")
		}

		var chunks []string

		for rest := text; rest != ""; {
			n := min(len(rest), 1+rng.Intn(8))
			chunks = append(chunks, rest[:n])
			rest = rest[n:]
		}

		require.Equal(t, text, w.feed(chunks...), "%q", chunks)
		assert.Empty(t, w.up.paths)
	}
}

func TestTypingIsNotHeld(t *testing.T) {
	w := newWorld(t)

	for _, key := range []string{"a", " ", "/", "\r", "\x1b[A", "\x1b[1;5C", "\x03", "é", "/var/folders"} {
		assert.Equal(t, key, string(w.r.Feed(context.Background(), []byte(key))), "%q", key)
		assert.Zero(t, w.r.Hold(), "%q", key)
	}
}

// A lone Escape key is what a start of a mark looks like: it waits for the rest only up to MarkHold.
func TestLoneEscapeWaitsAndIsFlushed(t *testing.T) {
	w := newWorld(t)

	assert.Empty(t, w.r.Feed(context.Background(), []byte("\x1b")))
	assert.Equal(t, MarkHold, w.r.Hold())
	assert.Equal(t, "\x1b", string(w.r.Flush()))
	assert.Zero(t, w.r.Hold())
	assert.Empty(t, w.r.Flush())

	// More of a mark keeps it waiting; the rest of it makes the paste.
	assert.Empty(t, w.r.Feed(context.Background(), []byte("\x1b[20")))
	assert.Equal(t, MarkHold, w.r.Hold())
	assert.Empty(t, w.r.Feed(context.Background(), []byte("0~abc")))
	assert.Equal(t, PasteHold, w.r.Hold())
	assert.Equal(t, begin+"abc"+end, string(w.r.Feed(context.Background(), []byte(end))))
	assert.Zero(t, w.r.Hold())
}

func TestPathsThatAreNotSent(t *testing.T) {
	w := newWorld(t)
	inside := w.image(w.root, "in.png", 10)
	outside := w.image(w.other, "out.png", 10)
	text := w.image(w.root, "notes.txt", 10)
	empty := w.image(w.root, "empty.png", 0)
	link := filepath.Join(w.root, "link.png")
	require.NoError(t, os.Symlink(outside, link))

	for _, c := range []struct{ name, text string }{
		{"outside the roots", outside},
		{"a link out of the roots", link},
		{"no image", text},
		{"empty file", empty},
		{"no file", filepath.Join(w.root, "gone.png")},
		{"relative", "in.png"},
		{"a url", "https://example.com/" + inside},
		{"glued to text", "see:" + inside},
		{"not a whole word", inside + ".bak"},
		{"an unclosed quote", "'" + inside},
	} {
		in := begin + c.text + end

		assert.Equal(t, in, w.feed(in), c.name)
	}

	assert.Empty(t, w.up.paths)
	assert.Empty(t, w.failed, "a path that is no image of ours is not a failure")
}

func TestHowAPathIsWritten(t *testing.T) {
	name := "Screenshot 2026-12-16 at 1.23.45\u202fPM (2).png"

	for label, spell := range map[string]func(path string) string{
		"escaped":       Quote,
		"single quoted": func(path string) string { return "'" + path + "'" },
		"double quoted": func(path string) string { return `"` + path + `"` },
		"tilde":         func(path string) string { return "~/T/" + Quote(filepath.Base(path)) },
	} {
		w := newWorld(t)
		path := w.image(w.root, name, 10)

		got := w.feed(begin + spell(path) + end)

		assert.Equal(t, begin+Quote("/far/"+name)+end, got, label)
		assert.Equal(t, []string{path}, w.up.paths, label)
	}

	// Several in one paste, one of them twice: every one is replaced, the file goes once.
	w := newWorld(t)
	spaced := w.image(w.root, name, 10)
	plain := w.image(w.root, "plain.PNG", 10)

	got := w.feed(begin + plain + " " + Quote(spaced) + "\n" + plain + end)

	assert.Equal(t, begin+"/far/plain.PNG /far/Screenshot\\ 2026-12-16\\ at\\ 1.23.45\u202fPM\\ \\(2\\).png\n/far/plain.PNG"+end, got)
	assert.Equal(t, []string{plain, spaced}, w.up.paths)
}

func TestUnbracketedPathInOneRead(t *testing.T) {
	w := newWorld(t)
	png := w.image(w.root, "x.png", 10)

	assert.Equal(t, "look /far/x.png now", w.feed("look "+Quote(png)+" now"))
}

// A file that did not change is not sent again, one that did is.
func TestSameFileIsSentOnce(t *testing.T) {
	w := newWorld(t)
	png := w.image(w.root, "x.png", 10)

	assert.Equal(t, "/far/x.png", w.feed(png))
	assert.Equal(t, "/far/x.png", w.feed(png))
	assert.Len(t, w.up.paths, 1)

	require.NoError(t, os.WriteFile(png, make([]byte, 11), 0o600))
	assert.Equal(t, "/far/x.png", w.feed(png))
	assert.Len(t, w.up.paths, 2)
}

// A file is the image it holds, not its name, size and time: one replaced by another of the same size, its time put
// back, is sent again, and what is sent is what was read.
func TestReplacedFileOfTheSameSizeAndTimeIsSentAgain(t *testing.T) {
	w := newWorld(t)
	png := w.image(w.root, "x.png", 10)

	info, err := os.Stat(png)
	require.NoError(t, err)

	assert.Equal(t, "/far/x.png", w.feed(png))
	require.Len(t, w.up.paths, 1)

	replacement := []byte("0123456789")
	require.NoError(t, os.WriteFile(png, replacement, 0o600))
	require.NoError(t, os.Chtimes(png, info.ModTime(), info.ModTime()))

	again, err := os.Stat(png)
	require.NoError(t, err)
	require.Equal(t, info.Size(), again.Size())
	require.True(t, info.ModTime().Equal(again.ModTime()), "the premise: same size, same time, other bytes")

	assert.Equal(t, "/far/x.png", w.feed(png))
	require.Len(t, w.up.paths, 2, "the replacement is not taken for the first image")
	assert.Equal(t, replacement, w.up.datas[1])

	// The same bytes under another name are the same image: sent once, whatever file they are read from.
	copied := filepath.Join(w.root, "copy.png")
	require.NoError(t, os.WriteFile(copied, replacement, 0o600))

	assert.Equal(t, "/far/x.png", w.feed(copied))
	assert.Len(t, w.up.paths, 2)

	// Another kind of file with the same bytes is another image: the other node names it by both.
	jpg := filepath.Join(w.root, "copy.jpg")
	require.NoError(t, os.WriteFile(jpg, replacement, 0o600))

	assert.Equal(t, "/far/copy.jpg", w.feed(jpg))
	assert.Len(t, w.up.paths, 3)
}

// What cannot be sent goes as typed, the paste whole, and is told.
func TestFailureForwardsTheTextAsTyped(t *testing.T) {
	w := newWorld(t)
	png := w.image(w.root, "x.png", 10)
	big := w.image(w.root, "big.png", 2<<20)
	in := begin + png + " " + big + end

	w.up.err = errors.New("no route to node-b")

	assert.Equal(t, in, w.feed(in))
	assert.Equal(t, []string{
		"x.png: no route to node-b",
		"big.png: image is 2.0 MiB, over the limit of 1.0 MiB",
	}, w.failed)
	assert.Equal(t, []string{png}, w.up.paths, "the big one is not even offered")

	// One that fails does not keep the next from going.
	w.failed, w.up.err = nil, nil
	assert.Equal(t, begin+"/far/x.png "+big+end, w.feed(in))
	assert.Equal(t, []string{"big.png: image is 2.0 MiB, over the limit of 1.0 MiB"}, w.failed)
}

func TestNoMoreThanEightImagesAPaste(t *testing.T) {
	w := newWorld(t)

	var in, want []string

	for i := range 10 {
		name := string(rune('a'+i)) + ".png"
		in = append(in, w.image(w.root, name, 10))
		want = append(want, "/far/"+name)
	}

	got := strings.Fields(w.feed(strings.Join(in, " ")))

	assert.Equal(t, append(want[:8:8], in[8:]...), got)
}

// An upload that fails still takes one of the eight: twelve copies of a path are eight tries at most, not twelve, and the
// rest of the paste goes on as typed.
func TestFailingUploadsAreCountedAgainstThePasteToo(t *testing.T) {
	w := newWorld(t)
	png := w.image(w.root, "x.png", 10)
	in := begin + strings.TrimSpace(strings.Repeat(png+" ", 12)) + end

	w.up.err = errors.New("no route to node-b")

	assert.Equal(t, in, w.feed(in))
	assert.Len(t, w.up.paths, maxPerText)
	assert.Len(t, w.failed, maxPerText)

	// What is not read as an image path does not take one.
	w.up.paths, w.failed, w.up.err = nil, nil, nil
	gone := filepath.Join(w.root, "gone.png")
	in = begin + strings.Repeat(gone+" ", 12) + png + end

	assert.Equal(t, begin+strings.Repeat(gone+" ", 12)+"/far/x.png"+end, w.feed(in))
	assert.Len(t, w.up.paths, 1)
}

func TestTooLongPasteGoesOnAsItWas(t *testing.T) {
	w := newWorld(t)
	png := w.image(w.root, "x.png", 10)
	long := strings.Repeat("l", 5000)

	var out string

	// The body outgrows MaxPaste before its end comes: out it goes, mark and all, and the end mark that follows in
	// two pieces (one byte of it already sent) is found.
	out += string(w.r.Feed(context.Background(), []byte(begin+long)))
	assert.Equal(t, begin+long, out)
	assert.Zero(t, w.r.Hold())

	out += string(w.r.Feed(context.Background(), []byte("more\x1b[2")))
	out += string(w.r.Feed(context.Background(), []byte("01~"+png)))

	assert.Equal(t, begin+long+"more\x1b[201~/far/x.png", out, "after the end the text is read as typed again")
}

// The limit holds for a paste whose end comes in the read that brought its start, or in the one that brings it over the
// limit, as it does for one whose end is late: the body goes on as it was, and what is typed after its end is read as usual.
func TestOversizedPasteWithItsEndInHandGoesOnAsItWas(t *testing.T) {
	w := newWorld(t)
	inside := w.image(w.root, "in.png", 10)
	after := w.image(w.root, "after.png", 10)
	body := strings.Repeat("l", 4095) + " " + Quote(inside)
	in := begin + body + end + " " + Quote(after)
	want := begin + body + end + " /far/after.png"

	// One write: the opening mark, the body over MaxPaste and the closing mark together.
	assert.Equal(t, want, w.feed(in))

	// The end comes with the read that takes the body over the limit.
	w.fresh()
	assert.Equal(t, want, w.feed(begin+body[:4000], body[4000:]+end+" "+Quote(after)))

	// A body at the limit is still read.
	w.fresh()

	exact := strings.Repeat("l", 4096-1-len(Quote(inside))) + " " + Quote(inside)
	require.Len(t, exact, 4096)
	assert.Equal(t, begin+strings.Repeat("l", 4096-1-len(Quote(inside)))+" /far/in.png"+end, w.feed(begin+exact+end))

	assert.Equal(t, []string{after, after, inside}, w.up.paths[:3], "only what is read is sent")
	assert.Len(t, w.up.paths, 3)
}

func TestPasteThatNeverEndsGoesOnAfterItsHold(t *testing.T) {
	w := newWorld(t)
	png := w.image(w.root, "x.png", 10)

	assert.Empty(t, w.r.Feed(context.Background(), []byte(begin+png)))
	assert.Equal(t, PasteHold, w.r.Hold())

	// The hold ran out: the paste goes on as it was, nothing sent.
	assert.Equal(t, begin+png, string(w.r.Flush()))
	assert.Zero(t, w.r.Hold())
	assert.Empty(t, w.up.paths)

	// Its end, late, goes through and the next paste is read again.
	assert.Equal(t, end, string(w.r.Feed(context.Background(), []byte(end))))
	assert.Equal(t, begin+"/far/x.png"+end, string(w.r.Feed(context.Background(), []byte(begin+png+end))))
}

func TestHomeAndRoots(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(home, "Desktop"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(home, "Pictures"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(home, "Documents"), 0o700))

	up := &fake{}
	r := New(Options{Upload: up.upload, Roots: []string{filepath.Join(home, "Desktop"), filepath.Join(home, "Pictures")}, Home: home})

	assert.Subset(t, DefaultRoots(home), []string{filepath.Join(home, "Desktop"), filepath.Join(home, "Pictures")})

	for dir, sent := range map[string]bool{"Desktop": true, "Pictures": true, "Documents": false} {
		path := filepath.Join(home, dir, "Screen Shot.png")
		require.NoError(t, os.WriteFile(path, []byte("x"), 0o600))

		got := string(r.Feed(context.Background(), []byte(Quote(path)+" ~/"+dir+"/Screen\\ Shot.png")))

		if sent {
			assert.Equal(t, "/far/Screen\\ Shot.png /far/Screen\\ Shot.png", got, dir)
		} else {
			assert.Equal(t, Quote(path)+" ~/"+dir+"/Screen\\ Shot.png", got, dir)
		}
	}
}

func TestQuote(t *testing.T) {
	assert.Equal(t, "/a/b.png", Quote("/a/b.png"))
	assert.Equal(t, `/a/b\ \(1\)\ \$x.png`, Quote("/a/b (1) $x.png"))
	assert.Equal(t, "'/a/it'\\''s\nb.png'", Quote("/a/it's\nb.png"))
}

func TestScanPaths(t *testing.T) {
	for in, want := range map[string][]string{
		`/a/b.png`:                      {"/a/b.png"},
		`/a/b\ c.JPG /d/e.webp`:         {"/a/b c.JPG", "/d/e.webp"},
		`'/a/b c.gif'`:                  {"/a/b c.gif"},
		`"/a/b \"c\".jpeg"`:             {`/a/b "c".jpeg`},
		`~/p/q.png`:                     {"~/p/q.png"},
		"x\n/a/b.png\r\n/c.png":         {"/a/b.png", "/c.png"},
		`/a/b.png.txt /a/b.pdf rel.png`: nil,
		`"/a/b.png`:                     nil,
		`it's /a/b.png`:                 {"/a/b.png"},
	} {
		var got []string
		for _, w := range scanPaths([]byte(in)) {
			got = append(got, w.value)
		}

		assert.Equal(t, want, got, in)
	}
}
