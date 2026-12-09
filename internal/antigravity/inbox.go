package antigravity

import "github.com/iamnikolie/zmina/internal/bridge"

// zmina's lines reach an Antigravity seat through the bridges' file inbox, never typed into its console: one file
// per line, the oldest started as a prompt once the session is idle and no permission request is open.

// Inbox posts lines to an Antigravity bridge's inbox (shift.Peer).
type Inbox = bridge.Inbox

// InboxDir is the inbox of the bridge that runs the session.
func InboxDir(stateDir, session string) string { return bridge.InboxDir(stateDir, session) }
