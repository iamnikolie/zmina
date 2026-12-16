package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/iamnikolie/zmina/internal/fsx"
)

type tickRepeat struct {
	Line    string `json:"line"`
	Repeats uint64 `json:"repeats"`
	Shown   uint64 `json:"shown"`
}

// foldTickLines keeps one consecutive run, not a growing catalogue of every line ever printed. Counts at powers
// of two bound the log while a failure lasts; its final count is printed when another line arrives.
func foldTickLines(dir string, lines []string) []string {
	if len(lines) == 0 {
		return nil
	}
	lock, err := os.OpenFile(filepath.Join(dir, "tick-lines.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return lines
	}
	defer func() { _ = lock.Close() }()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return lines
	}
	path := filepath.Join(dir, "tick-lines.json")
	var prev tickRepeat
	raw, _ := os.ReadFile(path)
	_ = json.Unmarshal(raw, &prev)
	var out []string
	summary := func() {
		out = append(out, fmt.Sprintf("previous line repeated %d times: %s", prev.Repeats, prev.Line))
		prev.Shown = prev.Repeats
	}
	for _, line := range lines {
		if line != prev.Line {
			if prev.Repeats > prev.Shown {
				summary()
			}
			out = append(out, line)
			prev = tickRepeat{Line: line}
			continue
		}
		prev.Repeats++
		if prev.Repeats&(prev.Repeats-1) == 0 {
			summary()
		}
	}
	raw, err = json.Marshal(prev)
	if err != nil || fsx.WriteFile(path, append(raw, '\n'), 0600) != nil {
		return lines
	}
	return out
}
