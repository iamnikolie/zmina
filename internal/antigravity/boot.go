package antigravity

import "github.com/iamnikolie/zmina/internal/bridge"

// A bridge's boot names its start's tag; it never goes in a command line. zmina writes it to a file of the crew's
// state (0600 in a 0700 directory), the bridge's --boot-file, and the bridge reads and removes it as it starts.

// BootFile is where the boot of the bridge that runs the session waits for it.
func BootFile(stateDir, session string) string { return bridge.BootFile(stateDir, session) }

// WriteBoot puts a boot at path whole, readable by its owner only.
func WriteBoot(path, text string) error { return bridge.WriteBoot(path, text) }

// TakeBoot reads the boot at path and removes it, so it is read once. A path that is not a regular file is refused.
func TakeBoot(path string) (string, error) { return bridge.TakeBoot(path) }
