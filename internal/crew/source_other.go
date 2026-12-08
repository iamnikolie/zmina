//go:build !unix

package crew

import "os/exec"

// ownGroup is nothing where there are no process groups: the deadline kills git, and WaitDelay lets its pipes go.
func ownGroup(*exec.Cmd) {}
