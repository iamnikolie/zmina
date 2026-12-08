package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// zm runs one command line against a crew file, as a fresh process would.
func zm(t *testing.T, crewFile string, args ...string) (string, string, error) {
	t.Helper()

	var out, errb bytes.Buffer

	root := NewRoot(&out, &errb)
	root.SetArgs(append([]string{"--crew", crewFile}, args...))
	err := root.Execute()

	return out.String(), errb.String(), err
}

// fakeClaude prints its arguments and an input line (a ❯ under a rule), logs every line it takes to typed.log next
// to itself, echoes it and ends on /exit. C-c drops what is typed and draws a fresh input line, as Claude Code does.
// bash, not sh: dash (Debian's sh) runs the INT trap only once read returns, so C-c would draw nothing.
const fakeClaude = `#!/usr/bin/env bash
echo "claude $*"
prompt() { printf '───\n❯ '; }
trap 'echo; prompt' INT
prompt
while :; do
  read l || { [ $? -gt 128 ] && continue; exit 0; }
  echo "$l" >> "$(dirname "$0")/typed.log"
  [ "$l" = /exit ] && exit 0
  echo "got: $l"
  prompt
done
`

// testCrew writes a crew file in a temp dir with its own tmux server and a fake claude (fakeClaude), and returns
// its path. The tmux server is killed after the test.
func testCrew(t *testing.T, roles string) string {
	t.Helper()
	// Tests must not discover the operator's mesh or crew files through HOME.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("ZMINA_ROLE", "")

	dir := t.TempDir()
	name := fmt.Sprintf("t%d", time.Now().UnixNano()%1_000_000_000)

	claude := filepath.Join(dir, "claude")
	require.NoError(t, os.WriteFile(claude, []byte(fakeClaude), 0o700))

	path := filepath.Join(dir, "crew.yaml")
	require.NoError(t, os.WriteFile(path, []byte(fmt.Sprintf(`name: %s
namespace: %s
dir: %s
claude: %s
remote_control: false
roles:
  dispatcher:
    boot: hello
%s`, name, filepath.Join(dir, "ns"), dir, claude, roles)), 0o600))

	t.Cleanup(func() { tmux.KillServer("zmina-" + name) })

	// The fake claude keeps no transcripts: a resume test names any session it likes. TestUpResumeThatEndsAtOnce puts
	// the real check back.
	keep := hasTranscript
	hasTranscript = func(string, string) bool { return true }
	t.Cleanup(func() { hasTranscript = keep })

	// The free space of the machine the tests run on is no business of theirs: a crew has room unless a test says not.
	keepFree := diskFree
	diskFree = func(string) (diskSpace, error) { return diskSpace{Free: 200 << 30, Total: 500 << 30, ID: "test"}, nil }
	t.Cleanup(func() { diskFree = keepFree })

	return path
}

func TestWatchDryRunWritesNothing(t *testing.T) {
	crewFile := testCrew(t, `watch:
  ci-red:
    kind: exec
    every: 5m
    baseline: false
    run: "printf '%s\n' '{\"key\":\"main\",\"fingerprint\":\"red\",\"text\":\"pipeline red\"}' '{\"key\":\"dev\",\"fingerprint\":\"1\",\"text\":\"x\"}'"
`)

	out, _, err := zm(t, crewFile, "watch", "run", "--dry-run", "ci-red")
	require.NoError(t, err)
	assert.Equal(t, "note         main  ci-red: pipeline red\nnote         dev  ci-red: x\n", out,
		"every event with its fate")
	assert.NoFileExists(t, filepath.Join(filepath.Dir(crewFile), "state.json"), "a dry run writes no state")
}

func TestAckUnknownIDWarnsAndExitsZero(t *testing.T) {
	crewFile := testCrew(t, "")

	out, errOut, err := zm(t, crewFile, "ack", "S-9")
	require.NoError(t, err, "a re-ack after a renote or a brief is not an error")
	assert.Equal(t, "nothing acked\n", out)
	assert.Contains(t, errOut, "zmina ack: S-9 waits for no ack")

	_, _, err = zm(t, crewFile, "ack")
	require.Error(t, err, "ids or --all")
}

