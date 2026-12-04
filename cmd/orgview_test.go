package cmd

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeBeta is node beta's command line: acme-lab's file is there, acme-office's second one, and labs; it answers ls, todo
// ls and task ls for the first two as JSON, with text that carries terminal escapes (a far crew's text is data), and
// labs' space log. It fails as ssh does when down is next to it; acme-lab's task ls knows no --json when old is.
const fakeBeta = `#!/bin/sh
dir=$(dirname "$0")
if [ -f "$dir/down" ]; then
  echo "ssh: connect to host beta port 22: Operation timed out" >&2
  exit 255
fi
case "$*" in
"node ls --json")
  echo '{"name":"beta","crews":["acme-lab","acme-office","labs"],"crew_files":{"acme-lab":"/srv/beta/.zmina/acme-lab/crew.yaml","acme-office":"/srv/beta/.zmina/acme-office/crew.yaml","labs":"/srv/beta/.zmina/labs/crew.yaml"}}' ;;
"--crew /srv/beta/.zmina/acme-office/crew.yaml ls --json")
  echo '[{"role":"dispatcher","state":"up"},{"role":"alex","state":"up"},{"role":"qa","state":"up"}]' ;;
"--crew /srv/beta/.zmina/acme-office/crew.yaml todo ls --json")
  echo '{"items":[{"id":"A-7","kind":"check","text":"sign the lease","created":"'$(date -u +%Y-%m-%dT%H:%M:%SZ)'"}],"later":[],"complete":true}' ;;
"--crew /srv/beta/.zmina/acme-office/crew.yaml task ls --json")
  printf '%s\n' '[{"id":"T-3","role":"alex","state":"open","created":"'$(date -u +%Y-%m-%dT%H:%M:%SZ)'","title":"paint the door"},{"id":"T-2","role":"alex","state":"done","created":"2026-01-01T00:00:00Z","title":"old"}]' ;;
"--crew /srv/beta/.zmina/labs/crew.yaml space log --limit 0 --json")
  printf '%s\n' '[{"rev":"4","crew":"labs","role":"qa","at":"2026-01-04T00:00:00Z","items":[{"action":"rm","path":"labs/gone.md"}]},{"rev":"3","crew":"labs","role":"qa","at":"2026-01-03T00:00:00Z","items":[{"action":"mv","from":"labs/a.md","path":"labs/b\u001b[2J.md"}]},{"rev":"2","crew":"labs","role":"qa","at":"2026-01-02T00:00:00Z","items":[{"action":"put","path":"common/c.md"}]},{"rev":"1","crew":"labs","role":"dev","at":"2026-01-01T00:00:00Z","items":[{"action":"put","path":"labs/a.md"},{"action":"put","path":"labs/gone.md"}]}]' ;;
"--crew /srv/beta/.zmina/acme-lab/crew.yaml ls --json")
  printf '%s\n' '[{"role":"dispatcher","state":"up"},{"role":"alex\u001b]0;owned\u0007","state":"up"},{"role":"qa","state":"down"}]' ;;
"--crew /srv/beta/.zmina/acme-lab/crew.yaml todo ls --json")
  if [ -f "$dir/partial" ]; then
    echo '{"items":[],"later":[],"complete":false,"problems":["ask A-9: unexpected end of JSON input"]}'; exit 0
  fi
  now=$(date -u +%Y-%m-%dT%H:%M:%SZ)
  printf '%s\n' '{"items":[{"id":"A-1","kind":"decision","decide":true,"role":"qa","title":"pay\u001b]0;owned\u0007 the\tbill","created":"'$now'"},{"id":"A-2","kind":"check","text":"look at it","created":"'$now'"},{"id":"A-3","kind":"decided"},{"id":"T-4","kind":"waiting"}],"later":[],"complete":true}' ;;
"--crew /srv/beta/.zmina/acme-lab/crew.yaml task ls --json")
  if [ -f "$dir/old" ]; then
    echo 'Error: unknown flag: --json' >&2; exit 1
  fi
  printf '%s\n' '[{"id":"T-7","role":"qa","state":"waiting","on":"dev","created":"'$(date -u +%Y-%m-%dT%H:%M:%SZ)'","title":"test the\u001b[31m lab"}]' ;;
*)
  echo "beta: unexpected $*" >&2; exit 2 ;;
esac
`

