package host

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"time"
)

// RunTool and its deadlines: the programs zmina asks a question of and waits for (ps, launchctl, systemctl, loginctl)
// run under a deadline.

// ToolWaitDelay is how long Wait keeps waiting for a program's output once the program itself has ended or was
// killed: a process it started may hold the pipe far longer.
const ToolWaitDelay = 2 * time.Second

// RunTool runs name with args and returns its output (with combined, its standard error too). It ends after
// timeout: the program is killed and the error says so.
func RunTool(timeout time.Duration, combined bool, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = ToolWaitDelay

	var out bytes.Buffer

	cmd.Stdout = &out

	if combined {
		cmd.Stderr = &out
	}

	err := cmd.Run()
	if err != nil && ctx.Err() != nil {
		err = fmt.Errorf("%s: no answer in %s", name, timeout)
	}

	return out.Bytes(), err
}
