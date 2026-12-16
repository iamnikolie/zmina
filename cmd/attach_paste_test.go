package cmd

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/iamnikolie/zmina/internal/chat"
	"github.com/iamnikolie/zmina/internal/imgpaste"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/term"
)

// tinyPNG is an image a screenshot could be.
func tinyPNG(t *testing.T) []byte {
	t.Helper()

	var b bytes.Buffer

	require.NoError(t, png.Encode(&b, image.NewGray(image.Rect(0, 0, 3, 3))))

	return b.Bytes()
}

// zmStdin is zm with stdin given to the command.
func zmStdin(t *testing.T, crewFile string, stdin []byte, args ...string) (string, string, error) {
	t.Helper()

	var out, errb bytes.Buffer

	root := NewRoot(&out, &errb)
	root.SetIn(bytes.NewReader(stdin))
	root.SetArgs(append([]string{"--crew", crewFile}, args...))
	err := root.Execute()

	return out.String(), errb.String(), err
}

// The far end of a pasted image: stored in the role's chat-files, named by its content, its path the one line printed.
func TestPastePutStoresTheImageForTheRole(t *testing.T) {
	file := testCrew(t, "  alex: {}\n")
	data := tinyPNG(t)

	out, _, err := zmStdin(t, file, data, "_paste-put", "alex", "--ext=png")
	require.NoError(t, err)

	path := strings.TrimSpace(out)
	assert.Regexp(t, regexp.MustCompile(`/chat-files/[0-9a-f]{64}/[0-9a-f]{64}/data\.png$`), path)
	assert.Equal(t, data, mustRead(t, path))
	assert.Contains(t, path, chat.Hash("alex"))

	// The same image again is the same file; the dispatcher has its own store.
	again, _, err := zmStdin(t, file, data, "_paste-put", "alex", "--ext=png")
	require.NoError(t, err)
	assert.Equal(t, out, again)

	lead, _, err := zmStdin(t, file, data, "_paste-put", "--dispatcher", "--ext=png")
	require.NoError(t, err)
	assert.Contains(t, lead, chat.Hash("dispatcher"))
	assert.NotEqual(t, out, lead)

	// It is a file of the store Chat's attachments are in, found by its ID, and named as an attach's.
	id := filepath.Base(filepath.Dir(path))
	store := chat.FileStore{Dir: filepath.Dir(filepath.Dir(filepath.Dir(path))), Role: "alex"}
	meta, _, err := store.Get(id)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(meta.Name, chat.PastePrefix), meta.Name)
	assert.True(t, store.Pasted(id), "marked as pasted: that, not its name, is what the weekly tidy-up goes by")
}

func TestPastePutRefuses(t *testing.T) {
	file := testCrew(t, "  alex: {}\n")
	data := tinyPNG(t)

	for _, c := range []struct {
		name  string
		stdin []byte
		args  []string
		want  string
	}{
		{"text for an image", []byte("hello, this is no image"), []string{"alex", "--ext=png"}, "no image"},
		{"nothing", nil, []string{"alex", "--ext=png"}, "no image came"},
		{"too big", append(data, make([]byte, chat.MaxFileBytes)...), []string{"alex", "--ext=png"}, "over 8 MiB"},
		{"a kind that is not carried", data, []string{"alex", "--ext=svg"}, "not one attach carries"},
		{"no kind", data, []string{"alex"}, "not one attach carries"},
		{"no such role", data, []string{"nobody", "--ext=png"}, "nobody"},
		{"no role", data, []string{"--ext=png"}, "takes a role, or --dispatcher"},
		{"both", data, []string{"alex", "--dispatcher", "--ext=png"}, "takes a role, or --dispatcher"},
	} {
		out, _, err := zmStdin(t, file, c.stdin, append([]string{"_paste-put"}, c.args...)...)

		require.ErrorContains(t, err, c.want, c.name)
		assert.Empty(t, out, c.name)
	}

	// None of them stored anything.
	assert.NoDirExists(t, filepath.Join(filepath.Dir(file), "chat-files"))
}

