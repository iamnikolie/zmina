// Package duty keeps which crew of this machine holds a duty its crews share: the owner's todo item about a clone that
// several crews' files lie in, about a login several crews run under, about the node's certificate. Every crew's ticker
// sees the same thing, and each would put its own item on the owner's list; the first to ask holds the duty and the others
// leave it to it. The holder renews its hold by asking again at each beat; one not heard from for the time-to-live loses
// the duty to the next crew that asks, so a crew that stopped never keeps one for good.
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

// lockWait is how long Hold waits for the file's lock: the holds are a few bytes, so another crew's ticker is never long.
const lockWait = 5 * time.Second

// Hold says whether holder keeps the duty named key, the files being in dir (the zmina home, shared by the machine's crews):
// the first to ask holds it and asking again keeps it, whoever else asks is told no until the holder has been silent for ttl.
// An error says nothing of who holds it: the caller raises nothing and closes nothing.
func Hold(dir, key, holder string, now time.Time, ttl time.Duration) (bool, error) {
	if key == "" || holder == "" {
		return false, errors.New("duty: no duty or no holder named")
	}

	if err := fsx.MkdirAll(dir, 0o700); err != nil {
		return false, err
	}

	lock, err := os.OpenFile(filepath.Join(dir, "claims.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return false, err
	}

	defer func() { _ = lock.Close() }()

	deadline := time.Now().Add(lockWait)

	for {
		err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}

		if !errors.Is(err, syscall.EWOULDBLOCK) || time.Now().After(deadline) {
			return false, fmt.Errorf("duty: %s: %w", filepath.Join(dir, "claims.lock"), err)
		}

		time.Sleep(20 * time.Millisecond)
	}

	path := filepath.Join(dir, "claims.json")
	all := map[string]held{}

	if raw, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(raw, &all); err != nil {
			// A file that does not read holds nobody: the duties are asked for again, and the next write is whole.
			all = map[string]held{}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}

	// A hold is as old as its holder's last word: one past its time is nobody's, whatever the clock did.
	for k, h := range all {
		if now.Sub(h.At) > ttl || h.At.After(now.Add(ttl)) {
			delete(all, k)
		}
	}

	if h, ok := all[key]; ok && h.Holder != holder {
		return false, nil
	}

	all[key] = held{Holder: holder, At: now}

	raw, err := json.Marshal(all)
	if err != nil {
		return false, err
	}

	if err := fsx.WriteFile(path, append(raw, '\n'), 0o600); err != nil {
		return false, err
	}

	return true, nil
}