func TestHookSource(t *testing.T) {
	assert.Equal(t, "compact", readHook(strings.NewReader(`{"session_id":"x","source":"compact"}`)).Source)
	assert.True(t, trimmed(readHook(strings.NewReader(`{"source":"clear"}`)).Source))
	assert.False(t, trimmed(readHook(strings.NewReader(`{"source":"startup"}`)).Source), "a start's boot line is there")
	assert.False(t, trimmed(readHook(strings.NewReader(`{"source":"resume"}`)).Source))
	assert.Empty(t, readHook(strings.NewReader("")).Source, "run by hand")
	assert.Empty(t, readHook(strings.NewReader("not json")).Source)
}

func TestWatchLsAndAck(t *testing.T) {
	crewFile := testCrew(t, `watch:
  ci-red:
    kind: exec
    every: 5m
    baseline: false
    run: "printf '%s\n' '{\"key\":\"main\",\"fingerprint\":\"red\",\"text\":\"pipeline red\",\"url\":\"https://example.com/p/1\"}'"
`)

	_, _, err := zm(t, crewFile, "watch", "run", "ci-red")
	require.NoError(t, err)

	out, _, err := zm(t, crewFile, "watch", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "KEYS  HELD  PENDING")
	assert.Regexp(t, `ci-red .* 1\s+0\s+1\n`, out)
	assert.Contains(t, out, "ci-red, waiting on an ack:\n  main  since ")
	assert.Contains(t, out, "pipeline red https://example.com/p/1")

	_, _, err = zm(t, crewFile, "watch", "ack", "ci-red")
	require.Error(t, err, "keys, urls or --all")

	out, _, err = zm(t, crewFile, "watch", "ack", "ci-red", "https://example.com/p/1")
	require.NoError(t, err)
	assert.Equal(t, "ci-red: acked main\n", out)

	out, _, err = zm(t, crewFile, "watch", "ls", "--json")
	require.NoError(t, err)
	assert.NotContains(t, out, `"unacked"`)

	out, _, err = zm(t, crewFile, "watch", "ack", "ci-red", "--all")
	require.NoError(t, err)
	assert.Equal(t, "ci-red: nothing waits on an ack\n", out)
}

func TestTaskWorktreeFlow(t *testing.T) {
	crewFile := testCrew(t, "  dev:\n")
	repo := filepath.Join(filepath.Dir(crewFile), "api")
	git := func(dir string, args ...string) {
		t.Helper()

		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=t@t", "-c", "user.name=t"},
			args...)...).CombinedOutput()
		require.NoError(t, err, string(out))
	}

	require.NoError(t, os.MkdirAll(repo, 0o700))
	git(repo, "init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a"), []byte("a"), 0o600))
	git(repo, "add", ".")
	git(repo, "commit", "-q", "-m", "a")

	out, _, err := zm(t, crewFile, "task", "new", "dev", "--repo", "api", "--worktree", "fix the login")
	require.NoError(t, err)
	assert.Contains(t, out, "T-1 · dev · worktree ")
	assert.Contains(t, out, "-t-1 from main", "a named crew's branch carries its name")

	wt := strings.Fields(strings.SplitN(out, "worktree ", 2)[1])[0]
	require.NoError(t, os.WriteFile(filepath.Join(wt, "b"), []byte("b"), 0o600))

	_, _, err = zm(t, crewFile, "task", "done", "1")
	require.ErrorContains(t, err, "uncommitted changes")

	git(wt, "add", ".")
	git(wt, "commit", "-q", "-m", "b")

	out, _, err = zm(t, crewFile, "task", "done", "T-1", "--note", "shipped")
	require.NoError(t, err)
	assert.Equal(t, "T-1 · dev · done\n", out)

	out, _, err = zm(t, crewFile, "task", "gc")
	require.NoError(t, err)
	assert.Contains(t, out, "kept: branch")

	branch := strings.TrimSpace(strings.Split(strings.Split(string(mustRead(t, filepath.Join(filepath.Dir(crewFile),
		"tasks", "T-1.json"))), `"branch": "`)[1], `"`)[0])
	git(repo, "merge", "-q", "--ff-only", branch)

	out, _, err = zm(t, crewFile, "task", "gc")
	require.NoError(t, err)
	assert.Contains(t, out, "T-1: removed")

	out, _, err = zm(t, crewFile, "task", "show", "1")
	require.NoError(t, err)
	assert.Contains(t, out, "note: shipped")
	assert.Contains(t, out, "worktree removed")

	out, _, err = zm(t, crewFile, "log", "--task", "1")
	require.NoError(t, err)
	assert.Contains(t, out, "new: fix the login")
}

