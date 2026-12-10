package doctor

import (
	"os"
	"path/filepath"
)

// The helpers in this file are copies of small helpers that cmd keeps because other commands use them too: age, clip,
// plural, days, quoteCommandArg, pinnedModel, self, roleRuntime, runtimeArticle and crewSessions.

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