// fakeGamma is node gamma's command line, a zmina from before ls --json: it names its crews, then knows no flag it is
// asked for.
const fakeGamma = `#!/bin/sh
case "$*" in
"node ls --json")
  echo '{"name":"gamma","crews":["acme"],"crew_files":{"acme":"/srv/gamma/.zmina/acme/crew.yaml"}}' ;;
*)
  echo "Error: unknown flag: --json" >&2; exit 1 ;;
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

// betaWorld is nameWorld with node beta reached through fakeBeta and node gamma through fakeGamma: acme-lab runs on beta
// only, acme-office here and on beta, acme here and on gamma. It returns the folder of the nodes' command lines.
func betaWorld(t *testing.T) string {
	t.Helper()
	nameWorld(t)

	bin := t.TempDir()
	first := filepath.Join(os.Getenv("HOME"), ".zmina", "acme", "crew.yaml")

	for node, script := range map[string]string{"beta": fakeBeta, "gamma": fakeGamma} {
		require.NoError(t, os.WriteFile(filepath.Join(bin, node), []byte(script), 0o700))

		_, _, err := zm(t, first, "node", "peer", "add", node, "--cmd", filepath.Join(bin, node))
		require.NoError(t, err)
	}

	_, _, err := zm(t, first, "org", "set", "acme", "--member", "acme-office=alpha,beta", "--member", "acme=alpha,gamma")
	require.NoError(t, err)

	return bin
}

// zmina acme is the organization at a glance: each crew with a row per node it runs on, its roles up and its open asks
// there, the ones on beta and gamma asked over the owner's command line to that node; then the newest five shared files
// with their age. A node that does not answer, or whose zmina does not know what it is asked, is a row saying why, and
// the page still prints.
func TestOrgOverview(t *testing.T) {
	bin := betaWorld(t)

	_, _, err := zmLine("acme", "office", "todo", "add", "check the invoices", "--title", "invoices")
	require.NoError(t, err)
	_, _, err = zmLine("acme", "office", "todo", "add", "which supplier", "--rec", "the first", "--reason", "cheaper")
	require.NoError(t, err)
	_, _, err = zmLine("acme", "todo", "decided", "kept the old plan", "--reason", "it works")
	require.NoError(t, err)

	sharedWorld(t, time.Now())

	out, errOut, err := zmLine("acme")
	require.NoError(t, err, errOut)
	assert.Equal(t, "organization acme · rev 2 · home alpha\n"+
		"CREW    NODE   UP                           ASKS\n"+
		"acme    alpha  0                            0\n"+
		"acme    gamma  not read                     -\n"+
		"lab     beta   2: dispatcher, alex]0;owned  2\n"+
		"office  alpha  0                            2\n"+
		"office  beta   3: dispatcher, alex, qa      1\n"+
		"acme on gamma not read: gamma: zmina --crew /srv/gamma/.zmina/acme/crew.yaml ls --json: "+
		"Error: unknown flag: --json (a zmina there older than this one?)\n"+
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
		"acme    gamma  not read  -\n"+
		"lab     beta   not read  -\n"+
		"office  alpha  0         2\n"+
		"office  beta   not read  -\n"+
		"acme on gamma not read: gamma: zmina --crew /srv/gamma/.zmina/acme/crew.yaml ls --json: "+
		"Error: unknown flag: --json (a zmina there older than this one?)\n"+
		"lab not read: beta: ssh: connect to host beta port 22: Operation timed out\n"+
		"office on beta not read: beta: ssh: connect to host beta port 22: Operation timed out\n"+
		"shared files, newest first:\n")

	out, _, err = zmLine("solo")
	require.NoError(t, err)
	assert.Equal(t, "crew solo, in no organization\nCREW  NODE   UP  ASKS\nsolo  alpha  0   0\n", out, "a lone crew is an organization of one, with no shared space")
}

// An ask that does not read here, or a far list that says it is not complete, is never a quiet count: the row's asks
// say +? and a line under the table says why.
func TestOrgOverviewPartialAsks(t *testing.T) {
	bin := betaWorld(t)

	_, _, err := zmLine("acme", "office", "todo", "add", "check the invoices", "--title", "invoices")
	require.NoError(t, err)

	var broken []string

	require.NoError(t, filepath.WalkDir(os.Getenv("HOME"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Name() == "A-1.json" && strings.Contains(p, "acme-office") {
			broken = append(broken, p)
		}

		return err
	}))
	require.Len(t, broken, 1, "the ask's file")
	require.NoError(t, os.WriteFile(broken[0], []byte("{"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(bin, "partial"), nil, 0o600))

	out, _, err := zmLine("acme")
	require.NoError(t, err)
	assert.Contains(t, out, "lab     beta   2: dispatcher, alex]0;owned  0+?\n")
	assert.Contains(t, out, "office  alpha  0                            0+?\n")
	assert.Contains(t, out, "lab asks not all read: ask A-9: unexpected end of JSON input\n")
	assert.Contains(t, out, "office on alpha asks not all read: ask A-1: ", "a crew on several nodes names the node")
}

// A crew's task export is one line of the shared files, its tasks/ folder at the age of the newest card it still holds
// (a card removed since does not date it), and never takes a place of the five files the roles share.
func TestOrgOverviewTaskExports(t *testing.T) {
	betaWorld(t)

	now := time.Now()
	sharedWorld(t, now)

	dir := filepath.Join(os.Getenv("HOME"), ".zmina", "orgs", "acme")
	cards := []struct {
		ago          time.Duration
		crew, node   string
		action, path string
	}{
		{15 * time.Minute, "acme-lab", "beta", "put", "acme-lab/tasks/beta/T-1.md"},
		{10 * time.Minute, "acme-lab", "beta", "put", "acme-lab/tasks/beta/T-2.md"},
		{8 * time.Minute, "acme-office", "alpha", "put", "acme-office/tasks/alpha/T-1.md"},
		{5 * time.Minute, "acme-office", "beta", "put", "acme-office/tasks/beta/T-3.unavailable"},
		{2 * time.Minute, "acme-lab", "beta", "put", "acme-lab/tasks/beta/T-1.md"},
		{time.Minute, "acme-office", "alpha", "rm", "acme-office/tasks/alpha/T-1.md"},
	}

	f, err := os.OpenFile(filepath.Join(dir, "log.jsonl"), os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)

	for i, c := range cards {
		path := filepath.Join(dir, "shared", filepath.FromSlash(c.path))
		if c.action == "rm" {
			require.NoError(t, os.Remove(path))
		} else {
			require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
			require.NoError(t, os.WriteFile(path, []byte(c.path), 0o600))
		}

		raw, err := json.Marshal(map[string]any{"rev": fmt.Sprintf("%040x", 100+i), "op_id": fmt.Sprintf("%032x", 100+i),
			"role": "export", "node": c.node, "crew": c.crew, "at": now.Add(-c.ago),
			"items": []map[string]string{{"action": c.action, "path": c.path}}})
		require.NoError(t, err)
		_, err = f.Write(append(raw, '\n'))
		require.NoError(t, err)
	}

	require.NoError(t, f.Close())

	out, _, err := zmLine("acme")
	require.NoError(t, err)
	assert.Contains(t, out, "shared files, newest first:\n"+
		"  2m   acme-lab/tasks/, 2 task cards    acme-lab/export\n"+
		"  5m   acme-office/tasks/, 1 task card  acme-office/export\n"+
		"  20m  office/plan.md                   acme-office/alex\n"+
		"  1h   common/brief.md                  acme-office/dispatcher\n"+
		"  3h   lab/c.md                         acme-lab/qa\n"+
		"  30h  acme/b.md                        acme/alex\n"+
		"  2d   acme/a.md                        acme/dispatcher\n")
}