func TestSeatFlow(t *testing.T) {
	crewFile := testCrew(t, "")

	_, _, err := zm(t, crewFile, "seat", "add", "temp", "--about", "a temp seat", "--expires", "3d")
	require.NoError(t, err)

	_, _, err = zm(t, crewFile, "seat", "set", "temp", "model=opus", "remote_control=true")
	require.NoError(t, err)

	body := string(mustRead(t, crewFile))
	assert.Contains(t, body, "remote_control: true")
	assert.Contains(t, body, "model: opus")

	_, _, err = zm(t, crewFile, "seat", "set", "temp", "remote_control=maybe")
	require.Error(t, err)

	out, _, err := zm(t, crewFile, "ls", "--json")
	require.NoError(t, err)
	assert.Contains(t, out, `"role": "temp"`)

	_, _, err = zm(t, crewFile, "seat", "rm", "temp")
	require.NoError(t, err)
	assert.NotContains(t, string(mustRead(t, crewFile)), "temp:")
}

func TestBrokenStateBlocksWritesNotLooks(t *testing.T) {
	crewFile := testCrew(t, "  dev:\n")
	state := filepath.Join(filepath.Dir(crewFile), "state.json")
	require.NoError(t, os.WriteFile(state, []byte(`{"version": 2, "roles": {`), 0o600))

	_, _, err := zm(t, crewFile, "send", "--when-idle", "dev", "hi")
	require.ErrorContains(t, err, "zmina sys state recover")

	out, errOut, err := zm(t, crewFile, "ls")
	require.NoError(t, err, "a look still works")
	assert.Contains(t, out, "dev")
	assert.Contains(t, errOut, "unreadable")

	out, _, err = zm(t, crewFile, "state", "recover")
	require.NoError(t, err)
	assert.Contains(t, out, "state.json.broken-")

	_, _, err = zm(t, crewFile, "send", "--when-idle", "dev", "hi")
	require.NoError(t, err)

	out, _, err = zm(t, crewFile, "queue", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "inbox    hi")
}

func TestNoteIfUpExitsThree(t *testing.T) {
	crewFile := testCrew(t, "")

	_, _, err := zm(t, crewFile, "note", "--if-up", "--from", "mr-watch", "!35")

	var ee *exitError
	require.True(t, errors.As(err, &ee))
	assert.Equal(t, exitDown, ee.code)

	out, _, err := zm(t, crewFile, "note", "--from", "mr-watch", "!35")
	require.NoError(t, err)
	assert.Contains(t, out, "queued")
}

