//go:build unix

package crew

import (
	"os/exec"
	"syscall"
)

// ownGroup puts the command in a process group of its own, and makes its cancel kill the whole group: what git started goes too.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}

		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
