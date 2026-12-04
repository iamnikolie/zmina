package cmd

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// movedNames are the old top-level names of the rare commands that moved, each with the words it runs now.
var movedNames = map[string][]string{
	"retire":   {"crew", "retire"},
	"deployed": {"task", "deployed"},
	"connect":  {"ui", "connect"},
	"move":     {"seat", "move"},
	"space":    {"org", "space"},
}

// sameRun runs args under the new words and under the old name, each on a crew of its own made by fresh, and says the two
// print the same, end the same and leave the crew file alike; the old name also says once what it is now.
func sameRun(t *testing.T, fresh func() string, clean func(string) string, old string, args ...string) {
	t.Helper()

	newFile, oldFile := fresh(), fresh()
	want, wantErrOut, wantErr := zm(t, newFile, append(append([]string{}, movedNames[old]...), args...)...)
	got, gotErrOut, gotErr := zm(t, oldFile, append([]string{old}, args...)...)

	// Each crew is called by its directory's name; the two are alike but for it.
	norm := func(file string) func(string) string {
		dir := filepath.Dir(file)

		return func(s string) string {
			s = strings.ReplaceAll(s, dir, "CREW")

			return clean(strings.ReplaceAll(s, "crew "+filepath.Base(dir), "crew CREW"))
		}
	}
	wantClean, gotClean := norm(newFile), norm(oldFile)

	assert.Equal(t, wantClean(want), gotClean(got), "%s %v", old, args)

	if wantErr == nil {
		require.NoError(t, gotErr, "%s %v", old, args)
	} else {
		require.Error(t, gotErr, "%s %v", old, args)
		assert.Equal(t, wantClean(wantErr.Error()), gotClean(gotErr.Error()), "%s %v", old, args)
	}

	notice := "zmina " + old + " is now zmina " + strings.Join(movedNames[old], " ") + "\n"
	assert.Contains(t, gotErrOut, notice, "%s %v", old, args)
	assert.Equal(t, wantClean(wantErrOut), gotClean(strings.Replace(gotErrOut, notice, "", 1)), "%s %v", old, args)

	// What the command wrote to its crew file is alike, but for the crew's own name and paths.
	assert.Equal(t, clean(crewFileKeys(t, newFile)), clean(crewFileKeys(t, oldFile)), "%s %v: the crew file", old, args)
}

// crewFileKeys is a crew file without the lines that name the test crew itself (name, namespace, dir, claude).
func crewFileKeys(t *testing.T, file string) string {
	t.Helper()

	raw, err := os.ReadFile(file)
	require.NoError(t, err)

	return regexp.MustCompile(`(?m)^(name|namespace|dir|claude): .*\n`).ReplaceAllString(string(raw), "")
}

// Each old name runs its new command on a throwaway crew: the same output, --json and errors included, the same exit and the
// same effect on the crew file; its help is the new command's.
func TestMovedNamesRunTheNewCommands(t *testing.T) {
	fresh := func() string { return testCrew(t, "  dev: {}\n") }
	clock := regexp.MustCompile(`\d\d:\d\d`)
	keep := func(s string) string { return s }
	at := func(s string) string { return clock.ReplaceAllString(s, "hh:mm") }

	sameRun(t, fresh, keep, "retire", "--moved-to", "nonsense")
	sameRun(t, fresh, at, "retire", "--moved-to", "box/ops")
	sameRun(t, fresh, at, "retire", "--off")
	sameRun(t, fresh, at, "deployed", "web")
	sameRun(t, fresh, keep, "deployed", "no good")
	sameRun(t, fresh, keep, "space", "status")
	sameRun(t, fresh, keep, "space", "status", "--json")
	sameRun(t, fresh, keep, "space", "log", "--json")
	// No zmina ui runs in the test's HOME: both say so.
	sameRun(t, fresh, keep, "connect")

	// A role does not move a role: the owner's hand is asked before anything is read or sent.
	sameRun(t, func() string {
		f := fresh()
		t.Setenv("ZMINA_ROLE", "dev")

		return f
	}, keep, "move", "dev", "beta")

	for old, to := range movedNames {
		want, err := zmHelp(t, append([]string{"help"}, to...)...)
		require.NoError(t, err)

		got, err := zmHelp(t, "help", old)
		require.NoError(t, err)
		assert.Equal(t, want, got, "help %s", old)

		got, err = zmHelp(t, old, "--help")
		require.NoError(t, err)
		assert.Equal(t, want, got, "%s --help", old)
	}
}

// The moved commands sit under their new words in zmina help all, and none of the old names is listed at the top.
func TestMovedNamesLeaveTheHelp(t *testing.T) {
	all, err := zmHelp(t, "help", "all")
	require.NoError(t, err)

	for old, to := range movedNames {
		assert.NotRegexp(t, regexp.MustCompile(`(?m)^  `+old+`\s`), all, "help all lists %s", old)

		parent, err := zmHelp(t, "help", to[0])
		require.NoError(t, err)
		assert.Regexp(t, regexp.MustCompile(`(?m)^  `+to[1]+`\s`), parent, "help %s lists %s", to[0], to[1])
	}
}

// The printed hints of a move name seat move, never the old word.
func TestMoveHintsSaySeatMove(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err := zm(t, file, "seat", "move", "dev", "beta")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "zmina seat move is the owner's")
	assert.NotRegexp(t, `zmina move\b`, err.Error())
}

// sleep keeps a run of its own as the old name of down <role> --until, and its help is down's, as an old name's is.
func TestSleepHelpIsDowns(t *testing.T) {
	want, err := zmHelp(t, "help", "down")
	require.NoError(t, err)

	for _, args := range [][]string{{"help", "sleep"}, {"sleep", "--help"}} {
		got, err := zmHelp(t, args...)
		require.NoError(t, err)
		assert.Equal(t, want, got, "%v", args)
	}
}