func TestStartStopWithRealTmux(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux")
	}

	crewFile := testCrew(t, "  dev:\n    boot: hi dev\n")

	out, _, err := zm(t, crewFile, "start")
	require.NoError(t, err)
	assert.Contains(t, out, "shift started")

	_, _, err = zm(t, crewFile, "up", "dev")
	require.NoError(t, err)

	out, _, err = zm(t, crewFile, "ls", "--wide")
	require.NoError(t, err)
	assert.Regexp(t, `dev\s+\S+-dev\s+up`, out)

	out, _, err = zm(t, crewFile, "ls")
	require.NoError(t, err)
	assert.Regexp(t, `(?m)^dev\s+up`, out)
	assert.NotContains(t, out, "-dev", "compact: no session column")

	require.Eventually(t, func() bool {
		out, _, err = zm(t, crewFile, "peek", "dev", "-n", "40")
		return err == nil && strings.Contains(out, "--name")
	}, 15*time.Second, 100*time.Millisecond)
	require.Eventually(t, func() bool { text, _, _ := zm(t, crewFile, "peek", "dispatcher"); return strings.Contains(text, "❯") }, 15*time.Second, 100*time.Millisecond)

	assert.Contains(t, out, `claude --settings {"crossSessionInbound":"accept","hooks":`,
		"socket delivery: zmina's settings let other sessions' messages in")
	assert.NotContains(t, out, "--remote-control", "remote_control: false")

	out, _, err = zm(t, crewFile, "stop")
	require.NoError(t, err)
	assert.Contains(t, out, "shift stopped")
	assert.Contains(t, out, "dev down")
	assert.Contains(t, out, "dispatcher down")

	out, _, err = zm(t, crewFile, "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "STOPPED")

	out, _, err = zm(t, crewFile, "tick")
	require.NoError(t, err)
	assert.NotContains(t, out, "started dispatcher", "a stopped shift starts nothing")
}

func TestDoctorReports(t *testing.T) {
	crewFile := testCrew(t, "")
	dir := filepath.Dir(crewFile)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "claude"),
		[]byte("#!/bin/sh\necho '--name --resume --remote-control --model'\n"), 0o700))

	out, _, err := zm(t, crewFile, "doctor")
	assert.Contains(t, out, "ok    crew")
	assert.Contains(t, out, "ok    claude")
	assert.Contains(t, out, "warn  registry")
	assert.Contains(t, out, "warn  ticker")
	assert.Contains(t, out, "ok    lock")
	assert.Contains(t, out, "ok    boot      zmina's rules at a fresh start: ")
	assert.Contains(t, out, "ok    boot      skill list not trimmed")
	assert.Regexp(t, `ok +asks +readable`, out)
	assert.NoError(t, err, "warnings only")

	// An ask file that does not read is on no list: doctor names it.
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "asks"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "asks", "A-1.json"), nil, 0o600))

	out, _, _ = zm(t, crewFile, "doctor")
	assert.Regexp(t, `warn +asks +ask A-1: unexpected end of JSON input \(on no list until mended\)`, out)

	require.NoError(t, os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\necho '--model'\n"), 0o700))

	out, _, err = zm(t, crewFile, "doctor")
	assert.Contains(t, out, "fail  claude")
	assert.Error(t, err)
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()

	raw, err := os.ReadFile(path)
	require.NoError(t, err)

	return raw
}

func TestUpWithTask(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux")
	}

	crewFile := testCrew(t, "  dev:\n")
	repo := filepath.Join(filepath.Dir(crewFile), "api")

	require.NoError(t, os.MkdirAll(repo, 0o700))

	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"commit", "-q", "--allow-empty", "-m", "a"}} {
		out, err := exec.Command("git", append([]string{"-C", repo, "-c", "user.email=t@t", "-c", "user.name=t"},
			args...)...).CombinedOutput()
		require.NoError(t, err, string(out))
	}

	out, _, err := zm(t, crewFile, "task", "new", "dev", "--repo", "api", "--worktree", "fix the login")
	require.NoError(t, err)
	wt := strings.Fields(strings.SplitN(out, "worktree ", 2)[1])[0]

	out, _, err = zm(t, crewFile, "up", "dev", "--as", "2", "--task", "1")
	require.NoError(t, err)
	assert.Contains(t, out, "T-1 handed to dev#2")

	out, _, err = zm(t, crewFile, "ls", "--json")
	require.NoError(t, err)
	assert.Contains(t, out, `"dir": "`+wt+`"`, "started in the task's worktree")

	out, _, err = zm(t, crewFile, "queue", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "[zmina T-1] Read handoff packet")
	assert.NotContains(t, out, "fix the login")

	out, _, err = zm(t, crewFile, "task", "show", "1")
	require.NoError(t, err)
	assert.Contains(t, out, "dev#2")

	_, _, err = zm(t, crewFile, "task", "done", "1", "--force")
	require.NoError(t, err)

	_, _, err = zm(t, crewFile, "up", "dev", "--as", "3", "--task", "1")
	assert.ErrorContains(t, err, "only an active task gets a seat")
}

