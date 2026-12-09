package codex

import "github.com/iamnikolie/zmina/internal/bridge"

// The inbox and the boot file are the bridges' shared ones (internal/bridge); these names keep Codex's callers as they were.

// Inbox posts lines to a Codex bridge's inbox (shift.Peer).
type Inbox = bridge.Inbox

// InboxDir is the inbox of the bridge that runs the session.
func InboxDir(stateDir, session string) string { return bridge.InboxDir(stateDir, session) }

// BootFile is where the boot of the bridge that runs the session waits for it.
func BootFile(stateDir, session string) string { return bridge.BootFile(stateDir, session) }

// WriteBoot puts a boot at path whole, readable by its owner only.
func WriteBoot(path, text string) error { return bridge.WriteBoot(path, text) }

// TakeBoot reads the boot at path and removes it, so it is read once.
func TakeBoot(path string) (string, error) { return bridge.TakeBoot(path) }

var (
	openInbox = bridge.OpenInbox
	nextLine  = bridge.NextLine
	take      = bridge.Take
)
