package cmd

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/reference"
	"github.com/iamnikolie/zmina/internal/shift"
)

// sshIntoZmina is an ssh command line that runs a zmina command on the far side: ssh, its options, a host, then zmina and a
// verb within the same line. An address (`ssh box sudo -iu ops zmina`) names no verb, and the rule's own `ssh <node> … zmina …`
// none either.
var sshIntoZmina = regexp.MustCompile("\\bssh\\s+(?:-\\S+\\s+)*[\\w@.<>-]+\\s[^|'`\\n]{0,80}?\\bzmina\\s+(?:--?[a-z]+\\S*\\s+)*[a-z]")

// flat is text as one line: the quote marks of markdown off, every run of white space one space.
func flat(text string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimPrefix(strings.TrimSpace(l), "> ")
	}

	return strings.Join(strings.Fields(strings.Join(lines, " ")), " ")
}

// The rule against ssh into another node's zmina is in the boot rule every dispatcher gets, the cockpit seat's brief and the
// Nodes section of the skill; and no text zmina gives an agent shows an ssh command line that runs zmina on another node.
func TestNoSSHIntoFarZmina(t *testing.T) {
	rule := shift.FarZminaRule

	assert.Contains(t, shift.RemoteRule, rule)
	assert.Contains(t, board.SeatBrief, rule)
	assert.Contains(t, flat(reference.Skill), flat(rule))

	nodes := reference.Skill[strings.Index(reference.Skill, "**Another crew is reached with"):]
	before := reference.Skill[:strings.Index(reference.Skill, "**Another crew is reached with")]
	assert.Contains(t, flat(before[strings.LastIndex(before, "**Never ssh into"):]+nodes[:200]), flat(rule),
		"in the Nodes section, next to zmina send")

	// The pattern finds what it is for, and leaves addresses and the rule's own example alone.
	for _, bad := range []string{"ssh box zmina work done W-3", "ssh -t box sudo -iu ops zmina --crew x task ls",
		"run `ssh box zmina send dispatcher hi`"} {
		assert.Regexp(t, sshIntoZmina, bad)
	}

	for _, fine := range []string{"'ssh box sudo -n -iu ops zmina'", "`ssh <node> … zmina …`", "today ssh, or any command line"} {
		assert.NotRegexp(t, sshIntoZmina, fine)
	}

	texts := map[string]string{"skill.md": reference.Skill, "planner.md": reference.Roles["planner"], "dev.md": reference.Roles["dev"], "reviewer.md": reference.Roles["reviewer"], "seatBrief": board.SeatBrief}

	for _, glob := range []string{"../internal/shift/*.go", "../examples/agents/*/AGENT.md"} {
		files, err := filepath.Glob(glob)
		require.NoError(t, err)
		require.NotEmpty(t, files, glob)

		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}

			raw, err := os.ReadFile(f)
			require.NoError(t, err)

			texts[f] = string(raw)
		}
	}

	for name, text := range texts {
		for _, line := range strings.Split(text, "\n") {
			assert.NotRegexp(t, sshIntoZmina, line, "%s tells an agent to run zmina over ssh", name)
		}
	}
}