func TestDownAsEndsOnlyTheCopy(t *testing.T) {
	crewFile := testCrew(t, "  dev:\n")
	_, _, err := zm(t, crewFile, "up", "dev")
	require.NoError(t, err)
	_, _, err = zm(t, crewFile, "up", "dev", "--as", "2")
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		out, _, _ := zm(t, crewFile, "peek", "dev#2")
		return strings.Contains(out, "❯")
	}, 15*time.Second, 100*time.Millisecond)

	out, _, err := zm(t, crewFile, "down", "dev", "--as", "2")
	require.NoError(t, err)
	assert.Contains(t, out, "dev#2 down")
	out, _, err = zm(t, crewFile, "ls", "--json")
	require.NoError(t, err)
	var roles []struct {
		Role  string `json:"role"`
		State string `json:"state"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &roles))
	for _, r := range roles {
		assert.NotEqual(t, "dev#2", r.Role)
		if r.Role == "dev" {
			assert.Equal(t, "up", r.State)
		}
	}

	for _, args := range [][]string{
		{"dev", "--as", "0"}, {"dev", "--as", "1"}, {"dev", "--as", "10"},
		{"dev", "--all", "--as", "2"}, {"dev", "dispatcher", "--as", "2"}, {"dev#2", "--as", "2"},
	} {
		_, _, err := zm(t, crewFile, append([]string{"down"}, args...)...)
		require.ErrorContains(t, err, "zmina down 'dev#2'")
	}
}

func TestUsage(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	crewFile := testCrew(t, "  dev:\n")
	dir := filepath.Dir(crewFile)
	proj := filepath.Join(dir, "ns", "projects", "-work")
	require.NoError(t, os.MkdirAll(proj, 0o700))

	_, _, err := zm(t, crewFile, "task", "new", "dev", "fix", "the", "login")
	require.NoError(t, err)

	// A transcript's time is to the second, the task's is not: the replies come in the next second.
	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second)))

	name := strings.TrimPrefix(strings.SplitN(string(mustRead(t, crewFile)), "\n", 2)[0], "name: ")
	reply := func(id, model, cwd string) string {
		return `{"type":"assistant","timestamp":"` + time.Now().UTC().Format(time.RFC3339) + `","cwd":"` + cwd +
			`","message":{"id":"` + id + `","model":"` + model + `","usage":{"input_tokens":4,` +
			`"cache_creation_input_tokens":1000,"cache_read_input_tokens":200000,"output_tokens":500,` +
			`"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":1000}}}}` + "\n"
	}
	body := `{"type":"agent-name","agentName":"` + name + `-dev-2"}` + "\n" + reply("m1", "claude-opus-5-5", "/work") +
		reply("m2", "claude-opus-9", "/work")
	require.NoError(t, os.WriteFile(filepath.Join(proj, "s1.jsonl"), []byte(body), 0o600))
	body = `{"type":"agent-name","agentName":"` + name + `-dev"}` + "\n" + reply("m3", "claude-opus-5-5", "/work") +
		`{"type":"assistant","timestamp":"` + time.Now().UTC().Format(time.RFC3339) + `","message":{"content":[` +
		`{"type":"tool_use","id":"u1","name":"Bash","input":{"command":"cat main.go"}}]}}` + "\n" +
		`{"type":"user","timestamp":"` + time.Now().UTC().Format(time.RFC3339) + `","message":{"content":[` +
		`{"type":"tool_result","tool_use_id":"u1","content":"package main"}]}}` + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(proj, "s2.jsonl"), []byte(body), 0o600))

	out, _, err := zm(t, crewFile, "usage")
	require.NoError(t, err)
	// 4 in, 1000 1h writes, 200k reads, 500 out at opus-5.5: $0.000016 + $0.008 + $0.04 + $0.01.
	assert.Regexp(t, `(?m)^dev\s+3\s+0\s+0\s+604k\s+100%\s+200x\s+\$0\.116\s+\$0\.058\s+201k !\s+opus-5\.5 100% · opus-9 unpriced$`,
		out, "a copy counts with its role; the unknown model is shown, not priced")
	assert.Contains(t, out, "API-equivalent")
	assert.Contains(t, out, "1 turns unpriced, models claude-opus-9")
	assert.Contains(t, out, "Of the cost: cache reads 69%, cache writes 14%, output 17%, input 0%.")
	assert.Regexp(t, `At work 0\.\d h wall-clock, 0\.\d session-hours: \d\.\d sessions at once\.`, out,
		"dev and its copy at once")

	out, _, err = zm(t, crewFile, "usage", "--by", "ctx")
	require.NoError(t, err)
	assert.Regexp(t, `(?m)^BAND\s+TURNS\s+%TURNS\s.*\$ API\s+%COST\s`, out)
	assert.Regexp(t, `(?m)^200-350k\s+3\s+100%\s.*\$0\.116\s+100%\s`, out, "every turn carried 201k")

	out, _, err = zm(t, crewFile, "usage", "--by", "tool")
	require.NoError(t, err)
	assert.Regexp(t, `(?m)^Bash: cat/sed/head/tail\s+1\s+12\s+100%\s+0\s+0$`, out, "what the tools put into the context")
	assert.Regexp(t, `(?m)^all\s+1\s+12\s+100%`, out)

	out, _, err = zm(t, crewFile, "usage", "--by", "task")
	require.NoError(t, err)
	assert.Regexp(t, `(?m)^T-1\s+1\s.*\$0\.058.*window$`, out, "the role held one task: the turn is that task's")
	assert.Regexp(t, `(?m)^untasked\s+2\s`, out, "the copy held none")

	out, _, err = zm(t, crewFile, "task", "show", "1")
	require.NoError(t, err)
	assert.Contains(t, out, "cost: $0.058 API-equivalent · 1 turns · opus-5.5 100% · by window")

	out, _, err = zm(t, crewFile, "usage", "--json", "--by", "model")
	require.NoError(t, err)

	var rep usageReport
	require.NoError(t, json.Unmarshal([]byte(out), &rep))
	require.Len(t, rep.Rows, 2)
	assert.Equal(t, "claude-opus-5-5", rep.Rows[0].Key)
	assert.Equal(t, 3, rep.Total.Turns)

	_, _, err = zm(t, crewFile, "usage", "--by", "week")
	assert.ErrorContains(t, err, "one of role, task")

	out, _, err = zm(t, crewFile, "task", "done", "1")
	require.NoError(t, err)
	assert.Contains(t, out, "T-1 · dev · done\ncost: $0.058")
}

