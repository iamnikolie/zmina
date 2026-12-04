package cmd

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// aliasNoticeEvery is how often an old name says what it is now, per crew and name.
const aliasNoticeEvery = 24 * time.Hour

// aliasCommand is an old name kept for a command that moved: hidden, it runs the new command (to: its words, and any flags
// it is given) on the same command tree with the arguments it was given, so its output, errors and exit code are the new
// command's. Then it says `zmina <old> is now zmina <new>` on the error stream, at most once a day for each crew and name
// (aliasNoticeDue) and never when the run was a hook's or the ticker's (aliasQuiet). Its parent is the caller's: an old name
// may sit under any command.
func (a *app) aliasCommand(old string, to ...string) *cobra.Command {
	return &cobra.Command{
		Use:         old,
		Short:       "Old name of zmina " + strings.Join(to, " "),
		Hidden:      true,
		Annotations: map[string]string{aliasTo: strings.Join(to, " ")},
		// The new command parses every flag, --help, --crew and --config among them.
		DisableFlagParsing: true,
		// The new command's run has printed its error already.
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			root := cmd.Root()
			root.SetArgs(append(append([]string{}, to...), args...))
			err := root.ExecuteContext(cmd.Context())
			a.oldNameNotice(cmd, strings.Join(to, " "))

			return err
		},
	}
}

// oldNameNotice says `zmina <old> is now zmina <to>` on the error stream for the old name cmd, at most once a day for each
// crew and name and never on a hook's or the ticker's run: an aliasCommand, or an old name that keeps its own run (tell).
func (a *app) oldNameNotice(cmd *cobra.Command, to string) {
	oldPath := strings.TrimPrefix(cmd.CommandPath(), cmd.Root().Name()+" ")
	if !aliasQuiet(a.verb, a.hook) && a.aliasNoticeDue(oldPath, time.Now()) {
		fmt.Fprintf(a.err, "zmina %s is now zmina %s\n", oldPath, to)
	}
}

// oldNameNoticeLine is a line oldNameNotice writes.
var oldNameNoticeLine = regexp.MustCompile(`(?m)^zmina [^\n]+ is now zmina [^\n]+(\n|$)`)

// dropOldNameNotices takes out of what a far zmina wrote on its error stream the lines of its old-name notice: this zmina
// asks a far node with an old word on purpose, so that an older zmina there answers too, and a newer one's notice is no
// news for the owner here, nor the far side's reason when the run failed.
func dropOldNameNotices(s string) string { return oldNameNoticeLine.ReplaceAllString(s, "") }

// aliasTo is the annotation an old name keeps its new command's words in, for findCommand.
const aliasTo = "zmina-alias-to"

// findCommand finds the command args name as root.Find does, going through an old name to the command it runs, the words
// after it included: help rotation abort is the help of sys rotation abort. An old name parses no words itself, so Find stops
// at it with the rest of them.
func findCommand(root *cobra.Command, args []string) (*cobra.Command, error) {
	c, rest, err := root.Find(args)
	if err != nil || c == nil {
		return c, err
	}

	if to, ok := c.Annotations[aliasTo]; ok {
		c, _, err = root.Find(append(strings.Fields(to), rest...))
	}

	return c, err
}

// aliasQuiet reports whether the run an old name made says nothing of the new name: a role's hooks and its bridge (isHookRun,
// as the new command's run set it) and the ticker read no notice.
func aliasQuiet(verb string, hook bool) bool {
	return hook || verb == "tick" || strings.HasSuffix(verb, " tick")
}

// aliasNoticeDue reports whether the old name was not told within aliasNoticeEvery in this crew, and marks it told now: a
// file per name under the crew's noise directory, its time the last notice, checked and set under a lock on the file
// itself, so one file stays per name. A crew file that is not there keeps no mark (nothing is made where there is no crew)
// and tells each time, as does a directory that cannot keep one.
func (a *app) aliasNoticeDue(old string, now time.Time) bool {
	path := a.crewPath()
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
	if fi, err := f.Stat(); err == nil && fi.Size() > 0 && now.Sub(fi.ModTime()).Abs() < aliasNoticeEvery {
		return false
	}

	if f.Truncate(0) == nil {
		if _, err := f.WriteAt([]byte("told\n"), 0); err == nil {
			_ = os.Chtimes(mark, now, now)
		}
	}

	return true
}
