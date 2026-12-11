// Package duty keeps which crew of this machine holds a duty its crews share: the owner's todo item about a clone that
// several crews' files lie in, about a login several crews run under, about the node's certificate. Every crew's ticker
// sees the same thing, and each would put its own item on the owner's list; the first to ask holds the duty and the others
// leave it to it. The holder renews its hold by asking again at each beat; one not heard from for the time-to-live loses
// the duty to the next crew that asks, so a crew that stopped never keeps one for good.
//
// The same file keeps what the owner did with an item while its condition lasts: an item the owner closed is not made again
// by the crew that takes the duty over (Closed), until the condition clears (Reopen).
package duty

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// held is one duty's holder and when it last asked.
type held struct {
	Holder string    `json:"holder"`
	At     time.Time `json:"at"`
}

// book is claims.json: the holders of the duties, and the conditions whose item the owner closed while they last, each with when
// a holder last said so.
type book struct {
	Duties map[string]held      `json:"duties,omitempty"`
	Closed map[string]time.Time `json:"closed,omitempty"`
}

const (
	// lockWait is how long a call waits for the file's lock: the file is a few bytes, so another crew's ticker is never long.
	lockWait = 5 * time.Second
	// retain is how long a duty, or a condition the owner closed, is kept after its holder was last heard of: a crew down for a
	// day or two takes its duties up again where they were. Longer, and the file forgets them, so it never grows.
	retain = 7 * 24 * time.Hour
	// refresh is how often a holder writes again what it said before, so that the file is not written at each beat for it.
	refresh = 24 * time.Hour
)

// Result is what Hold found.
type Result struct {
	// Kept says the asker holds the duty now.
	Kept bool
	// Took says the asker did not hold it before this call (nobody did, or another crew, silent for the time-to-live): the
	// duty has just come to it.
	Took bool
}

// Hold says whether holder keeps the duty named key, the files being in dir (the zmina home, shared by the machine's crews):
// the first to ask holds it and asking again keeps it, whoever else asks is told no until the holder has been silent for ttl.
// An error says nothing of who holds it: the caller raises nothing and closes nothing.
func Hold(dir, key, holder string, now time.Time, ttl time.Duration) (Result, error) {
	if key == "" || holder == "" {
		return Result{}, errors.New("duty: no duty or no holder named")
	}

	var res Result

	err := update(dir, now, func(b *book) bool {
		h, ok := b.Duties[key]

		// A hold is as old as its holder's last word: one past its time is nobody's, whatever the clock did.
		if ok && h.Holder != holder && now.Sub(h.At) <= ttl && !h.At.After(now.Add(ttl)) {
			return false
		}

		res = Result{Kept: true, Took: !ok || h.Holder != holder}
		b.Duties[key] = held{Holder: holder, At: now}

		return true
	})
	if err != nil {
		return Result{}, err
	}

	return res, nil
}

// Closed says whether the owner closed the item of the condition cond while it lasts, as a holder noted it (NoteClosed).
func Closed(dir, cond string, now time.Time) (bool, error) {
	var closed bool

	err := update(dir, now, func(b *book) bool {
		_, closed = b.Closed[cond]

		return false
	})

	return closed, err
}

// NoteClosed records that the owner closed the item of cond and the condition lasts, so that a crew that takes the duty over does
// not make it again. It writes only when the note is new or a day old.
func NoteClosed(dir, cond string, now time.Time) error {
	return update(dir, now, func(b *book) bool {
		if at, ok := b.Closed[cond]; ok && now.Sub(at) < refresh && !at.After(now) {
			return false
		}

		b.Closed[cond] = now

		return true
	})
}

// Reopen forgets that the owner closed the item of cond: the condition has cleared, and if it comes back it is a new one.
func Reopen(dir, cond string, now time.Time) error {
	return update(dir, now, func(b *book) bool {
		if _, ok := b.Closed[cond]; !ok {
			return false
		}

		delete(b.Closed, cond)

		return true
	})
}

// update reads the file under its lock, forgets what is past retain, lets fn change it, and writes it when fn did or something
// was forgotten.
func update(dir string, now time.Time, fn func(b *book) (changed bool)) error {
	if err := fsx.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	lock, err := os.OpenFile(filepath.Join(dir, "claims.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}

	defer func() { _ = lock.Close() }()

	deadline := time.Now().Add(lockWait)

	for {
		err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}

		if !errors.Is(err, syscall.EWOULDBLOCK) || time.Now().After(deadline) {
			return fmt.Errorf("duty: %s: %w", filepath.Join(dir, "claims.lock"), err)
		}

		time.Sleep(20 * time.Millisecond)
	}

	path := filepath.Join(dir, "claims.json")

	var b book

	if raw, err := os.ReadFile(path); err == nil {
		// A file that does not read holds nobody: the duties are asked for again, and the next write is whole.
		if err := json.Unmarshal(raw, &b); err != nil {
			b = book{}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	if b.Duties == nil {
		b.Duties = map[string]held{}
	}

	if b.Closed == nil {
		b.Closed = map[string]time.Time{}
	}

	changed := false

	for k, h := range b.Duties {
		if now.Sub(h.At) > retain || h.At.After(now.Add(retain)) {
			delete(b.Duties, k)

			changed = true
		}
	}

	for k, at := range b.Closed {
		if now.Sub(at) > retain || at.After(now.Add(retain)) {
			delete(b.Closed, k)

			changed = true
		}
	}

	if fn(&b) {
		changed = true
	}

	if !changed {
		return nil
	}

	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}

	return fsx.WriteFile(path, append(raw, '\n'), 0o600)
}
