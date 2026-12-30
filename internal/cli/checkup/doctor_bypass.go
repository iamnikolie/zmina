package checkup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
)

// managedDir is where the machine's administrator keeps the settings of Claude Code that win over everyone's.
func managedDir() string {
	if runtime.GOOS == "darwin" {
		return "/Library/Application Support/ClaudeCode"
	}

	return "/etc/claude-code"
}

// checkBypass says what keeps the Claude roles that start in bypass from running in it: the machine's managed settings, or a run as
// root, where claude refuses the mode.
func checkBypass(c *crew.Crew, managed string, uid int, add func(name, level, format string, args ...any)) {
	if _, err := c.Layout().ReadBypass(); err != nil {
		add("bypass", "warn", "%v — the roles start as if it were off; zmina bypass on, off or --clear writes it anew", err)
	}

	var roles []string

	for _, n := range c.Names() {
		if r, _ := (&shift.Shift{Crew: c}).StartsIn(c.Roles[n]); r.IsClaude() && r.Bypasses() {
			roles = append(roles, n)
		}
	}

	if len(roles) == 0 {
		return
	}

	who := strings.Join(roles, ", ")

	if file := forbidsBypass(managed); file != "" {
		add("bypass", "warn", "%s forbids bypass (disableBypassPermissionsMode): these roles ask for permission all the same: %s", file, who)
	}

	if uid == 0 {
		add("bypass", "warn", "zmina runs as root, where claude refuses to bypass permissions: %s do not start; run the crew as another user", who)
	}
}

// forbidsBypass is the managed settings file under dir that forbids bypass, "" for none.
func forbidsBypass(dir string) string {
	files, _ := filepath.Glob(filepath.Join(dir, "managed-settings.d", "*.json"))

	for _, f := range append([]string{filepath.Join(dir, "managed-settings.json")}, files...) {
		raw, err := os.ReadFile(f)
		if err != nil {
			continue
		}

		var set struct {
			Permissions struct {
				Disable string `json:"disableBypassPermissionsMode"`
			} `json:"permissions"`
		}

		if json.Unmarshal(raw, &set) == nil && set.Permissions.Disable == "disable" {
			return f
		}
	}

	return ""
}
