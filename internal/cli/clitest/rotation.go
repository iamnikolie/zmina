package clitest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// A role's rotation records, as the rotation tests write and read them.

// RotationRecord writes a role's rotation record, line by line, next to the crew file.
func RotationRecord(t *testing.T, crewFile, role string, lines ...string) string {
	t.Helper()

	path := filepath.Join(filepath.Dir(crewFile), "rotations", role+".jsonl")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600))

	return path
}

const (
	RotRebuilt = `{"id":"aaaa1111","at":"2026-11-01T10:00:00Z","phase":"prepared","role":"dev","kind":"restart_at","why":"context 262k over restart_at 250k","from":{"runtime":"claude","session":"sid-old","dir":"/work/example","context":262000},"artifacts":[{"task":"T-1","checkpoint":"7b2b6944f4c7"}],"asked_at":"2026-11-01T09:50:00Z"}
{"id":"aaaa1111","at":"2026-11-01T10:00:01Z","phase":"switching","claim":"2026-11-01T10:00:01Z"}
{"id":"aaaa1111","at":"2026-11-01T10:01:00Z","phase":"started","lines":["[zmina] restarted fresh: context 262k over restart_at 250k. Your note: T-1 7b2b6944f4c7, in each task's packet that follows."]}
{"id":"aaaa1111","at":"2026-11-01T10:01:30Z","phase":"evidence","what":"session","session":"sid-new"}
{"id":"aaaa1111","at":"2026-11-01T10:02:00Z","phase":"evidence","what":"boot","by":"dev","session":"sid-new"}
{"id":"aaaa1111","at":"2026-11-01T10:03:00Z","phase":"evidence","what":"accepted","task":"T-1","by":"dev","session":"sid-new"}
{"id":"aaaa1111","at":"2026-11-01T10:03:30Z","phase":"closed","outcome":"rebuilt","confirmed":["boot","T-1 packet accepted"],"back":"zmina --crew 'x' down 'dev' --clear && zmina --crew 'x' up 'dev' --resume='sid-old'"}`

	RotLost = `{"id":"bbbb2222","at":"2026-11-02T10:00:00Z","phase":"prepared","role":"dev","kind":"restart_idle","why":"idle 1h at 120k, near restart_idle 1h","from":{"runtime":"claude","session":"sid-new"},"artifacts":[{"task":"T-2","checkpoint":"aabbccddeeff"}]}
{"id":"bbbb2222","at":"2026-11-02T10:00:01Z","phase":"switching","claim":"2026-11-02T10:00:01Z"}
{"id":"bbbb2222","at":"2026-11-02T10:01:00Z","phase":"started"}
{"id":"bbbb2222","at":"2026-11-02T10:12:00Z","phase":"closed","outcome":"lost","detail":"it did not accept T-2 within 10m0s idle after its context was shown","back":"zmina --crew 'x' down 'dev' --clear && zmina --crew 'x' up 'dev' --resume='sid-new'"}
{"id":"bbbb2222","at":"2026-11-02T10:20:00Z","phase":"evidence","what":"accepted","task":"T-2","by":"dev","session":"sid-new"}`

	RotOpen = `{"id":"cccc3333","at":"2026-11-03T10:00:00Z","phase":"prepared","role":"lead","kind":"restart_done","why":"task done: T-3, context 180k over restart_done 150k","from":{"runtime":"claude","session":"sid-lead"},"artifacts":[{"task":"T-3"}]}
{"id":"cccc3333","at":"2026-11-03T10:00:01Z","phase":"switching","claim":"2026-11-03T10:00:01Z"}
{"id":"cccc3333","at":"2026-11-03T10:01:00Z","phase":"started"}
{"id":"cccc3333","at":"2026-11-03T10:02:00Z","phase":"evidence","what":"boot","by":"lead"}`
)

// EvidenceLines are the evidence a role's record holds of a rotation.
func EvidenceLines(t *testing.T, path, id string) []string {
	t.Helper()

	raw, err := os.ReadFile(path)
	require.NoError(t, err)

	var out []string

	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var l struct {
			ID, Phase, What, Task, By, Session string
		}

		if json.Unmarshal([]byte(line), &l) != nil || !strings.EqualFold(l.ID, id) || l.Phase != "evidence" {
			continue
		}

		out = append(out, l.What+" "+l.Task+" "+l.By+" "+l.Session)
	}

	return out
}

// RotationLinesAt is a rotation's record that began at a time: prepared, then switching and started a second later, then what
// else is given (lines of the record, written as they are with the id and the time after the start).
func RotationLinesAt(id, role, kind, why string, at time.Time, rest ...string) []string {
	f := func(d time.Duration) string { return at.Add(d).UTC().Format(time.RFC3339Nano) }
	lines := []string{
		fmt.Sprintf(`{"id":%q,"at":%q,"phase":"prepared","role":%q,"kind":%q,"why":%q,"from":{"runtime":"claude","session":"sid-old"},"artifacts":[{"task":"T-1"}]}`,
			id, f(0), role, kind, why),
		fmt.Sprintf(`{"id":%q,"at":%q,"phase":"switching","claim":%q}`, id, f(time.Second), f(time.Second)),
		fmt.Sprintf(`{"id":%q,"at":%q,"phase":"started"}`, id, f(2*time.Second)),
	}

	for i, r := range rest {
		lines = append(lines, fmt.Sprintf(`{"id":%q,"at":%q,%s}`, id, f(time.Duration(3+i)*time.Second), r))
	}

	return lines
}

// ScreenHas waits for a role's screen to show a text, the fake claude printing its arguments when it starts.
func ScreenHas(t *testing.T, zm Runner, file, role, text string) {
	t.Helper()

	var screen string

	require.Eventually(t, func() bool {
		screen, _, _ = zm(t, file, "peek", role)

		return strings.Contains(screen, text)
	}, 15*time.Second, 50*time.Millisecond, "its screen: %s", screen)
}
