package bridge

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/peer"
	"github.com/iamnikolie/zmina/internal/registry"
)

// The bridge's inbox: zmina writes one file per line (<nanos>-<id>.line), the bridge starts a turn with the oldest
// once its thread is idle and moves the file to taken/<id>. Nothing is typed into the bridge's console, so the owner's
// input there is never mixed with zmina's lines.

// InboxDir is the inbox of the bridge that runs the session.
func InboxDir(stateDir, session string) string { return filepath.Join(stateDir, "inbox", session) }

// Line is one queued line.
type Line struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// Inbox posts lines to a bridge's inbox (shift.Peer).
type Inbox struct{}

// Usable reports whether the session is a bridge that takes lines from its inbox.
func (Inbox) Usable(s *registry.Session) bool {
	if s == nil || s.Inbox == "" {
		return false
	}

	st, err := os.Stat(s.Inbox)

	return err == nil && st.IsDir()
}

// Post queues one line for the bridge and returns its id; the file appears whole (rename), or not at all.
func (i Inbox) Post(dir string, s *registry.Session, text string) (string, error) {
	id, err := i.NewPostID()
	if err != nil {
		return "", err
	}
	return i.PostWithID(dir, s, text, id)
}

// NewPostID reserves a bridge receipt ID before a line enters the inbox.
func (Inbox) NewPostID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("%w: %v", peer.ErrUnavailable, err)
	}
	return hex.EncodeToString(b), nil
}

// PostWithID writes the receipt ID already recorded by the sender.
func (i Inbox) PostWithID(_ string, s *registry.Session, text, id string) (string, error) {
	if !i.Usable(s) {
		return "", fmt.Errorf("%w: the bridge has no inbox", peer.ErrUnavailable)
	}
	if b, err := hex.DecodeString(id); err != nil || len(b) != 8 {
		return "", fmt.Errorf("%w: invalid bridge line ID", peer.ErrUnavailable)
	}
	raw, _ := json.Marshal(Line{ID: id, Text: text})

	name := strconv.FormatInt(time.Now().UnixNano(), 10) + "-" + id + ".line"
	if err := fsx.WriteFile(filepath.Join(s.Inbox, name), raw, 0o600); err != nil {
		return "", fmt.Errorf("%w: %v", peer.ErrUnavailable, err)
	}

	return id, nil
}

// Delivered reports whether the bridge started a turn with the line: dir is the inbox.
func (Inbox) Delivered(dir, _, id string) (bool, error) {
	if dir == "" || id == "" || filepath.Base(id) != id {
		return false, nil
	}

	_, err := os.Stat(filepath.Join(dir, "taken", id))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}

	return err == nil, err
}

// untaken are the files of the line with this id that wait in the inbox; none for an id that is no plain file name.
func untaken(dir, id string) []string {
	if dir == "" || id == "" || filepath.Base(id) != id || strings.ContainsAny(id, "*?[\\") {
		return nil
	}

	files, _ := filepath.Glob(filepath.Join(dir, "*-"+id+".line"))

	return files
}

// Waiting reports whether the line with this id still waits in the inbox as a file no bridge has taken: the directory
// is keyed by the role's session name and outlives the bridge, so the next bridge of that session runs it.
func (Inbox) Waiting(dir, id string) bool { return len(untaken(dir, id)) > 0 }

// Withdraw takes the line with this id back out of the inbox, for a line that must not run in a session that is not the
// one it was posted to. It reports whether it removed the file: false for a line that is not there, and for one the bridge
// already started a turn with (its taken mark is there), which it leaves alone.
func (Inbox) Withdraw(dir, id string) bool {
	files := untaken(dir, id)
	if len(files) == 0 {
		return false
	}

	if _, err := os.Stat(filepath.Join(dir, "taken", id)); err == nil {
		return false
	}

	removed := false

	for _, f := range files {
		if os.Remove(f) == nil {
			removed = true
		}
	}

	return removed
}

// OpenInbox makes the bridge's inbox and drops taken marks older than a day.
func OpenInbox(dir string) error {
	if err := fsx.MkdirAll(filepath.Join(dir, "taken"), 0o700); err != nil {
		return err
	}

	marks, _ := os.ReadDir(filepath.Join(dir, "taken"))
	for _, m := range marks {
		if info, err := m.Info(); err == nil && time.Since(info.ModTime()) > 24*time.Hour {
			_ = os.Remove(filepath.Join(dir, "taken", m.Name()))
		}
	}

	return nil
}

// NextLine is the oldest queued line, nil when none waits.
func NextLine(dir string) (*Line, string, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.line"))
	if err != nil || len(files) == 0 {
		return nil, "", err
	}

	slices.SortFunc(files, func(a, b string) int {
		na, _ := strconv.ParseInt(strings.SplitN(filepath.Base(a), "-", 2)[0], 10, 64)
		nb, _ := strconv.ParseInt(strings.SplitN(filepath.Base(b), "-", 2)[0], 10, 64)

		return cmp.Compare(na, nb)
	})

	raw, err := os.ReadFile(files[0])
	if err != nil {
		return nil, "", err
	}

	var l Line
	if err := json.Unmarshal(raw, &l); err != nil || l.ID == "" || filepath.Base(l.ID) != l.ID {
		// A broken file would block the queue: it is set aside.
		_ = os.Rename(files[0], files[0]+".broken")

		return nil, "", nil
	}

	return &l, files[0], nil
}

// Take marks a line as started in a turn.
func Take(dir, path, id string) error {
	if err := os.WriteFile(filepath.Join(dir, "taken", id), nil, 0o600); err != nil {
		// The turn has started: the line must not start another. Set aside, it is never read again; zmina, seeing
		// no mark, keeps it as failed after a while, for the owner to look at.
		if rerr := os.Rename(path, strings.TrimSuffix(path, ".line")+".take-failed"); rerr != nil {
			return errors.Join(err, rerr)
		}

		return err
	}

	return os.Remove(path)
}
