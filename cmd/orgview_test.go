package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeBeta is node beta's command line: acme-lab's file is there; it answers ls and todo ls for it as JSON, with a
// role name that carries a terminal escape (a far crew's text is data). It fails as ssh does when down is next to it.
const fakeBeta = `#!/bin/sh
dir=$(dirname "$0")
if [ -f "$dir/down" ]; then
  echo "ssh: connect to host beta port 22: Operation timed out" >&2
  exit 255
fi
case "$*" in
"node ls --json")
  echo '{"name":"beta","crews":["acme-lab"],"crew_files":{"acme-lab":"/srv/beta/.zmina/acme-lab/crew.yaml"}}' ;;
"--crew /srv/beta/.zmina/acme-lab/crew.yaml ls --json")
  printf '%s\n' '[{"role":"dispatcher","state":"up"},{"role":"alex\u001b]0;owned\u0007","state":"up"},{"role":"qa","state":"down"}]' ;;
"--crew /srv/beta/.zmina/acme-lab/crew.yaml todo ls --json")
  echo '{"items":[{"id":"A-1","kind":"decision"},{"id":"A-2","kind":"check"},{"id":"A-3","kind":"decided"},{"id":"T-4","kind":"waiting"}],"later":[],"complete":true}' ;;
*)
  echo "beta: unexpected $*" >&2; exit 2 ;;
esac
`

// sharedWorld writes acme's copy of the shared space on this node: seven revisions, one file put twice and one
// removed, so the newest five kept files are named once each.
func sharedWorld(t *testing.T, now time.Time) {
	t.Helper()

	dir := filepath.Join(os.Getenv("HOME"), ".zmina", "orgs", "acme")

	for _, p := range []string{"office/plan.md", "office/old.md", "common/brief.md", "acme/a.md", "acme/b.md", "lab/c.md"} {
		path := filepath.Join(dir, "shared", filepath.FromSlash(p))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte(p), 0o600))
	}

	revs := []struct {
		ago        time.Duration
		crew, role string
		action     string
		path       string
	}{
		{90 * time.Hour, "acme-office", "alex", "put", "office/old.md"},
		{50 * time.Hour, "acme", "dispatcher", "put", "acme/a.md"},
		{30 * time.Hour, "acme", "alex", "put", "acme/b.md"},
		{5 * time.Hour, "acme-office", "alex", "put", "office/plan.md"},
		{3 * time.Hour, "acme-lab", "qa", "put", "lab/c.md"},
		{2 * time.Hour, "acme-lab", "qa", "rm", "lab/gone.md"},
		{90 * time.Minute, "acme-office", "dispatcher", "put", "common/brief.md"},
		{20 * time.Minute, "acme-office", "alex", "put", "office/plan.md"},
	}

	var log strings.Builder

	for i, r := range revs {
		raw, err := json.Marshal(map[string]any{"rev": fmt.Sprintf("%040x", i+1), "op_id": fmt.Sprintf("%032x", i+1), "role": r.role,
			"node": "alpha", "crew": r.crew, "at": now.Add(-r.ago), "items": []map[string]string{{"action": r.action, "path": r.path}}})
		require.NoError(t, err)
		log.Write(raw)
		log.WriteByte('\n')
	}

	require.NoError(t, os.WriteFile(filepath.Join(dir, "log.jsonl"), []byte(log.String()), 0o600))
}

// zmina acme is the organization at a glance: each crew with its node, its roles up and its open asks, the one on beta
// asked over the owner's command line to beta; then the newest five shared files with their age. A crew whose node
// does not answer is a row saying why, and the page still prints.
func TestOrgOverview(t *testing.T) {
	nameWorld(t)

	home := os.Getenv("HOME")
	first := filepath.Join(home, ".zmina", "acme", "crew.yaml")
	bin := t.TempDir()
	beta := filepath.Join(bin, "beta")
	require.NoError(t, os.WriteFile(beta, []byte(fakeBeta), 0o700))

	_, _, err := zm(t, first, "node", "peer", "add", "beta", "--cmd", beta)
	require.NoError(t, err)

	_, _, err = zmLine("acme", "office", "todo", "add", "check the invoices", "--title", "invoices")
	require.NoError(t, err)
	_, _, err = zmLine("acme", "office", "todo", "add", "which supplier", "--rec", "the first", "--reason", "cheaper")
	require.NoError(t, err)
	_, _, err = zmLine("acme", "todo", "decided", "kept the old plan", "--reason", "it works")
	require.NoError(t, err)

	sharedWorld(t, time.Now())

	out, errOut, err := zmLine("acme")
	require.NoError(t, err, errOut)
	assert.Equal(t, "organization acme · rev 1 · home alpha\n"+
		"CREW    NODE   UP                           ASKS\n"+
		"acme    alpha  0                            0\n"+
		"lab     beta   2: dispatcher, alex]0;owned  2\n"+
		"office  alpha  0                            2\n"+
		"shared files, newest first:\n"+
		"  20m  office/plan.md   acme-office/alex\n"+
		"  1h   common/brief.md  acme-office/dispatcher\n"+
		"  3h   lab/c.md         acme-lab/qa\n"+
		"  30h  acme/b.md        acme/alex\n"+
		"  2d   acme/a.md        acme/dispatcher\n", out)
	assert.NotContains(t, out, "\x1b", "a far crew's text is printed, never let reach the terminal")

	same, _, err := zmLine("org", "overview", "acme")
	require.NoError(t, err)
	assert.Equal(t, out, same, "zmina acme is zmina org overview acme")

	require.NoError(t, os.WriteFile(filepath.Join(bin, "down"), nil, 0o600))

	out, _, err = zmLine("acme")
	require.NoError(t, err, "a crew that does not answer is named, never the end of the page")
	assert.Contains(t, out, "CREW    NODE   UP        ASKS\n"+
		"acme    alpha  0         0\n"+
		"lab     beta   not read  -\n"+
		"office  alpha  0         2\n"+
		"lab not read: beta: ssh: connect to host beta port 22: Operation timed out\n"+
		"shared files, newest first:\n")

	out, _, err = zmLine("solo")
	require.NoError(t, err)
	assert.Equal(t, "crew solo, in no organization\nCREW  NODE   UP  ASKS\nsolo  alpha  0   0\n", out, "a lone crew is an organization of one, with no shared space")
}
