package running

import "github.com/iamnikolie/zmina/internal/peercli"

// ActionInFlight is how long an action whose yes is being run (asks.ActionPushing) may stand so before a plugin is told
// of the ask as it stands (a push that never came back: its process was killed).
const ActionInFlight = 3 * peercli.PeerActTimeout