// The weekly tidy-up removes what _paste-put stored, and not what Chat keeps under a name that starts alike.
func TestPastePutTidiesOnlyWhatItStored(t *testing.T) {
	file := testCrew(t, "  alex: {}\n")
	data := tinyPNG(t)

	out, _, err := zmStdin(t, file, data, "_paste-put", "alex", "--ext=png")
	require.NoError(t, err)

	pasted := filepath.Dir(strings.TrimSpace(out))
	store := chat.FileStore{Dir: filepath.Dir(filepath.Dir(pasted)), Role: "alex"}

	// An upload of Chat's under a name a pasted image's could have.
	kept, err := store.Put(chat.Upload{ID: "abcdefab-1234-1234-1234-123456789abc", Name: "paste-notes.txt", Data: []byte("notes")})
	require.NoError(t, err)

	_, keptPath, err := store.Get(kept.ID)
	require.NoError(t, err)

	keptDir := filepath.Dir(keptPath)
	then := time.Now().Add(-8 * 24 * time.Hour)

	for _, dir := range []string{pasted, keptDir} {
		require.NoError(t, os.Chtimes(dir, then, then))
	}

	// The next image tidies up first.
	other := append(bytes.Clone(data), 0)
	_, _, err = zmStdin(t, file, other, "_paste-put", "alex", "--ext=png")
	require.NoError(t, err)

	assert.NoDirExists(t, pasted, "an image pasted a week ago and more is removed")
	assert.DirExists(t, keptDir, "a file of Chat's is not")
}

func TestPastePutRefusesARolePlacedAway(t *testing.T) {
	nameWorld(t)

	home := os.Getenv("HOME")
	office := filepath.Join(home, ".zmina", "acme-office", "crew.yaml")
	require.NoError(t, os.WriteFile(office, []byte("name: acme-office\nnamespace: "+filepath.Join(home, "ns")+"\ndir: "+home+
		"\nclaude: /usr/bin/true\nremote_control: false\nhome: alpha\nnodes:\n  alpha: {}\n  beta: {}\nroles:\n"+
		"  dispatcher:\n    boot: hello\n  alex: {place: beta}\n  sam: {}\n"), 0o600))

	_, _, err := zmStdin(t, office, tinyPNG(t), "_paste-put", "alex", "--ext=png")
	require.ErrorContains(t, err, "alex runs on beta, not here")

	_, _, err = zmStdin(t, office, tinyPNG(t), "_paste-put", "sam", "--ext=png")
	require.NoError(t, err)
}

func TestFarPastePath(t *testing.T) {
	got, err := farPastePath("note from the far shell\n/srv/x/chat-files/h/i/data.png\n")
	require.NoError(t, err)
	assert.Equal(t, "/srv/x/chat-files/h/i/data.png", got)

	for _, out := range []string{"", "\n", "relative/data.png", "/a/\x1b[2Jb.png", "ok\n"} {
		_, err = farPastePath(out)
		assert.Error(t, err, "%q", out)
	}
}

func TestPasteExplainsWhyAnImageWasNotTaken(t *testing.T) {
	to := &pasteTarget{node: "node-b"}
	boom := errors.New("exit status 1")

	assert.EqualError(t, to.explain(boom, "Error: unknown command \"_paste-put\" for \"zmina\"\nRun 'zmina --help'"),
		"zmina on node-b is too old to take pasted images: update it there")
	assert.EqualError(t, to.explain(boom, "Error: image is over 8 MiB\n"), "image is over 8 MiB")
	assert.EqualError(t, to.explain(boom, ""), "exit status 1")
}

// syncBuffer is what a running command's output goes to while the test reads it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.b.String()
}

