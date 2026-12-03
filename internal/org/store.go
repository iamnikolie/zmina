package org

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// Store is the declarations one node holds: <Dir>/<org>/org.json, under ~/.zmina/orgs.
type Store struct {
	Dir string
}

// ErrNone is a declaration this node does not hold. It is os.ErrNotExist too.
var ErrNone = fmt.Errorf("no organization declaration here: %w", os.ErrNotExist)

// Path is where the declaration of name is kept.
func (s Store) Path(name string) string { return filepath.Join(s.Dir, name, "org.json") }

// Load reads the declaration of name and checks it against the owner's key: one that is not there is ErrNone; one
// that does not read, is not the owner's or names another organization than its directory is an error that says so.
func (s Store) Load(name string, owner ed25519.PublicKey) (Declaration, error) {
	if !ValidName(name) {
		return Declaration{}, fmt.Errorf("organization name %q: use letters, digits, '.', '_' and '-'", name)
	}

	raw, err := os.ReadFile(s.Path(name))
	if errors.Is(err, os.ErrNotExist) {
		return Declaration{}, fmt.Errorf("organization %s: %w", name, ErrNone)
	}

	if err != nil {
		return Declaration{}, err
	}

	d, err := Decode(raw)
	if err != nil {
		return Declaration{}, fmt.Errorf("%s: %w", s.Path(name), err)
	}

	if d.Name != name {
		return Declaration{}, fmt.Errorf("%s declares organization %s, not %s: it opens nothing", s.Path(name), d.Name, name)
	}

	if err := d.Verify(owner); err != nil {
		return Declaration{}, fmt.Errorf("%s: %w", s.Path(name), err)
	}

	return d, nil
}

// Names are the organizations this node holds a file for, sorted; whether each reads is Load's to say.
func (s Store) Names() ([]string, error) {
	files, err := filepath.Glob(filepath.Join(s.Dir, "*", "org.json"))
	if err != nil {
		return nil, err
	}

	out := make([]string, 0, len(files))
	for _, f := range files {
		if n := filepath.Base(filepath.Dir(f)); ValidName(n) {
			out = append(out, n)
		}
	}

	sort.Strings(out)

	return out, nil
}

// RevError is a declaration refused for its rev: it is not above the one this node holds.
type RevError struct {
	Name      string
	Have, Got int64
}

func (e *RevError) Error() string {
	return fmt.Sprintf("organization %s: rev %d is not above rev %d this node holds; a rev only goes up", e.Name, e.Got, e.Have)
}

// Put keeps d when the owner signed it and its rev is above the one held; it returns the rev it replaced (0 for none).
// A lower or equal rev is a RevError and nothing is written. A held file that does not read or is not the owner's is
// not silently replaced: it is an error naming the file, which the owner looks at.
func (s Store) Put(d Declaration, owner ed25519.PublicKey) (int64, error) {
	if err := d.Verify(owner); err != nil {
		return 0, err
	}

	var prev int64

	err := s.locked(d.Name, func() error {
		have, err := s.Load(d.Name, owner)

		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			return fmt.Errorf("the declaration held is not taken over unread: %w", err)
		case d.Rev <= have.Rev:
			return &RevError{Name: d.Name, Have: have.Rev, Got: d.Rev}
		default:
			prev = have.Rev
		}

		raw, err := d.Encode()
		if err != nil {
			return err
		}

		return fsx.WriteFile(s.Path(d.Name), raw, 0o600)
	})

	return prev, err
}

// locked runs fn holding the lock of the organization name (a lock file beside its declaration), waiting up to a minute.
func (s Store) locked(name string, fn func() error) error {
	dir := filepath.Dir(s.Path(name))
	if err := fsx.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	path := filepath.Join(dir, "lock")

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

	return fn()
}
