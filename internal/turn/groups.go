package turn

import (
	"errors"
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// EnvGroups names the guards file of a turn's command. tools/testturn makes one for the command it runs; a process
// under it that leads a process group of its own apart from the command's (testshard's guard of each go command) holds
// a shared flock(2) on it while it runs, and testturn takes it exclusively once its command has ended, before it gives
// the turn back: so it waits for those groups too, which its own end of a run does not reach. A guard ends its group
// when its parent dies (testshard killed before it could end its go commands), and then its flock goes with it.
const EnvGroups = "ZMINA_TEST_GROUPS"

// ErrEnding is Guard's answer when the turn's holder already waits for its guards to end: no group is to start.
var ErrEnding = errors.New("the test turn's command has ended: its holder is giving the turn back")

// Guard takes a shared flock on the guards file EnvGroups names, held until the file returned is closed. The
// descriptor is close-on-exec, so only the guard holds it, not what it runs. Without a guards file (no testturn above)
// it returns nil and no error.
func Guard() (*os.File, error) {
	path := os.Getenv(EnvGroups)
	if path == "" {
		return nil, nil
	}

	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrEnding
	}

	if err != nil {
		return nil, err
	}

	if err := unix.Flock(int(f.Fd()), unix.LOCK_SH|unix.LOCK_NB); err != nil {
		_ = f.Close()

		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, ErrEnding
		}

		return nil, fmt.Errorf("flock %s: %w", path, err)
	}

	return f, nil
}

// WaitGuards takes the guards file at path exclusively, so no guard holds it any more, waiting for that up to within,
// and removes it while it holds it, so no guard takes it after. It says whether it did.
func WaitGuards(path string, within time.Duration) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}

	defer func() { _ = f.Close() }()

	for end := time.Now().Add(within); ; time.Sleep(20 * time.Millisecond) {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return true, os.Remove(path)
		}

		if !errors.Is(err, unix.EWOULDBLOCK) {
			return false, fmt.Errorf("flock %s: %w", path, err)
		}

		if time.Now().After(end) {
			return false, nil
		}
	}
}
