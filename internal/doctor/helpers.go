package doctor

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
)

// The helpers in this file are copies of small helpers that cmd keeps because other commands use them too: age, clip,
// plural, days, quoteCommandArg, pinnedModel, self, roleRuntime, runtimeArticle and crewSessions.

func age(d time.Duration) string {
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}

	return string(r[:n-1]) + "…"
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}

	return many
}

// days is a whole number of days, as "7 days".
func days(d time.Duration) string { return fmt.Sprintf("%d days", int(d/(24*time.Hour))) }

func quoteCommandArg(v string) string { return "'" + strings.ReplaceAll(v, "'", "'\"'\"'") + "'" }

// pinnedModel is the model a Claude role's crew file names: model:, else the value of a --model among its args; "" when it
// names none.
func pinnedModel(r *crew.Role) string {
	if r.Model != "" {
		return r.Model
	}

	for i, a := range r.Args {
		if v, ok := strings.CutPrefix(a, "--model="); ok {
			return v
		}

		if a == "--model" && i+1 < len(r.Args) {
			return r.Args[i+1]
		}
	}

	return ""
}

func self() string {
	path, err := os.Executable()
	if err != nil {
		return ""
	}

	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}

	return path
}

// roleRuntime is the role's runtime by name: claude, codex or antigravity.
func roleRuntime(r *crew.Role) string {
	switch {
	case r.IsCodex():
		return "codex"
	case r.IsAntigravity():
		return "antigravity"
	}

	return "claude"
}

// runtimeArticle is a runtime as a sentence names it, with its article: "a Codex", "an Antigravity".
func runtimeArticle(runtime string) string {
	switch runtime {
	case "codex":
		return "a Codex"
	case "antigravity":
		return "an Antigravity"
	}

	return "a Claude"
}

// crewSessions maps the crew's session names to the role or instance each runs and the row it is counted under:
// zm-dev to dev, zm-dev-2 to dev#2 under dev.
func crewSessions(c *crew.Crew) map[string][2]string {
	out := map[string][2]string{}

	for _, name := range c.Names() {
		r := c.Roles[name]
		out[r.Session] = [2]string{name, name}

		for n := 2; n <= crew.MaxInstance; n++ {
			out[r.Session+"-"+strconv.Itoa(n)] = [2]string{name + "#" + strconv.Itoa(n), name}
		}
	}

	return out
}