// A far node that answers for its crews, takes an image on _paste-put, and attaches a role that says what it was typed.
// With the file FAIL beside it an image is refused.
const farPasteNode = `#!/bin/sh
echo "$*" >> %[1]s/calls
case "$*" in
*"node ls"*) echo '{"name":"beta","crews":["acme-lab","acme-office"]}' ;;
*_paste-put*)
  if [ -f %[1]s/FAIL ]; then echo "Error: boom, the disk is full" >&2; exit 1; fi
  cat > %[1]s/got.png
  echo /srv/beta/chat-files/h/i/data.png ;;
*attach*) stty raw -echo; echo ready; read -r x; echo "got:$x" ;;
esac
`

const (
	begin = "\x1b[200~"
	end   = "\x1b[201~"
)

// attachPasting runs zmina attach beta/acme-office alex on a terminal of its own (a pty), types what is given there
// once the far role is up, and returns what the terminal showed, what zmina said on stderr, and what the far node saw.
func attachPasting(t *testing.T, fail bool, typed func(local string) string) (shown, said, calls string, got []byte) {
	t.Helper()

	nameWorld(t)

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "beta"), []byte(strings.ReplaceAll(farPasteNode, "%[1]s", dir)), 0o700))

	if fail {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "FAIL"), nil, 0o600))
	}

	home := os.Getenv("HOME")
	office := filepath.Join(home, ".zmina", "acme-office", "crew.yaml")

	_, _, err := zm(t, office, "node", "peer", "add", "beta", "--cmd", filepath.Join(dir, "beta"))
	require.NoError(t, err)

	desktop := filepath.Join(home, "Desktop")
	require.NoError(t, os.MkdirAll(desktop, 0o700))

	local := filepath.Join(desktop, "Screenshot 2026-12-16 at 12.58.23.png")
	require.NoError(t, os.WriteFile(local, tinyPNG(t), 0o600))

	typedSide, tty, err := pty.Open()
	require.NoError(t, err)

	t.Cleanup(func() { _, _ = tty.Close(), typedSide.Close() })

	before, err := term.GetState(int(tty.Fd()))
	require.NoError(t, err)

	var out, errb syncBuffer

	stdin := os.Stdin
	os.Stdin = tty

	t.Cleanup(func() { os.Stdin = stdin })

	done := make(chan error, 1)

	go func() { done <- runLine(NewRoot(&out, &errb), []string{"attach", "beta/acme-office", "alex"}) }()

	require.Eventually(t, func() bool { return strings.Contains(out.String(), "ready") }, 30*time.Second, 10*time.Millisecond, out.String())

	_, err = typedSide.WriteString(typed(local))
	require.NoError(t, err)

	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(30 * time.Second):
		require.FailNow(t, "the attach did not end", out.String())
	}

	// With the bridge off the command is on the terminal itself, and its own stty (the far node here) is not undone by zmina.
	if os.Getenv(pasteOffEnv) != "off" {
		after, err := term.GetState(int(tty.Fd()))
		require.NoError(t, err)
		assert.Equal(t, before, after, "the terminal is given back as it was")
	}

	got, _ = os.ReadFile(filepath.Join(dir, "got.png"))

	return out.String(), errb.String(), string(mustRead(t, filepath.Join(dir, "calls"))), got
}

// An image the terminal pastes as the path of a file of this machine reaches the far node as a file, and the role is
// typed the path there; typing and everything else is as it was.
func TestRemoteAttachCarriesAPastedImage(t *testing.T) {
	shown, said, calls, got := attachPasting(t, false, func(local string) string {
		return begin + imgpaste.Quote(local) + end + "\n"
	})

	assert.Contains(t, shown, "got:"+begin+"/srv/beta/chat-files/h/i/data.png"+end)
	assert.NotContains(t, shown, "Screenshot")
	assert.Empty(t, said)
	assert.Equal(t, tinyPNG(t), got, "the far node was sent the file's bytes")
	assert.Contains(t, calls, "--config acme-office _paste-put --ext=png alex\n")
}

