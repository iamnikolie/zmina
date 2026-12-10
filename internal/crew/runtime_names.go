package crew

import "strings"

// PinnedModel is the model a Claude role's crew file names: model:, else the value of a --model among its args; "" when it
// names none.
func PinnedModel(r *Role) string {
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

// RoleRuntime is the role's runtime by name: claude, codex or antigravity.
func RoleRuntime(r *Role) string {
	switch {
	case r.IsCodex():
		return "codex"
	case r.IsAntigravity():
		return "antigravity"
	}

	return "claude"
}

// RuntimeArticle is a runtime as a sentence names it, with its article: "a Codex", "an Antigravity".
func RuntimeArticle(runtime string) string {
	switch runtime {
	case "codex":
		return "a Codex"
	case "antigravity":
		return "an Antigravity"
	}

	return "a Claude"
}
