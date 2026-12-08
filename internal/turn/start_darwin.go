package turn

import "golang.org/x/sys/unix"

// startTime is when pid started, in microseconds of the Unix epoch: the kernel's p_starttime (a zombie's too). A pid
// no process has answers with no record, which x/sys reads as EIO.
func startTime(pid int) (int64, error) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return 0, err
	}

	t := kp.Proc.P_starttime

	return t.Sec*1_000_000 + int64(t.Usec), nil
}
