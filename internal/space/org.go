package space

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// Org is one organization's space on this node, under ~/.zmina/orgs/<org>/ beside its declaration: the copy of the
// space (shared/, read-only), what the copy was refreshed to (head.json), the journal (pending/) and the mark of the
// notice that it is filling up (quota-notice.json).
type Org struct {
	Name string
	Dir  string
}

// Open is the space of organization name under the organizations' folder dir (~/.zmina/orgs).
func Open(dir, name string) Org { return Org{Name: name, Dir: filepath.Join(dir, name)} }

// View is the folder of the copy: read-only, written only by a refresh from home.
func (o Org) View() string { return filepath.Join(o.Dir, "shared") }

// Journal is the space's publications that wait to land.
func (o Org) Journal() Journal { return Journal{Dir: filepath.Join(o.Dir, "pending")} }

// Head is what the copy was last refreshed to: home's revision, when, and the size of the history home keeps. A copy
// never refreshed has an empty Rev.
type Head struct {
	V       int       `json:"v"`
	Rev     string    `json:"rev"`
	At      time.Time `json:"at"`
	History int64     `json:"history"`
}

// Head reads what the copy was last refreshed to; none is a zero Head.
func (o Org) Head() (Head, error) {
	raw, err := os.ReadFile(filepath.Join(o.Dir, "head.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return Head{}, nil
	}

	if err != nil {
		return Head{}, err
	}

	var h Head
	if err := json.Unmarshal(raw, &h); err != nil {
		return Head{}, fmt.Errorf("%s: %w", filepath.Join(o.Dir, "head.json"), err)
	}

	if h.Rev != "" && !revRe.MatchString(h.Rev) {
		return Head{}, fmt.Errorf("%s: rev %q is not a revision", filepath.Join(o.Dir, "head.json"), h.Rev)
	}

	return h, nil
}

// Files are the copy's files, path to size: regular files only, under paths the space can hold. The copy is a link to
// the view a refresh built last; a copy never refreshed has none.
func (o Org) Files() (map[string]int64, error) {
	out := map[string]int64{}

	root, err := filepath.EvalSymlinks(o.View())
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}

	if err != nil {
		return nil, err
	}

	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if !d.Type().IsRegular() {
			return nil
		}

		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}

		rel = filepath.ToSlash(rel)
		if CheckPath(rel) != nil {
			return nil
		}

		fi, err := d.Info()
		if err != nil {
			return err
		}

		out[rel] = fi.Size()

		return nil
	})

	return out, err
}

// Tree is the space as this node will see it once its waiting publications land: the copy, with each played over it.
func (o Org) Tree() (*Tree, []Entry, error) {
	files, err := o.Files()
	if err != nil {
		return nil, nil, err
	}

	pending, err := o.Journal().List()
	if err != nil {
		return nil, nil, err
	}

	t := NewTree(files)
	for _, e := range pending {
		t.Play(e.Op)
	}

	return t, pending, nil
}

// Usage is what the space takes on this node, the one accounting every write that adds to it asks (room): the copy's
// files, the history (the repository itself on the space's home, else the size home last said), the journal and its
// staging, what a refresh cut short has read from home (cache/), on home the uploads it waits for, and the files lines
// name kept as they were at their revisions (pinned/), each whole.
func (o Org) Usage() (Usage, error) {
	files, err := o.Files()
	if err != nil {
		return Usage{}, err
	}

	head, err := o.Head()
	if err != nil {
		return Usage{}, err
	}

	u := Usage{History: head.History}
	for _, n := range files {
		u.Live += n
	}

	if u.Journal, u.Staging, err = o.Journal().Usage(); err != nil {
		return Usage{}, err
	}

	cached, err := dirSize(filepath.Join(o.Dir, cacheDir))
	if err != nil {
		return Usage{}, err
	}

	u.Staging += cached

	if err := o.Home().count(&u); err != nil {
		return Usage{}, err
	}

	if u.Pinned, u.Shared, err = o.pinnedSize(); err != nil {
		return Usage{}, err
	}

	return u, nil
}

// room is the one check every write that adds to the space on this node makes before it adds: the usage now, and
// whether add more bytes fit the usable part of budget (a QuotaError when not). Its caller holds Lock, so the check and
// the write are one step and two writes at once cannot both take the last of the room. Two writes do not ask: a
// refresh (the copy follows home, which checked what it holds against the space's budget, and is counted after), and
// on the space's home what home itself stages and lands, which its own checks hold to the budget (Home.usage).
func (o Org) room(budget, add int64) (Usage, error) {
	u, err := o.Usage()
	if err != nil {
		return Usage{}, err
	}

	return u, u.Fits(o.Name, budget, add)
}

// Notice is the mark that the space's dispatchers were told it passed NoticePercent: set once, by the first that
// does. It returns false when the mark was already there.
func (o Org) Notice(text string) (bool, error) {
	raw, err := json.Marshal(map[string]any{"v": 1, "at": time.Now().UTC(), "text": text})
	if err != nil {
		return false, err
	}

	if err := fsx.MkdirAll(o.Dir, 0o700); err != nil {
		return false, err
	}

	err = fsx.CreateFile(o.noticePath(), append(raw, '\n'), 0o600)
	if errors.Is(err, fs.ErrExist) {
		return false, nil
	}

	return err == nil, err
}

// Noticed reports whether the space's dispatchers were told it passed NoticePercent.
func (o Org) Noticed() bool {
	_, err := os.Stat(o.noticePath())

	return err == nil
}

// Unnotice takes the mark away: the notice it stood for did not go, and the next publication tries again.
func (o Org) Unnotice() error {
	err := os.Remove(o.noticePath())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	return err
}

func (o Org) noticePath() string { return filepath.Join(o.Dir, "quota-notice.json") }

// Lock holds the space of this node while fn runs: a publication's checks against the space and its write to the
// journal are one step, so two at once cannot both take the last of the budget. It waits up to a minute.
func (o Org) Lock(fn func() error) error {
	if err := fsx.MkdirAll(o.Dir, 0o700); err != nil {
		return err
	}

	path := filepath.Join(o.Dir, "space.lock")

	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	deadline := time.Now().Add(time.Minute)

	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}

		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return err
		}

		if time.Now().After(deadline) {
			return fmt.Errorf("%s is held by another zmina", path)
		}

		time.Sleep(50 * time.Millisecond)
	}

	defer func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }()

	return fn()
}

// now is the clock of the journal's entries; tests replace it.
var now = func() time.Time { return time.Now().UTC() }
