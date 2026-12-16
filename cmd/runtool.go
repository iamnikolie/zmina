package cmd

import "time"

// serviceTimeout is the deadline of launchctl, systemctl and loginctl (host.RunTool): starting or stopping a unit may
// take a moment, and a service manager whose bus is gone must not hold the beat or a command for good. A variable, so
// tests can shorten it.
var serviceTimeout = 30 * time.Second