func TestLaterFlow(t *testing.T) {
	crewFile := testCrew(t, "  dev:\n")

	out, _, err := zm(t, crewFile, "later", "ls")
	require.NoError(t, err)
	assert.Equal(t, "nothing parked\n", out)

	out, _, err = zm(t, crewFile, "ls")
	require.NoError(t, err)
	assert.NotContains(t, out, "later:", "no line while nothing is parked")

	out, _, err = zm(t, crewFile, "later", "add", "rotate", "the", "deploy", "key", "--note", "all repos")
	require.NoError(t, err)
	assert.Equal(t, "L-1\n", out)

	for _, text := range []string{"disk ticket", "idea"} {
		_, _, err = zm(t, crewFile, "later", "add", text)
		require.NoError(t, err)
	}

	out, _, err = zm(t, crewFile, "later", "ls")
	require.NoError(t, err)
	assert.Regexp(t, `^L-1\s+0m\s+rotate the deploy key · all repos\nL-2\s+0m\s+disk ticket\nL-3\s+0m\s+idea\n$`, out)

	out, _, err = zm(t, crewFile, "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "\nlater: 3 parked (zmina later ls)\n")

	out, _, err = zm(t, crewFile, "later", "drop", "3")
	require.NoError(t, err)
	assert.Equal(t, "L-3 · dropped\n", out)

	_, _, err = zm(t, crewFile, "later", "take", "1", "nobody")
	require.Error(t, err, "an unknown role")

	out, _, err = zm(t, crewFile, "later", "take", "L-1", "dev")
	require.NoError(t, err)
	assert.Equal(t, "T-1 · dev · L-1 taken\n", out)

	out, _, err = zm(t, crewFile, "task", "show", "1")
	require.NoError(t, err)
	assert.Contains(t, out, "asked: rotate the deploy key")
	assert.Contains(t, out, "note: from L-1: all repos")

	_, _, err = zm(t, crewFile, "later", "take", "1", "dev")
	require.ErrorContains(t, err, "L-1 is already taken T-1")

	out, _, err = zm(t, crewFile, "later", "ls", "--all")
	require.NoError(t, err)
	assert.Regexp(t, `L-1\s+0m\s+taken T-1\s+rotate`, out)
	assert.Regexp(t, `L-3\s+0m\s+dropped\s+idea`, out)

	out, _, err = zm(t, crewFile, "later", "ls", "--json")
	require.NoError(t, err)
	assert.Contains(t, out, `"id": "L-2"`)
	assert.NotContains(t, out, `"id": "L-1"`)

	out, _, err = zm(t, crewFile, "log", "--task", "L-1")
	require.NoError(t, err)
	assert.Contains(t, out, "taken as T-1")
}

func TestDownNeverSendsADraft(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux")
	}

	crewFile := testCrew(t, "  dev:\n")
	socket := "zmina-" + strings.TrimPrefix(strings.SplitN(string(mustRead(t, crewFile)), "\n", 2)[0], "name: ")
	typedLog := filepath.Join(filepath.Dir(crewFile), "typed.log")

	_, _, err := zm(t, crewFile, "up", "dev")
	require.NoError(t, err)

	screen := func() string {
		out, _, _ := zm(t, crewFile, "peek", "dev", "-n", "5")
		return out
	}

	require.Eventually(t, func() bool { return strings.Contains(screen(), "❯") }, 15*time.Second, 100*time.Millisecond)

	// The owner's half-typed line, not sent.
	draft := "drop the steps, start with steps 1–2 ✓"
	keyOut, err := exec.Command("tmux", "-L", socket, "send-keys", "-t", "=dev:", "-l", draft).CombinedOutput()
	require.NoError(t, err, string(keyOut))

	require.Eventually(t, func() bool { return strings.Contains(screen(), "steps 1–2") }, 15*time.Second, 100*time.Millisecond)

	_, _, err = zm(t, crewFile, "down", "dev")
	require.ErrorContains(t, err, "a draft sits in its input line")
	assert.Contains(t, screen(), draft, "refused: the draft is left as it was")

	out, _, err := zm(t, crewFile, "down", "--clear", "dev")
	require.NoError(t, err)
	assert.Contains(t, out, "dev down")

	typed, _ := os.ReadFile(typedLog)
	assert.Equal(t, "/exit\n", string(typed), "the draft was dropped, only /exit was taken")
}

