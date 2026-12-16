package cmd

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// execWithoutDeadline are the files that may call exec.Command (no context, so no deadline), each because nothing
// waits for the program, the owner's terminal drives it and it ends by their hand, or the process that waits for it
// holds the deadline and ends it from outside. Every other external program
// runs through exec.CommandContext with a deadline (runTool, the lesson package's git and seat calls, the doctor's
// version reads), so a program that never answers cannot hold a beat or a command for good. A new line here needs
// that reason in this comment.
var execWithoutDeadline = map[string]string{
	"internal/cli/shifting/attach.go":     "the owner's terminal is attached to the role; it ends by their hand (the command is only built here)",
	"internal/cli/procs.go":               "SpawnDetached: started detached and never waited for; the turn's end ends itself within turnEndWait",
	"internal/lesson/crew.go":             "the daily run started detached and never waited for; its own git and seat calls end",
	"internal/learn/weekly.go":            "the weekly pass started detached and never waited for; its seat has SeatTimeout, its git calls end",
	"internal/cli/learning/memory.go":     "the memory pass started detached and never waited for; its seat has SeatTimeout",
	"internal/cli/cockpit/plain.go":       "the plain text's run started detached and never waited for; its seat has plainTimeout",
	"internal/cli/checkup/gocache.go":     "the delete of the trimmed cache's trash, started detached and never waited for; rm ends",
	"internal/cli/working/loop.go":        "the merge loop's pass is started detached and never waited for; its own calls have deadlines",
	"internal/cli/working/worktree_gc.go": "the worktree sweep's pass is started detached and never waited for; its git calls have Timeout",
	"internal/cli/cockpit/ui.go":          "the browser opener is started and never waited for",
	"internal/codex/runner.go":            "the App Server is a long-lived child by design; closing its pipe ends it, then a kill",
	"internal/antigravity/runner.go":      "agy acp is a long-lived child by design; closing its stdin ends it, then a kill of its group",
	"tools/uidev/main.go":                 "make ui-dev in the owner's terminal: its build and its server end by their hand (Ctrl-C)",
	"tools/testshard/main.go":             "a go command's guard: testshard's deadline ends its group; it ends the group when testshard dies",
}

// Directories other work owns; their calls are checked there.
var execSkipDirs = map[string]bool{"internal/shift": true, "internal/tmux": true, "internal/mesh": true}

func TestExecCommandOnlyWhereNothingWaits(t *testing.T) {
	root := ".."

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)

		if d.IsDir() {
			if execSkipDirs[rel] || d.Name() == ".git" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}

			return nil
		}

		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
			return nil
		}

		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}

		if strings.Contains(string(raw), "exec.Command(") {
			if _, ok := execWithoutDeadline[rel]; !ok {
				t.Errorf("%s calls exec.Command, which has no deadline: use exec.CommandContext with one (host.RunTool), "+
					"or list the file in execWithoutDeadline with the reason nothing waits for it", rel)
			}
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	for rel := range execWithoutDeadline {
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil || !strings.Contains(string(raw), "exec.Command(") {
			t.Errorf("%s is listed in execWithoutDeadline but no longer calls exec.Command: remove it from the list", rel)
		}
	}
}
