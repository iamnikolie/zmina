package cmd

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// zmina acme tasks and zmina acme asks list the rows of every member crew on every node it runs on, its short and the
// node first: the crews here read here, those on beta and gamma over the owner's command line to that node. Far text is
// data, printed without control characters. A node that does not answer, or whose zmina does not know the flag, is a
// line under the table, and the list still prints.
func TestOrgTasksAndAsks(t *testing.T) {
	bin := betaWorld(t)

	_, _, err := zmLine("acme", "office", "todo", "add", "check the invoices", "--title", "invoices")
	require.NoError(t, err)
	_, _, err = zmLine("acme", "todo", "decided", "kept the old plan", "--reason", "it works")
	require.NoError(t, err)
	_, errOut, err := zmLine("acme", "office", "task", "new", "alex", "--title", "fix the door", "fix the door")
	require.NoError(t, err, errOut)

	out, errOut, err := zmLine("acme", "tasks")
	require.NoError(t, err, errOut)
	assert.Regexp(t, regexp.MustCompile(`^CREW +NODE +ID +ROLE +STATE +AGE +WORK\n`+
		`lab +beta +T-7 +qa +waiting on dev +0m +test the\[31m lab\n`+
		`office +alpha +T-1 +alex +open +0m +fix the door\n`+
		`office +beta +T-3 +alex +open +0m +paint the door\n`+
		`acme on gamma not read: gamma: zmina --crew /srv/gamma/.zmina/acme/crew.yaml task ls --json: `+
		`Error: unknown flag: --json \(a zmina there older than this one\?\)\n$`), out,
		"a crew on two nodes lists the rows of each; a done task is not listed")

	same, _, err := zmLine("org", "tasks", "acme")
	require.NoError(t, err)
	assert.Equal(t, out, same, "zmina acme tasks is zmina org tasks acme")

	out, errOut, err = zmLine("acme", "asks")
	require.NoError(t, err, errOut)
	assert.Regexp(t, regexp.MustCompile(`^CREW +NODE +ID +KIND +AGE +ROLE +ASK\n`+
		`lab +beta +A-1 +decision! +0m +qa +pay\]0;owned the bill\n`+
		`lab +beta +A-2 +check +0m +- +look at it\n`+
		`office +alpha +A-1 +check +0m +\S+ +invoices\n`+
		`office +beta +A-7 +check +0m +- +sign the lease\n`+
		`acme on gamma not read: gamma: zmina --crew /srv/gamma/.zmina/acme/crew.yaml ls --json: .*\n$`), out,
		"decided items and waiting tasks are not asks")
	assert.NotContains(t, out, "\x1b")
	assert.NotContains(t, out, "\x07")

	require.NoError(t, os.WriteFile(filepath.Join(bin, "old"), nil, 0o600))

	out, _, err = zmLine("acme", "tasks")
	require.NoError(t, err, "a far zmina that does not know the flag is named, never the end of the list")
	assert.Contains(t, out, "office  alpha  T-1")
	assert.Contains(t, out, "office  beta   T-3")
	assert.Contains(t, out, "\nlab not read: beta: zmina --crew /srv/beta/.zmina/acme-lab/crew.yaml task ls --json: "+
		"Error: unknown flag: --json (a zmina there older than this one?)\n")

	require.NoError(t, os.WriteFile(filepath.Join(bin, "down"), nil, 0o600))

	out, _, err = zmLine("acme", "asks")
	require.NoError(t, err)
	assert.Contains(t, out, "office  alpha  A-1")
	assert.NotContains(t, out, "A-7")
	assert.Contains(t, out, "\nlab not read: beta: ssh: connect to host beta port 22: Operation timed out\n")
	assert.Contains(t, out, "\noffice on beta not read: beta: ssh: connect to host beta port 22: Operation timed out\n")

	out, _, err = zmLine("solo", "tasks")
	require.NoError(t, err)
	assert.Equal(t, "no active tasks\n", out, "a lone crew is an organization of one")
}

// zmina acme files lists the shared space as this node's copy has it, newest first, each file with the crew that
// changed it last; a node with no member crew reads the copy of one on another node.
func TestOrgFiles(t *testing.T) {
	betaWorld(t)
	sharedWorld(t, time.Now())

	out, errOut, err := zmLine("acme", "files")
	require.NoError(t, err, errOut)
	assert.Equal(t, "CREW    AGE  ROLE        FILE\n"+
		"office  20m  alex        office/plan.md\n"+
		"office  1h   dispatcher  common/brief.md\n"+
		"lab     3h   qa          lab/c.md\n"+
		"acme    30h  alex        acme/b.md\n"+
		"acme    2d   dispatcher  acme/a.md\n"+
		"office  3d   alex        office/old.md\n", out)

	_, _, err = zm(t, filepath.Join(os.Getenv("HOME"), ".zmina", "acme", "crew.yaml"), "org", "set", "labs", "--home", "beta", "--member", "labs=beta")
	require.NoError(t, err)

	out, errOut, err = zmLine("labs", "files")
	require.NoError(t, err, errOut)
	assert.Regexp(t, regexp.MustCompile(`^CREW +AGE +ROLE +FILE\n`+
		`labs +\d+d +qa +labs/b\[2J\.md\n`+
		`labs +\d+d +qa +common/c\.md\n$`), out, "a move carries the file, a removal takes it away, and the far text is printed plain")

	out, errOut, err = zmLine("labs")
	require.NoError(t, err, errOut)
	assert.Regexp(t, regexp.MustCompile(`\nshared files, newest first:\n`+
		` +\d+d +labs/b\[2J\.md +labs/qa\n`+
		` +\d+d +common/c\.md +labs/qa\n$`), out, "the overview reads the space where zmina <org> files does: the far copy here")

	_, _, err = zmLine("solo", "files")
	require.ErrorContains(t, err, "crew solo is in no organization: it has no shared space")
}
