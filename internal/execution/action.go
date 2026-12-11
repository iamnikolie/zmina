package execution

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
	"unicode/utf8"
)

// Run executes only the argv given by the current caller. No stream content
// is a command. An adapter can return its provider's receipt on stdout and
// deduplicate using the token, which survives a confirmed-absent retry.
func Run(ctx context.Context, args []string, op Operation, original string) (string, error) {
	c := exec.CommandContext(ctx, args[0], args[1:]...)
	c.Env = append(os.Environ(), "ZMINA_OPERATION_ID="+op.ID, "ZMINA_UNDO_OF="+original)
	return Capture(c)
}

// Capture bounds a caller-supplied adapter's output and stops the entire
// process group on cancellation. The command must use exec.CommandContext.
func Capture(c *exec.Cmd) (string, error) {
	var buf bounded
	c.Stdout = &buf
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.WaitDelay = 2 * time.Second
	if err := c.Run(); err != nil {
		return "", fmt.Errorf("adapter %w", err)
	}
	if buf.overflow {
		return "", fmt.Errorf("receipt exceeds %d bytes", maxOutput)
	}
	if !utf8.Valid(buf.data) {
		return "", fmt.Errorf("receipt must be UTF-8")
	}
	return string(buf.data), nil
}

const maxOutput = 256 << 10

type bounded struct {
	data     []byte
	overflow bool
}

func (b *bounded) Write(p []byte) (int, error) {
	n := min(len(p), maxOutput-len(b.data))
	b.data = append(b.data, p[:n]...)
	if n != len(p) {
		b.overflow = true
	}
	return len(p), nil
}
