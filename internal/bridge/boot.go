// Package bridge holds what zmina's JSON-RPC bridges (Codex, Antigravity) share on disk: the inbox zmina queues a
// seat's lines in, and the boot file a start hands its bridge.
package bridge

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// A bridge's boot names its start's tag, the secret that tells zmina's lines from another session's. It never goes
// in a command line (ps shows any process's to every local user): zmina writes it to a file of the crew's state, the
// bridge's --boot-file, and the bridge reads it and removes it as it starts.

// BootFile is where the boot of the bridge that runs the session waits for it.
func BootFile(stateDir, session string) string { return filepath.Join(stateDir, "boot", session) }

// WriteBoot puts a boot at path whole, readable by its owner only, in a directory only its owner can open.
func WriteBoot(path, text string) error {
	if err := fsx.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	return fsx.WriteFile(path, []byte(text), 0o600)
}

// TakeBoot reads the boot at path and removes it, so it is read once. A path that is not a regular file is refused.
func TakeBoot(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("boot file: %w", err)
	}

	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("boot file %s: not a regular file", path)
	}

	raw, err := os.ReadFile(path)
	if rerr := os.Remove(path); err == nil && rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
		err = rerr
	}

	if err != nil {
		return "", fmt.Errorf("boot file: %w", err)
	}

	return string(raw), nil
}