// What could not be sent goes on as typed, the terminal is not written to meanwhile, and the owner is told when it is back.
func TestRemoteAttachForwardsAPasteItCouldNotSend(t *testing.T) {
	var typedPath string

	shown, said, _, _ := attachPasting(t, true, func(local string) string {
		typedPath = imgpaste.Quote(local)

		return begin + typedPath + end + "\n"
	})

	assert.Contains(t, shown, "got:"+begin+typedPath+end)
	assert.NotContains(t, shown, "not sent", "nothing of zmina's is drawn on the role's screen")
	assert.Contains(t, said, "zmina: pasted image Screenshot 2026-12-16 at 12.58.23.png not sent to beta: boom, the disk is full "+
		"(its path went to the role as typed)")
}

// Typing and a paste of text go to the role byte for byte.
func TestRemoteAttachLeavesOtherInputAlone(t *testing.T) {
	shown, said, calls, _ := attachPasting(t, false, func(string) string {
		return begin + "no image here /etc/hosts" + end + "\n"
	})

	assert.Contains(t, shown, "got:"+begin+"no image here /etc/hosts"+end)
	assert.Empty(t, said)
	assert.NotContains(t, calls, "_paste-put")
}

// A file that has an image's name and holds none is not sent: the far node is never asked, the paste goes as typed, and
// the owner is told why once the terminal is back.
func TestRemoteAttachDoesNotSendAFileThatIsNoImage(t *testing.T) {
	var typedPath string

	shown, said, calls, got := attachPasting(t, false, func(local string) string {
		require.NoError(t, os.WriteFile(local, []byte("these are notes, not a screenshot"), 0o600))

		typedPath = imgpaste.Quote(local)

		return begin + typedPath + end + "\n"
	})

	assert.Contains(t, shown, "got:"+begin+typedPath+end)
	assert.Contains(t, said, "zmina: pasted image Screenshot 2026-12-16 at 12.58.23.png not sent to beta: the file is no image "+
		"(its path went to the role as typed)")
	assert.NotContains(t, calls, "_paste-put", "no command ran on the far node")
	assert.Empty(t, got, "and no byte of the file was sent")
}

// What is told to upload is checked before any command runs, whoever asks.
func TestPasteUploadChecksTheBytesBeforeRunningAnything(t *testing.T) {
	dir := t.TempDir()
	ran := filepath.Join(dir, "ran")
	far := filepath.Join(dir, "far")
	require.NoError(t, os.WriteFile(far, []byte("#!/bin/sh\ncat > "+ran+"\necho /srv/x/data.png\n"), 0o700))

	to := &pasteTarget{node: "node-b", addr: mesh.Addr{Cmd: far}, role: "alex"}

	for name, data := range map[string][]byte{
		"text":  []byte("hello"),
		"empty": nil,
		"huge":  append(tinyPNG(t), make([]byte, chat.MaxFileBytes)...),
	} {
		_, err := to.upload(context.Background(), "/x/Screenshot.png", data)
		require.Error(t, err, name)
		assert.NoFileExists(t, ran, name)
	}

	path, err := to.upload(context.Background(), "/x/Screenshot.png", tinyPNG(t))
	require.NoError(t, err)
	assert.Equal(t, "/srv/x/data.png", path)
	assert.Equal(t, tinyPNG(t), mustRead(t, ran))
}

// ZMINA_ATTACH_PASTE=off is the way back: ssh on the terminal itself, nothing looked at.
func TestRemoteAttachPasteCanBeSwitchedOff(t *testing.T) {
	t.Setenv(pasteOffEnv, "off")

	var typedPath string

	shown, said, calls, _ := attachPasting(t, false, func(local string) string {
		typedPath = imgpaste.Quote(local)

		return begin + typedPath + end + "\n"
	})

	assert.Contains(t, shown, "got:"+begin+typedPath+end)
	assert.Empty(t, said)
	assert.NotContains(t, calls, "_paste-put")
}
