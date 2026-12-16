package clitest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/budget"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/stretchr/testify/require"
)

// LimitsRollout writes a Codex rollout line under the sandbox's ~/.codex, as the Codex CLI does.
func LimitsRollout(t *testing.T, home string, at time.Time, used float64, resets time.Time) {
	t.Helper()

	dir := filepath.Join(home, "sessions", "2030", "01", "08")
	require.NoError(t, os.MkdirAll(dir, 0o700))

	line := fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":`+
		`{"used_percent":%v,"window_minutes":10080,"resets_at":%d},"secondary":null,"plan_type":"pro"}}}`+"\n",
		at.UTC().Format("2006-01-02T15:04:05.000Z"), used, resets.Unix())
	path := filepath.Join(dir, "rollout-2030-01-08T10-00-00-aaa.jsonl")
	require.NoError(t, os.WriteFile(path, []byte(line), 0o600))
	require.NoError(t, os.Chtimes(path, at, at))
}

// UsageCrew is a crew with one role, alpha; tail is added to its crew file after the roles (a timezone). It returns
// the crew file, the namespace's projects directory and the name alpha's sessions run under.
func UsageCrew(t *testing.T, tail string) (crewFile, projects, session string) {
	t.Helper()

	crewFile = Crew(t, "  alpha:\n"+tail)
	name := strings.TrimPrefix(strings.SplitN(string(MustRead(t, crewFile)), "\n", 2)[0], "name: ")

	return crewFile, filepath.Join(filepath.Dir(crewFile), "ns", "projects"), name + "-alpha"
}

// UsageTurn is one reply of a session at a time: $0.080016 of opus-5.5, and a Bash call and its result.
func UsageTurn(id string, at time.Time) string {
	ts := at.UTC().Format(time.RFC3339)

	return `{"type":"assistant","timestamp":"` + ts + `","cwd":"/work","message":{"id":"` + id +
		`","model":"claude-opus-5-5","usage":{"input_tokens":4,"cache_creation_input_tokens":0,` +
		`"cache_read_input_tokens":200000,"output_tokens":2000},"content":[{"type":"tool_use","id":"call-` + id +
		`","name":"Bash","input":{"command":"git log"}}]}}` + "\n" +
		`{"type":"user","timestamp":"` + ts + `","message":{"content":[{"type":"tool_result","tool_use_id":"call-` + id +
		`","content":"ok"}]}}` + "\n"
}

// UsageWrite is a fixture the usage and flow tests of several areas share.
func UsageWrite(t *testing.T, path, body string) {
	t.Helper()

	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
}

// UsageZoneCrew is usageCrew with one reply at a time in its session, the machine's zone set to local for the test.
func UsageZoneCrew(t *testing.T, local *time.Location, tail string, replied time.Time) string {
	t.Helper()

	old := time.Local
	time.Local = local
	t.Cleanup(func() { time.Local = old })

	crewFile, projects, session := UsageCrew(t, tail)
	UsageWrite(t, filepath.Join(projects, "-a", "s1.jsonl"),
		`{"type":"agent-name","agentName":"`+session+`"}`+"\n"+UsageTurn("m1", replied))

	return crewFile
}

// FlowCrew is a crew whose log tells of two tasks landed today (in the crew's zone) and one red gate: T-1 worked 10m and waited 30m, T-2
// worked 30m and waited 90m.
func FlowCrew(t *testing.T) string {
	t.Helper()

	file := Crew(t, "")

	c, err := crew.Load(file)
	require.NoError(t, err)

	mid := budget.DayStart(time.Now(), c.Location())
	at := func(m int) time.Time { return mid.Add(time.Duration(m) * time.Minute) }

	log := cli.EventLog(c)

	for _, e := range []events.Event{
		{TS: at(0), Event: "task", Task: "T-1", Detail: "new: first"},
		{TS: at(0), Event: "task", Task: "T-2", Detail: "new: second"},
		{TS: at(1), Event: "accepted", Task: "T-1"}, {TS: at(11), Event: "result", Task: "T-1"}, {TS: at(20), Event: "task", Task: "T-1", Detail: "done"},
		{TS: at(2), Event: "accepted", Task: "T-2"}, {TS: at(32), Event: "result", Task: "T-2"}, {TS: at(40), Event: "task", Task: "T-2", Detail: "done, note: ok"},
		{TS: at(43), Event: "review-reopened", Task: "T-3", Detail: "T-4 rejected it (round 1 of 2)"},
		{TS: at(44), Event: "review", Task: "T-5", Detail: "round 2 of 2: T-5 of T-3 (rule 5: review)"},
		{TS: at(45), Event: "loop-gate", Task: "T-2", Detail: "red: make verify failed"},
		{TS: at(50), Event: "loop-merged", Task: "T-1", Detail: "main 1 -> 2"}, {TS: at(130), Event: "reached", Task: "T-2", Detail: "main 3 by merge"},
	} {
		require.NoError(t, log.Add(e))
	}

	return file
}

// MustScan is every ask of the crew in file.
func MustScan(t *testing.T, file string) []asks.Ask {
	t.Helper()

	all, _, err := cli.AskStore(MustCrew(t, file)).Scan()
	require.NoError(t, err)

	return all
}
