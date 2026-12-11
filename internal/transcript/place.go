package transcript

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// Placed is where a conversation was placed on this node.
type Placed struct {
	Session string `json:"session"`
	// Path is its jsonl, where claude --resume finds it.
	Path string `json:"path"`
	// Aside is where the copy this node held before went, when the one that came is no continuation of it; empty when there was none,
	// or the one that came goes on from it.
	Aside string `json:"aside,omitempty"`
}

// stagingPrefix names the folders a placing works in, inside the project folder: Claude Code reads only the jsonl files at the
// top of a project folder, so it never takes one for a conversation, and the next placing clears one a process left behind.
const stagingPrefix = ".zmina-place-"

// lockWait is how long a placing waits for another one in the same namespace.
var lockWait = 30 * time.Second

// Place puts the conversation of a bundle under namespace for the working directory dir of this node, whose home is home: the
// working directory each line records is moved from the one the bundle ran in to dir, and from the other node's home to home; nothing
// else of a line changes. The files are written in a staging folder first and moved in at the end, the jsonl last, so a placing that
// is cut short leaves no conversation half there. A copy this node already holds is replaced: when the one that came goes on from it
// (the conversation came back after a hop) nothing of it is lost; otherwise it is kept aside under <namespace>/zmina-replaced/.
// A conversation a claude of this namespace runs now (live says so) is refused. Placing the same bundle again gives the same files.
// dir and home are taken as claude sees them, their links resolved (RealDir).
func Place(namespace, dir, home string, data []byte, sum string, live func(session string) bool) (Placed, error) {
	man, files, err := Read(data, sum)
	if err != nil {
		return Placed{}, err
	}

	if !filepath.IsAbs(home) {
		return Placed{}, fmt.Errorf("home %q is not an absolute path", home)
	}

	if filepath.IsAbs(dir) {
		dir, home = RealDir(dir), RealDir(home)
	}

	proj, err := ProjectDir(namespace, dir)
	if err != nil {
		return Placed{}, err
	}

	if err := fsx.MkdirAll(proj, 0o700); err != nil {
		return Placed{}, err
	}

	unlock, err := lock(filepath.Join(namespace, ".zmina-transcript.lock"))
	if err != nil {
		return Placed{}, err
	}

	defer unlock()

	id := man.Session
	if live != nil && live(id) {
		return Placed{}, fmt.Errorf("conversation %s runs here now: it is not replaced under it", id)
	}

	clearStaging(proj)

	work, err := os.MkdirTemp(proj, stagingPrefix)
	if err != nil {
		return Placed{}, err
	}

	defer func() { _ = os.RemoveAll(work) }()

	rw := newRewriter(Prefix{From: man.Cwd, To: dir}, Prefix{From: man.Home, To: home})
	main := filepath.Join(proj, id+".jsonl")
	incoming := rw.jsonl(files[id+".jsonl"])

	for name, raw := range files {
		if strings.HasSuffix(name, ".jsonl") {
			raw = rw.jsonl(raw)
		}

		if err := writeSynced(filepath.Join(work, "new", filepath.FromSlash(name)), raw); err != nil {
			return Placed{}, err
		}
	}

	// What this node held goes out of the way first; it is kept aside only when the conversation that came does not go on from it.
	keep := false

	if held, err := os.ReadFile(main); err == nil {
		keep = !bytes.HasPrefix(incoming, held)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return Placed{}, err
	}

	// A copy kept goes straight to its place aside, never through the staging folder, which the next placing clears.
	out := Placed{Session: id, Path: main}
	old := filepath.Join(work, "old")

	if keep {
		out.Aside = filepath.Join(namespace, "zmina-replaced", filepath.Base(proj), id+"-"+time.Now().UTC().Format("20060102T150405.000000000"))
		old = out.Aside
	}

	if err := fsx.MkdirAll(old, 0o700); err != nil {
		return Placed{}, err
	}

	for _, name := range []string{id + ".jsonl", id} {
		if err := os.Rename(filepath.Join(proj, name), filepath.Join(old, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return Placed{}, err
		}
	}

	// The folder first, the jsonl last: claude finds a conversation by its jsonl, so it is there only once everything is.
	if err := os.Rename(filepath.Join(work, "new", id), filepath.Join(proj, id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Placed{}, err
	}

	if err := os.Rename(filepath.Join(work, "new", id+".jsonl"), main); err != nil {
		return Placed{}, err
	}

	if err := fsx.SyncDir(proj); err != nil {
		return Placed{}, err
	}

	return out, nil
}

// clearStaging removes what a placing cut short left in the project folder. It runs under the namespace's lock, so no placing is
// using one.
func clearStaging(proj string) {
	entries, _ := os.ReadDir(proj)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), stagingPrefix) && e.IsDir() {
			_ = os.RemoveAll(filepath.Join(proj, e.Name()))
		}
	}
}

// writeSynced writes a new file and its folders, on disk before it returns.
func writeSynced(p string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}

	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}

	if _, err := f.Write(data); err != nil {
		_ = f.Close()

		return err
	}

	if err := f.Sync(); err != nil {
		_ = f.Close()

		return err
	}

	return f.Close()
}

// lock takes the lock file at p, waiting up to lockWait for another holder.
func lock(p string) (func(), error) {
	if err := fsx.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return nil, err
	}

	f, err := os.OpenFile(p, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}

	for end := time.Now().Add(lockWait); ; {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); _ = f.Close() }, nil
		}

		if !errors.Is(err, syscall.EWOULDBLOCK) || time.Now().After(end) {
			_ = f.Close()

			return nil, fmt.Errorf("%s: another placing holds it: %w", p, err)
		}

		time.Sleep(50 * time.Millisecond)
	}
}