// version, skill and help answer on a fresh machine: no crew file, nothing under the home directory.
func TestNoCrewCommands(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("ZMINA_CREW", "")

	for _, args := range [][]string{{"version"}, {"--version"}, {"skill"}, {"help"}, {"--help"}} {
		var out, errb bytes.Buffer

		root := NewRoot(&out, &errb)
		root.SetArgs(args)
		require.NoError(t, root.Execute(), args)
		assert.NotEmpty(t, out.String(), "%v prints to stdout", args)
	}

	out, _, err := zm(t, filepath.Join(t.TempDir(), "absent.yaml"), "version")
	require.NoError(t, err)
	assert.Equal(t, "zmina version dev\n", out)
}

func TestTaskParkAndResume(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux")
	}

	crewFile := testCrew(t, "  dev:\n")

	_, _, err := zm(t, crewFile, "task", "new", "dev", "--title", "faster site", "make the site faster")
	require.NoError(t, err)

	_, _, err = zm(t, crewFile, "task", "set", "1", "parked")
	require.ErrorContains(t, err, "zmina task park")

	out, _, err := zm(t, crewFile, "task", "park", "T-1", "--note", "images left; the CSS is done")
	require.NoError(t, err)
	assert.Equal(t, "T-1 · dev · parked L-1\n", out)

	out, _, err = zm(t, crewFile, "task", "ls")
	require.NoError(t, err)
	assert.Equal(t, "no tasks\n", out, "a parked task holds no role")

	out, _, err = zm(t, crewFile, "task", "ls", "--all")
	require.NoError(t, err)
	assert.Contains(t, out, "parked L-1")

	out, _, err = zm(t, crewFile, "later", "ls")
	require.NoError(t, err)
	assert.Regexp(t, `^L-1\s+0m\s+images left; the CSS is done · from T-1 \(dev\)\n$`, out)

	_, _, err = zm(t, crewFile, "task", "park", "1")
	require.ErrorContains(t, err, "T-1 is parked L-1")

	_, _, err = zm(t, crewFile, "later", "take", "1", "dev", "--resume")
	require.ErrorContains(t, err, "no conversation to resume", "dev was never up: no session id")

	// As a released role's item: the conversation it was parked from.
	path := filepath.Join(filepath.Dir(crewFile), "later", "L-1.json")
	raw := strings.Replace(string(mustRead(t, path)), `"role": "dev",`, `"role": "dev", "session": "abc-123",`, 1)
	require.NoError(t, os.WriteFile(path, []byte(raw), 0o600))

	_, _, err = zm(t, crewFile, "later", "take", "1", "dispatcher", "--resume")
	require.ErrorContains(t, err, "parked from dev")

	out, _, err = zm(t, crewFile, "later", "take", "1", "dev", "--resume")
	require.NoError(t, err)
	assert.Equal(t, "T-2 · dev · L-1 taken · dev up on abc-123\n", out)

	var screen string
	require.Eventually(t, func() bool {
		screen, _, _ = zm(t, crewFile, "peek", "dev", "-n", "5")
		return strings.Contains(screen, "--resume abc-123")
	}, 15*time.Second, 100*time.Millisecond, "resumed fake runtime must start before its argv is inspected")
	assert.Contains(t, screen, "--resume abc-123")

	out, _, err = zm(t, crewFile, "queue", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "[zmina T-2] Read handoff packet")
}

