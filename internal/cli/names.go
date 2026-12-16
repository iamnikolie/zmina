package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/spf13/cobra"
)

// AliasNoticeEvery is how often an old name says what it is now, per crew and name.
const AliasNoticeEvery = 24 * time.Hour

// OldNameNotice says `zmina <old> is now zmina <to>` on the error stream for the old name cmd, at most once a day for each
// crew and name and never on a hook's or the ticker's run: an aliasCommand, or an old name that keeps its own run (tell).
func (a *App) OldNameNotice(cmd *cobra.Command, to string) {
	oldPath := strings.TrimPrefix(cmd.CommandPath(), cmd.Root().Name()+" ")
	if !AliasQuiet(a.Verb, a.Hook) && a.AliasNoticeDue(oldPath, time.Now()) {
		fmt.Fprintf(a.Err, "zmina %s is now zmina %s\n", oldPath, to)
	}
}

// AliasQuiet reports whether the run an old name made says nothing of the new name: a role's hooks and its bridge (isHookRun,
// as the new command's run set it) and the ticker read no notice.
func AliasQuiet(verb string, hook bool) bool {
	return hook || verb == "tick" || strings.HasSuffix(verb, " tick")
}

// AliasNoticeDue reports whether the old name was not told within aliasNoticeEvery in this crew, and marks it told now: a
// file per name under the crew's noise directory, its time the last notice, checked and set under a lock on the file
// itself, so one file stays per name. A crew file that is not there keeps no mark (nothing is made where there is no crew)
// and tells each time, as does a directory that cannot keep one.
func (a *App) AliasNoticeDue(old string, now time.Time) bool {
	path := a.CrewPath()
	if _, err := os.Stat(path); err != nil {
		return true
	}

	sum := sha256.Sum256([]byte(old))
	mark := filepath.Join(filepath.Dir(path), "noise", "alias", hex.EncodeToString(sum[:8]))

	if fsx.MkdirAll(filepath.Dir(mark), 0o700) != nil {
		return true
	}

	// The lock file an earlier build kept beside the mark.
	_ = os.Remove(mark + ".lock")

	// Runs side by side claim it under the mark's lock: the check and the new time are one step.
	f, err := os.OpenFile(mark, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return true
	}

	defer func() { _ = f.Close() }()

	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX) != nil {
		return true
	}

	// A mark within a day of now, before or after it, was told: a run beside this one may have read a later clock and taken
	// the lock first. One further off either way is old, or a clock gone wrong, and is told again; an empty one was just
	// made and never told.
	if fi, err := f.Stat(); err == nil && fi.Size() > 0 && now.Sub(fi.ModTime()).Abs() < AliasNoticeEvery {
		return false
	}

	if f.Truncate(0) == nil {
		if _, err := f.WriteAt([]byte("told\n"), 0); err == nil {
			_ = os.Chtimes(mark, now, now)
		}
	}

	return true
}
