package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
)

// The doctor's checks that several areas run, and the line each one adds (DoctorCheck).

// DoctorCheck is one line of the doctor's report.
type DoctorCheck struct {
	Name   string `json:"name"`
	Level  string `json:"level"` // ok, warn, fail
	Detail string `json:"detail"`
}

// ParkedAge is how old a parked item gets before doctor counts it.
const ParkedAge = 14 * 24 * time.Hour

// LookIn finds an executable the way a process with that PATH would.
func LookIn(path, name string) (string, error) {
	if strings.Contains(name, "/") {
		return exec.LookPath(name)
	}

	for _, d := range filepath.SplitList(path) {
		p := filepath.Join(d, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p, nil
		}
	}

	return "", exec.ErrNotFound
}

// HasClaudeRole reports whether a role of the crew runs Claude Code.
func HasClaudeRole(c *crew.Crew) bool {
	for _, r := range c.Roles {
		if r.IsClaude() {
			return true
		}
	}

	return false
}
