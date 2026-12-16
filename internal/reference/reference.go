// Package reference is the text zmina ships for agents: the reference zmina skill prints, one file a section under
// skill/ (skill_<order>_<topic>.md, the intro first, joined in their names' order), and the role texts under roles/
// that a role runs by with builtin: (planner, dev, reviewer), crew-neutral, printed whole. Two changes to different
// sections never touch one file, so they never conflict.
package reference

import (
	"embed"
	"strings"
)

//go:embed skill/skill_*.md
var skillFiles embed.FS

//go:embed roles/planner.md
var planner string

//go:embed roles/dev.md
var dev string

//go:embed roles/reviewer.md
var reviewer string

// Skill is the whole reference: the section files joined in their names' order.
var Skill = join(skillFiles, "skill")

// Roles are the role texts zmina ships, by the builtin: name a role runs them by (crew.Builtins).
var Roles = map[string]string{"planner": planner, "dev": dev, "reviewer": reviewer}

// join is the files of dir in fsys joined in their names' order (ReadDir sorts them).
func join(fsys embed.FS, dir string) string {
	entries, err := fsys.ReadDir(dir)
	if err != nil {
		panic("zmina: the embedded reference: " + err.Error())
	}

	var b strings.Builder

	for _, e := range entries {
		raw, err := fsys.ReadFile(dir + "/" + e.Name())
		if err != nil {
			panic("zmina: the embedded reference: " + err.Error())
		}

		b.Write(raw)
	}

	return b.String()
}
