package shift

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/screenrules"
)

// TestScreenProbe is the reader of contrib/cli-probe, not a test of this package: it says what this build reads from a
// live Claude Code, one line a capture, so that two releases can be compared. A capture is a screen (<name>.txt), with
// the session's registry entry of that moment beside it when there is one (<name>.json), or a session's transcript
// (<name>.jsonl). It runs only when ZMINA_PROBE_DIR names the directory of captures, and writes the lines to
// ZMINA_PROBE_OUT.
func TestScreenProbe(t *testing.T) {
	dir, out := os.Getenv("ZMINA_PROBE_DIR"), os.Getenv("ZMINA_PROBE_OUT")
	if dir == "" || out == "" {
		t.Skip("contrib/cli-probe sets ZMINA_PROBE_DIR and ZMINA_PROBE_OUT")
	}

	files, err := filepath.Glob(filepath.Join(dir, "*.txt"))
	require.NoError(t, err)
	require.NotEmpty(t, files, "no captures in %s", dir)
	sort.Strings(files)

	rules := screenrules.Default()

	var b strings.Builder

	for _, f := range files {
		raw, err := os.ReadFile(f)
		require.NoError(t, err)

		name := strings.TrimSuffix(f, ".txt")
		fmt.Fprintf(&b, "%s\t%s%s\n", filepath.Base(name), probeLine(rules, probeTail(string(raw), 80)), probeEntry(name+".json"))
	}

	logs, err := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	require.NoError(t, err)
	sort.Strings(logs)

	for _, f := range logs {
		turn, err := registry.LastIn(f)
		fmt.Fprintf(&b, "%s\tmodel=%v\tcontext=%v\tended=%v\terror=%v\tread=%v\n", filepath.Base(f), turn.Model != "",
			turn.Context > 0, turn.Ended, turn.Error != "", err == nil)
	}

	require.NoError(t, os.WriteFile(out, []byte(b.String()), 0o600))
}

// probeTail is the last n lines of a capture, as the beat reads a screen: no trailing blanks.
func probeTail(screen string, n int) string {
	lines := strings.Split(strings.TrimRight(screen, "\n "), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " ")
	}

	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}

	return strings.Join(lines, "\n")
}

// probeEntry is what zmina reads from a session's registry entry: its status and what it waits for, and whether the
// fields that identify it are there. Empty when the capture has no entry beside it.
func probeEntry(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}

	var s registry.Session
	if err := json.Unmarshal(raw, &s); err != nil {
		return "\tentry=unreadable"
	}

	return fmt.Sprintf("\tentry=status:%s,waitingFor:%q,pid:%v,sessionId:%v,cwd:%v,statusUpdatedAt:%v,version:%v", s.Status,
		s.WaitingFor, s.PID > 0, s.SessionID != "", s.Cwd != "", s.StatusUpdatedAt > 0, s.Version != "")
}

// probeLine is what zmina reads from one screen, without the words a model chose: the dialog's shape (its choices and
// cursor, whether it has a question and each choice a description), the limit line, the keys that answer a trust
// dialog, the key that exits, and every Claude rule that hit. The now line is left out: on an idle screen it is the
// model's last words.
func probeLine(rules *screenrules.Table, screen string) string {
	d := parseDialog(rules, screen)
	if d != nil {
		d.ID, d.Question = "", fmt.Sprint(d.Question != "")

		for i := range d.Options {
			d.Options[i].Detail = fmt.Sprint(d.Options[i].Detail != "")
		}
	}

	dialog, _ := json.Marshal(d)
	exit, exits := exitKey(rules, screen)

	var hits []string

	for _, r := range rules.Rules() {
		if r.Engine != screenrules.Claude || r.Kind == screenrules.KindBuiltin || r.Sets == "" {
			continue
		}

		one, err := screenrules.NewTable([]screenrules.Rule{r})
		if err != nil {
			continue
		}

		if _, ok := one.Test(r.Engine, r.Sets, screen); ok {
			hits = append(hits, r.ID)
		}
	}

	return fmt.Sprintf("dialog=%s\tlimit=%q\ttrust=%v\texit=%v/%s\thits=%s", dialog, limitLine(rules, "claude", screen),
		trustKeys(rules, screen), exits, exit, strings.Join(hits, ","))
}
