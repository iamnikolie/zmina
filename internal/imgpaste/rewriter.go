// Package imgpaste carries the images a terminal pastes as local file paths over an attach to another node. The
// terminal saves a pasted screenshot in a file of this machine and types its path; the role it types into runs on
// another node and cannot open it. A Rewriter sits on the input of the attach: where a paste names an image file of
// this machine it has the file copied to the node and puts the node's path in its place; every other byte goes on
// as it came.
package imgpaste

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Upload copies an image to the other node and returns the path it has there. The image is the file at path (a path of
// this machine) as the Rewriter read it, data: what is sent is what was looked at, whatever the file does meanwhile.
type Upload func(ctx context.Context, path string, data []byte) (string, error)

// Digest names an image by its content: the extension (png, without its dot) and its bytes. The other node files a copy
// under it, so the same image again is the same file there, and a Rewriter knows by it what it has sent already.
func Digest(ext string, data []byte) string {
	sum := sha256.Sum256(append([]byte(ext+"\x00"), data...))

	return hex.EncodeToString(sum[:])
}

// The marks a terminal puts around a paste when the program on the other end asked for them (bracketed paste, mode 2004).
var (
	startMark = []byte("\x1b[200~")
	endMark   = []byte("\x1b[201~")
)

const (
	// MarkHold is how long the start of what may be the opening mark of a paste (a lone Escape, or a mark split between
	// two reads) is kept back for the rest of it: the Escape key waits no longer than this.
	MarkHold = 25 * time.Millisecond
	// PasteHold is how long a paste whose end has not come is kept before it goes on as it was.
	PasteHold = 2 * time.Second

	// DefaultMaxPaste is how much of a paste is read before it is given up on and goes on as it was: a paste that
	// names an image is a path or a few.
	DefaultMaxPaste = 256 << 10

	// maxPerText is how many images one paste may carry.
	maxPerText = 8
)

// Options are what a Rewriter is given.
type Options struct {
	// Upload copies a file to the other node.
	Upload Upload
	// Roots are the directories an image may be sent from (a file's real path must lie in one of them): where the
	// terminal puts what it pastes, and where screenshots land. See DefaultRoots.
	Roots []string
	// Home is what ~/ stands for in a path.
	Home string
	// MaxBytes is the biggest file sent.
	MaxBytes int64
	// MaxPaste is the most of a paste that is read; DefaultMaxPaste when 0.
	MaxPaste int
	// Failed is told of an image that was named and left as typed: the local path, and why. It runs on the goroutine
	// that feeds the Rewriter.
	Failed func(path string, err error)
}

// DefaultRoots are the directories on this machine a terminal's pasted images and the owner's screenshots are in: the
// user's temp directories of macOS (/var/folders/../T), ~/Desktop and ~/Pictures.
func DefaultRoots(home string) []string {
	var roots []string

	if m, err := filepath.Glob("/private/var/folders/*/*/T"); err == nil {
		roots = append(roots, m...)
	}

	if home != "" {
		roots = append(roots, filepath.Join(home, "Desktop"), filepath.Join(home, "Pictures"))
	}

	return roots
}

type state int

const (
	// stateText: bytes outside a paste, as typed.
	stateText state = iota
	// statePaste: inside a bracketed paste whose end has not come; its body is kept.
	statePaste
	// stateThrough: inside a paste that went on as it was (too long, or its end never came); only its end is looked for.
	stateThrough
)

// Rewriter is the filter on an attach's input. It is not safe for concurrent use.
type Rewriter struct {
	opt   Options
	roots []string
	state state
	// held is, in stateText, the start of what may be the opening mark of a paste.
	held []byte
	// paste is, in statePaste, the body so far.
	paste []byte
	// tail is, in stateThrough, the last bytes sent, so an end mark split between two reads is seen.
	tail []byte
	// sent is the path the other node has for each image sent so far, by its Digest: the same image again, whatever
	// file it is read from, is not sent again; a file that changed, even to the same size and time, is another image.
	sent map[string]string
}

// New is a Rewriter over opt.
func New(opt Options) *Rewriter {
	if opt.MaxPaste <= 0 {
		opt.MaxPaste = DefaultMaxPaste
	}

	r := &Rewriter{opt: opt, sent: map[string]string{}}

	for _, root := range opt.Roots {
		if real, err := filepath.EvalSymlinks(root); err == nil {
			r.roots = append(r.roots, real)
		}
	}

	return r
}

// Feed takes what the terminal sent in one read and returns what goes on to the other node now. Bytes outside a paste
// go on at once, a path in them rewritten; a bracketed paste is kept until its end mark and then goes on whole, its
// image paths rewritten. What Feed keeps back is told by Hold.
func (r *Rewriter) Feed(ctx context.Context, p []byte) []byte {
	var out []byte

	data := p
	if len(r.held) > 0 {
		data = append(r.held, p...)
		r.held = nil
	}

	for len(data) > 0 {
		switch r.state {
		case stateText:
			i := bytes.Index(data, startMark)
			if i < 0 {
				keep := markPrefix(data, startMark)
				out = append(out, r.text(ctx, data[:len(data)-keep])...)
				r.held = bytes.Clone(data[len(data)-keep:])

				return out
			}

			out = append(out, r.text(ctx, data[:i])...)
			r.state = statePaste
			r.paste = r.paste[:0]
			data = data[i+len(startMark):]
		case statePaste:
			from := max(0, len(r.paste)-(len(endMark)-1))
			r.paste = append(r.paste, data...)

			j := bytes.Index(r.paste[from:], endMark)
			if j < 0 {
				if len(r.paste) > r.opt.MaxPaste {
					out = append(out, r.giveUp()...)
				}

				return out
			}

			j += from
			body := r.paste[:j]

			// The limit holds when the end comes with the rest of the paste as when it comes later: a body over it is
			// no paste to look at, and goes on as it was, its end mark and what follows read as usual.
			if len(body) <= r.opt.MaxPaste {
				body = r.text(ctx, body)
			}

			out = append(out, startMark...)
			out = append(out, body...)
			out = append(out, endMark...)
			data = bytes.Clone(r.paste[j+len(endMark):])
			r.paste = r.paste[:0]
			r.state = stateText
		case stateThrough:
			buf := append(bytes.Clone(r.tail), data...)

			j := bytes.Index(buf, endMark)
			if j < 0 {
				out = append(out, data...)
				r.tail = bytes.Clone(buf[max(0, len(buf)-len(endMark)):])

				return out
			}

			// The mark ends j+len(endMark) into buf, which is the tail and then data.
			end := j + len(endMark) - len(r.tail)
			out = append(out, data[:end]...)
			data = data[end:]
			r.tail = nil
			r.state = stateText
		}
	}

	return out
}

// Hold is how long what Feed kept back may wait for more input before Flush gives it up; 0 when nothing is kept.
func (r *Rewriter) Hold() time.Duration {
	switch {
	case r.state == statePaste:
		return PasteHold
	case len(r.held) > 0:
		return MarkHold
	}

	return 0
}

// Flush returns what Feed kept back, as it came, and stops waiting for the rest of it: a paste whose end did not come
// goes on as it was, and only its end is looked for from now on.
func (r *Rewriter) Flush() []byte {
	switch {
	case r.state == statePaste:
		return r.giveUp()
	case len(r.held) > 0:
		out := r.held
		r.held = nil

		return out
	}

	return nil
}

// giveUp is a paste in statePaste as it came, its opening mark and the body so far; the end of it is looked for next.
func (r *Rewriter) giveUp() []byte {
	out := append(bytes.Clone(startMark), r.paste...)
	r.tail = bytes.Clone(r.paste[max(0, len(r.paste)-len(endMark)):])
	r.paste = r.paste[:0]
	r.state = stateThrough

	return out
}

// markPrefix is the length of the longest proper start of mark that data ends with.
func markPrefix(data, mark []byte) int {
	for k := min(len(mark)-1, len(data)); k > 0; k-- {
		if bytes.HasSuffix(data, mark[:k]) {
			return k
		}
	}

	return 0
}

// text is b with the image paths of this machine in it swapped for the other node's. Each path that names an image to
// send takes one of the maxPerText a paste may carry, whether the copy goes through or not: a copy that fails is not
// tried again for the next of a dozen paths, each of which may keep the input waiting for a minute.
func (r *Rewriter) text(ctx context.Context, b []byte) []byte {
	if len(b) == 0 || r.opt.Upload == nil || bytes.IndexByte(b, '/') < 0 || bytes.IndexByte(b, '.') < 0 {
		return b
	}

	var out []byte

	last, taken := 0, 0

	for _, w := range scanPaths(b) {
		if taken == maxPerText {
			break
		}

		far, ok, took := r.carry(ctx, w.value)
		if took {
			taken++
		}

		if !ok {
			continue
		}

		out = append(out, b[last:w.start]...)
		out = append(out, Quote(far)...)
		last = w.end
	}

	if out == nil {
		return b
	}

	return append(out, b[last:]...)
}

// carry sends the file the path names, when it is an image of this machine that may be sent, and returns the path it
// has on the other node. A path that names no such file is no image path: that is no failure. One that does and could
// not be sent is told to Failed. Of its three results the second is whether the path was replaced, the third whether it
// named an image to send (true for a failure too).
func (r *Rewriter) carry(ctx context.Context, value string) (string, bool, bool) {
	path, info, found := r.local(value)
	if !found || info.Size() == 0 {
		return "", false, false
	}

	fail := func(err error) (string, bool, bool) {
		if r.opt.Failed != nil {
			r.opt.Failed(path, err)
		}

		return "", false, true
	}

	if r.opt.MaxBytes > 0 && info.Size() > r.opt.MaxBytes {
		return fail(fmt.Errorf("image is %s, over the limit of %s", size(info.Size()), size(r.opt.MaxBytes)))
	}

	data, err := r.read(path)
	if err != nil {
		return fail(err)
	}

	if len(data) == 0 {
		return "", false, false
	}

	if r.opt.MaxBytes > 0 && int64(len(data)) > r.opt.MaxBytes {
		return fail(fmt.Errorf("image is over the limit of %s", size(r.opt.MaxBytes)))
	}

	key := Digest(ImageExt(path)[1:], data)
	if far, ok := r.sent[key]; ok {
		return far, true, true
	}

	far, err := r.opt.Upload(ctx, path, data)
	if err != nil {
		return fail(err)
	}

	r.sent[key] = far

	return far, true, true
}

// read is the file's bytes, one more than MaxBytes at most: a file that grew since it was looked at is not read whole.
func (r *Rewriter) read(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}

	defer func() { _ = f.Close() }()

	var src io.Reader = f
	if r.opt.MaxBytes > 0 {
		src = io.LimitReader(f, r.opt.MaxBytes+1)
	}

	return io.ReadAll(src)
}

// local is the file an image path of the input names, its links followed: a regular file of this machine in one of the
// roots. A path that is none, or names no file, is not one to send.
func (r *Rewriter) local(value string) (string, fs.FileInfo, bool) {
	if rest, ok := strings.CutPrefix(value, "~/"); ok {
		if r.opt.Home == "" {
			return "", nil, false
		}

		value = filepath.Join(r.opt.Home, rest)
	}

	if !filepath.IsAbs(value) {
		return "", nil, false
	}

	path, err := filepath.EvalSymlinks(value)
	if err != nil || !r.within(path) || ImageExt(path) == "" {
		return "", nil, false
	}

	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", nil, false
	}

	return path, info, true
}

// within is whether path (links resolved) lies in one of the roots; macOS compares names without case.
func (r *Rewriter) within(path string) bool {
	for _, root := range r.roots {
		if len(path) <= len(root) || path[len(root)] != filepath.Separator {
			continue
		}

		if path[:len(root)] == root || runtime.GOOS == "darwin" && strings.EqualFold(path[:len(root)], root) {
			return true
		}
	}

	return false
}

// size is a byte count as the notice says it: 9.4 MiB.
func size(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}

	return fmt.Sprintf("%d B", n)
}
