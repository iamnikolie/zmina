package cmd

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/codex"
	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/inbox"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/usage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Morning reads the contents behind the transport envelope. Notice-only days remain quiet, and a notice
// before real work must not inflate that work's cost, occupied time or tool fills. Ordinary usage bills both.
func TestMorningDoorbellContents(t *testing.T) {
	for _, runtime := range []string{"claude typed", "claude posted", "codex"} {
		for _, tc := range []struct {
			name, body string
			workAfter  bool
			want       int
		}{
			{"notices only", "1. [zmina] dev idle 40m\n2. [zmina] ops idle 40m", false, 0},
			{"notice then work", "1. [zmina] dev idle 40m\n2. [zmina] ops idle 40m", true, 1},
			{"mixed", "1. [zmina] dev idle 40m\n2. [dispatcher] fix the parser", false, 1},
			{"handoffs", "1. [zmina T-1] fix the parser\n2. [zmina T-2] check it", false, 1},
			{"missing body", "", false, 1},
			{"unreadable body", "{", false, 1},
			{"notices with subagent", "1. [zmina] dev idle 40m\n2. [zmina] ops idle 40m", false, 0},
		} {
			t.Run(runtime+"/"+tc.name, func(t *testing.T) {
				file, projects, name := usageCrew(t, "timezone: UTC\n")
				c := mustCrew(t, file)
				at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
				id := inbox.IDOf("bell alpha\x00" + tc.body)
				store := inbox.Store{Dir: c.Layout().Inbox(), Now: func() time.Time { return at }}
				if tc.body != "" {
					require.NoError(t, store.Put(inbox.Entry{ID: id, Role: "alpha", Body: tc.body, At: at}))
					if tc.name == "unreadable body" {
						require.NoError(t, os.WriteFile(filepath.Join(store.Dir, id+".json"), []byte("{"), 0o600))
					}
				}
				bell := "[zmina:abcdefghijkl] [zmina] 2 lines wait for you: zmina inbox show " + id
				if runtime == "codex" {
					r := codex.Registry{Dir: filepath.Join(c.StateDir(), "codex")}
					save := func(n int, text string, when time.Time) {
						trigger, _ := registry.TextTrigger(text)
						require.NoError(t, r.SaveUsage(codex.Usage{Thread: "thread", Turn: text, Role: "alpha", Group: "alpha", Charge: true,
							Total: codex.Tokens{Input: n * 100, Output: n * 10}, Last: codex.Tokens{Input: 100, Output: 10},
							Message: registry.Message{At: when, Model: "gpt-6.1-sol", Trigger: trigger, DeliveryBody: registry.DeliveryBody(text)}}))
					}
					save(1, bell, at.Add(time.Second))
					if tc.workAfter {
						save(2, "Fix the parser", at.Add(time.Hour))
					}
				} else {
					prompt := func(text string, when time.Time) string {
						origin := ""
						if runtime == "claude posted" {
							origin = `,"origin":{"kind":"peer","from":"zmina"}`
							text = "Another Claude session sent a message:\n" + text + "\n\nThis came from another Claude session"
						}
						raw, err := json.Marshal(text)
						require.NoError(t, err)
						return `{"type":"user","timestamp":"` + when.Format(time.RFC3339) + `"` + origin + `,"message":{"content":` + string(raw) + `}}` + "\n"
					}
					body := `{"type":"agent-name","agentName":"` + name + `"}` + "\n" + prompt(bell, at) + usageTurn("bell", at.Add(time.Second))
					if tc.workAfter {
						body += prompt("[zmina:abcdefghijkl] [dispatcher] Fix the parser", at.Add(time.Hour)) + usageTurn("work", at.Add(time.Hour+time.Second))
					}
					usageWrite(t, filepath.Join(projects, "-work", "s1.jsonl"), body)
					if tc.name == "notices with subagent" {
						usageWrite(t, filepath.Join(projects, "-work", "s1", "subagents", "child.jsonl"), usageTurn("child", at.Add(2*time.Second)))
					}
				}
				crews := []usage.Crew{{Key: "acme", Path: file}}
				until := at.Add(12 * time.Hour)
				cells, fills, stretches, problems := usage.ReadForMorning(crews, at.Add(-12*time.Hour), cost.Builtin(), &until, time.UTC)
				require.Empty(t, problems)
				assert.Equal(t, tc.want, cost.Total(cells).Turns)
				if tc.want == 0 {
					assert.Empty(t, fills)
					assert.Empty(t, stretches)
				} else {
					require.Len(t, stretches, 1)
					assert.Len(t, stretches[0].Stretches, 1)
					if runtime != "codex" {
						require.Len(t, fills, 1)
						assert.Equal(t, 1, fills[0].Calls)
						assert.Equal(t, 2, fills[0].Chars)
						assert.InDelta(t, 0.080016, cost.Total(cells).Cost, 1e-9)
					}
				}
				all, _, _, problems := usage.Read(crews, "", at.Add(-12*time.Hour), cost.Builtin(), nil, time.UTC)
				require.Empty(t, problems)
				allTurns := 1
				if tc.workAfter || tc.name == "notices with subagent" && runtime != "codex" {
					allTurns++
				}
				assert.Equal(t, allTurns, cost.Total(all).Turns)
				a := &app{App: &cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard}}
				a.morningTick(until.Add(8 * time.Hour))
				st, err := shift.Read(filepath.Dir(file))
				require.NoError(t, err)
				assert.Len(t, st.Notes, tc.want)
			})
		}
	}
}
