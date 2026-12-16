package meshing

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/iamnikolie/zmina/internal/chat"
	"github.com/iamnikolie/zmina/internal/imgpaste"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/peercli"
	"github.com/iamnikolie/zmina/internal/ptyproxy"
)

// pasteUploadTimeout is how long copying one pasted image to the far node may take. A variable so that a test can shorten it.
var pasteUploadTimeout = 60 * time.Second

// pasteOffEnv set to "off" runs a remote attach on the terminal itself, as before the paste was carried.
const pasteOffEnv = "ZMINA_ATTACH_PASTE"

// pasteTarget is where the images pasted into a remote attach go: the node's address, the words that select its crew, and
// the role (or the crew's dispatcher) the attach is to.
type pasteTarget struct {
	node       string
	addr       mesh.Addr
	selector   []string
	role       string
	dispatcher bool
}

// runRemote runs c, the far zmina's attach, on this terminal. Where there is a terminal to give back it runs on a pty
// of its own with the input looked at on its way (see ptyproxy and imgpaste): an image the terminal pastes as the path
// of a file of this machine is copied to the far node and the path there goes in its place. Nothing else changes: output
// is copied as it comes, the exit status is c's. A machine with no pty to open runs c as it was, on the terminal itself.
func (a *area) runRemote(c *exec.Cmd, to *pasteTarget) error {
	if to == nil {
		return c.Run()
	}

	home, _ := os.UserHomeDir()

	// The input side runs on a goroutine of its own and may still be in its last upload when Run returns.
	var mu sync.Mutex

	var failed []string

	seen := map[string]bool{}
	rewriter := imgpaste.New(imgpaste.Options{
		Upload:   to.upload,
		Roots:    imgpaste.DefaultRoots(home),
		Home:     home,
		MaxBytes: chat.MaxFileBytes,
		Failed: func(path string, err error) {
			mu.Lock()
			defer mu.Unlock()

			if line := pasteFailure(to.node, path, err); !seen[line] {
				seen[line] = true
				failed = append(failed, line)
			}
		},
	})

	err := ptyproxy.Run(c, os.Stdin, a.Out, rewriter)

	mu.Lock()
	told := slices.Clone(failed)
	mu.Unlock()

	// Said once the terminal is back: a line written into a running screen would be drawn over it.
	for i, line := range told {
		if i == 3 {
			fmt.Fprintf(a.Err, "zmina: and %d more pasted images were not sent\n", len(told)-i)

			break
		}

		fmt.Fprintln(a.Err, line)
	}

	if errors.Is(err, ptyproxy.ErrNoPty) {
		return c.Run()
	}

	return err
}

// pasteFailure is the line that says an image the terminal pasted was not copied to node. It goes to the owner's terminal,
// and holds a file's name and what the far node said: no control character gets through.
func pasteFailure(node, path string, err error) string {
	line := fmt.Sprintf("zmina: pasted image %s not sent to %s: %v (its path went to the role as typed)", pasteName(path), node, err)

	return strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return '?'
		}

		return r
	}, line)
}

// pasteName is a file's name for a line of text.
func pasteName(path string) string {
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		path = path[i+1:]
	}

	return path
}

// upload copies the image at path, whose bytes are data, to the far node: they go on stdin of the far zmina's _paste-put,
// through the address the attach itself uses, and the path it stores them at comes back.
func (t *pasteTarget) upload(ctx context.Context, path string, data []byte) (string, error) {
	ext := imgpaste.ImageExt(path)
	if ext == "" {
		return "", errors.New("no image")
	}

	// The far zmina refuses what is no image, but only after the bytes have crossed the link: a file that merely has an
	// image's name (or one that changed since it was looked at) is told here, before anything starts.
	if err := checkPasteImage(data); err != nil {
		return "", err
	}

	// The words that go to the far command line: the selector and the role are checked as every address word is, the
	// command and its flag are ours.
	args := []string{"--ext=" + ext[1:]}
	if t.dispatcher {
		args = append(args, "--dispatcher")
	} else {
		args = append(args, t.role)
	}

	for _, w := range slices.Concat(t.selector, args) {
		if !remoteWord.MatchString(w) && !peercli.FarPath.MatchString(w) {
			return "", fmt.Errorf("%q cannot go to another node's command line", w)
		}
	}

	words := slices.Concat(t.selector, []string{"_paste-put"}, args)

	ctx, cancel := context.WithTimeout(ctx, pasteUploadTimeout)
	defer cancel()

	c, err := mesh.OwnerCommand(ctx, t.addr, false, words...)
	if err != nil {
		return "", err
	}

	// The terminal's input waits for this call, so it ends with its deadline whatever the command line started: with
	// the output on pipes of ours no terminal is involved, and the group may be killed whole.
	mesh.OwnGroup(c)

	var out, errb bytes.Buffer

	c.Stdin, c.Stdout, c.Stderr = bytes.NewReader(data), &out, &errb

	if err := c.Run(); err != nil {
		// A command the deadline killed reports the kill (signal: killed), not the deadline.
		if ctx.Err() != nil {
			err = ctx.Err()
		}

		return "", t.explain(err, errb.String())
	}

	return farPastePath(out.String())
}

// explain says why the far zmina did not take an image, in its own words when it had any.
func (t *pasteTarget) explain(err error, stderr string) error {
	msg := strings.TrimSpace(stderr)
	if msg == "" {
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("%s did not answer in %s", t.node, pasteUploadTimeout)
		}

		return err
	}

	if strings.Contains(msg, "unknown command") {
		return fmt.Errorf("zmina on %s is too old to take pasted images: update it there", t.node)
	}

	line, _, _ := strings.Cut(msg, "\n")

	return errors.New(strings.TrimPrefix(strings.TrimSpace(line), "Error: "))
}

// farPastePath is the path the far zmina printed, its last line: an absolute path and no control character, since
// it is typed into a terminal.
func farPastePath(out string) (string, error) {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	path := strings.TrimSpace(lines[len(lines)-1])

	if !strings.HasPrefix(path, "/") || strings.ContainsFunc(path, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return "", fmt.Errorf("the far zmina answered with no path: %q", out)
	}

	return path, nil
}

// signalExit is the exit code a shell gives a command that a signal stopped.
func signalExit(err error) (int, bool) {
	var se *ptyproxy.SignalError
	if !errors.As(err, &se) {
		return 0, false
	}

	return 128 + int(se.Signal), true
}
