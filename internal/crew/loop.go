package crew

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// loopKeys are the keys of a loop block.
var loopKeys = []string{"repo", "install"}

// LoopInstallOff is the one install the loop has: none. What it merged is installed by hand.
const LoopInstallOff = "off"

// Loop is the crew's merge loop on one repository: a task of that repository whose last review accepted exactly its head
// is merged into local main by the ticker, with no model, after make verify passed on the merge. It installs nothing: install
// is by hand after a merge. Absent or off: nothing changes. Written `loop: {repo: <path>}`.
type Loop struct {
	// Repo is the repository, as written: a path, ~ and a path relative to the crew's dir taken (RepoPath).
	Repo string `yaml:"-"`
}

// On reports whether the crew has a loop.
func (l *Loop) On() bool { return l != nil && l.Repo != "" }

// UnmarshalYAML reads off, or a block with repo (required) and install, which may only be off: another key or value is an
// error, since a mistyped one would be a loop that merges other than it says, and an install it would not do.
func (l *Loop) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		if v := strings.TrimSpace(n.Value); v == "off" || v == "" {
			*l = Loop{}

			return nil
		}

		return fmt.Errorf("line %d: loop: %q: want off or {repo: <path>}", n.Line, n.Value)
	}

	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: loop: want off or {repo: <path>}", n.Line)
	}

	var out Loop

	for i := 0; i+1 < len(n.Content); i += 2 {
		key, value := n.Content[i], n.Content[i+1]
		if value.Kind != yaml.ScalarNode {
			return fmt.Errorf("line %d: loop %s is one value", value.Line, key.Value)
		}

		v := strings.TrimSpace(value.Value)

		switch key.Value {
		case "repo":
			out.Repo = v
		case "install":
			if v != LoopInstallOff {
				return fmt.Errorf("line %d: loop install is %s, not %q: the loop only merges; install by hand after a merge "+
					"(make install in the repository)", value.Line, LoopInstallOff, v)
			}
		default:
			return fmt.Errorf("line %d: loop has no key %q (%s)", key.Line, key.Value, strings.Join(loopKeys, ", "))
		}
	}

	if out.Repo == "" {
		return fmt.Errorf("line %d: loop needs repo: the repository it merges", n.Line)
	}

	*l = out

	return nil
}

// LoopRepo is the loop's repository as a path: absolute, clean, links followed; empty when the crew has no loop.
func (c *Crew) LoopRepo() string {
	if !c.Loop.On() {
		return ""
	}

	return ResolvePath(c.Dir, c.Loop.Repo)
}