// A role's own session (or a copy's) cannot change the keys that bound its conversation; another of its keys it can,
// another role's it can, and the dispatcher and the owner change them.
func TestSeatSetOfOwnContextKeysIsRefusedFromTheRole(t *testing.T) {
	crewFile := testCrew(t, "  dev:\n    about: builds\n  ops:\n    about: runs\n")

	for _, who := range []string{"dev", "dev#2"} {
		t.Setenv("ZMINA_ROLE", who)

		for _, kv := range []string{"restart_at=off", "restart_idle=off", "restart_done=off", "fresh_each_run=false", "context_max=off", "context_action=clear"} {
			_, _, err := zm(t, crewFile, "seat", "set", "dev", kv)
			require.Error(t, err, "%s: %s", who, kv)
			assert.Contains(t, err.Error(), "a role does not change its own")
		}
	}

	body := string(mustRead(t, crewFile))
	assert.NotContains(t, body, "restart_at")
	assert.NotContains(t, body, "context_max")

	t.Setenv("ZMINA_ROLE", "dev")
	_, _, err := zm(t, crewFile, "seat", "set", "dev", "about=builds things")
	require.NoError(t, err, "its other keys")
	_, _, err = zm(t, crewFile, "seat", "set", "ops", "restart_at=200k")
	require.NoError(t, err, "another role's")

	t.Setenv("ZMINA_ROLE", "dispatcher")
	_, _, err = zm(t, crewFile, "seat", "set", "dev", "restart_at=200k")
	require.NoError(t, err, "the dispatcher")

	t.Setenv("ZMINA_ROLE", "")
	_, _, err = zm(t, crewFile, "seat", "set", "dev", "restart_done=80k")
	require.NoError(t, err, "the owner's hand")
	assert.Contains(t, string(mustRead(t, crewFile)), "restart_done: 80k")
}
