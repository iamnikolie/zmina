package cmd

import (
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sysPlumbing are the commands under zmina sys. Each but cleanup, which never had one, is also kept under its old
// top-level name.
var sysPlumbing = []string{"tick", "state", "lock", "retention", "cleanup", "sim", "context", "rotation"}

// zmina sys --help lists the eight; neither zmina --help nor zmina help all names sys or any of them.
func TestSysListsThePlumbingAndNoHelpNamesIt(t *testing.T) {
	out, err := zmHelp(t, "sys", "--help")
	require.NoError(t, err)

	_, list, ok := strings.Cut(out, "Available Commands:\n")
	require.True(t, ok, out)
	list, _, _ = strings.Cut(list, "\n\n")

	var names []string
	for l := range strings.SplitSeq(list, "\n") {
		names = append(names, strings.Fields(l)[0])
	}

	assert.ElementsMatch(t, sysPlumbing, names)

	// cleanup was born under sys: no old top-level name runs it.
	_, _, err = zm(t, testCrew(t, "  dev: {}\n"), "cleanup", "--dry-run")
	require.ErrorContains(t, err, "unknown command")

	for _, args := range [][]string{{"--help"}, {"help", "all"}} {
		out, err := zmHelp(t, args...)
		require.NoError(t, err)

		for _, n := range append([]string{"sys"}, sysPlumbing...) {
			assert.NotRegexp(t, regexp.MustCompile(`(?m)^  `+n+`\s`), out, "%v names %s", args, n)
		}
	}
}

// Each old name prints what zmina sys <name> prints, --json and errors included, and ends as it ends; it says what it is now
// on stderr.
func TestSysOldNamesRunTheSame(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	// context pack --json says when it was made.
	at := regexp.MustCompile(`"at": "[^"]*"`)

	for _, args := range [][]string{
		{"state", "show"},
		{"lock"},
		{"retention", "--dry-run"},
		{"context", "pack", "--json"},
		{"context", "followup", "ls"},
		{"rotation", "ls", "--json"},
		{"rotation", "show", "nobody"},
		{"sim", "--help"},
		{"tick", "--help"},
	} {
		want, wantErrOut, wantErr := zm(t, file, append([]string{"sys"}, args...)...)
		got, gotErrOut, gotErr := zm(t, file, args...)

		assert.Equal(t, at.ReplaceAllString(want, `"at": ""`), at.ReplaceAllString(got, `"at": ""`), "%v", args)
		assert.Equal(t, wantErr, gotErr, "%v", args)

		notice := "zmina " + args[0] + " is now zmina sys " + args[0] + "\n"
		assert.Equal(t, wantErrOut, strings.Replace(gotErrOut, notice, "", 1), "%v", args)
	}

	// An error ends the old name as it ends the new one, printed once.
	_, errOut, err := zm(t, file, "rotation", "show", "nobody")
	require.Error(t, err)
	assert.Equal(t, 1, strings.Count(errOut, "Error: "), errOut)
}

// zmina tick, as the ticker's units run it, is a beat of zmina sys tick on a crew alike, and says nothing of the new word.
func TestSysTickIsTick(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux")
	}

	clock := regexp.MustCompile(`(?m)^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d `)

	want, wantErrOut, wantErr := zm(t, testCrew(t, ""), "sys", "tick")
	got, gotErrOut, gotErr := zm(t, testCrew(t, ""), "tick")

	assert.Equal(t, clock.ReplaceAllString(want, ""), clock.ReplaceAllString(got, ""))
	assert.Equal(t, wantErr, gotErr)
	assert.Equal(t, clock.ReplaceAllString(wantErrOut, ""), clock.ReplaceAllString(gotErrOut, ""))
	assert.NotContains(t, gotErrOut, "is now")
}

// zmina help <old name> [words] is the help of the command the old name runs, its subcommands and flags included, as
// zmina <old name> [words] --help is.
func TestSysHelpOfAnOldNameIsTheNewCommands(t *testing.T) {
	for _, words := range [][]string{{"rotation", "abort"}, {"state", "recover"}, {"rotation"}, {"context", "followup", "add"}, {"tick"}} {
		want, err := zmHelp(t, append([]string{"help", "sys"}, words...)...)
		require.NoError(t, err)

		got, err := zmHelp(t, append([]string{"help"}, words...)...)
		require.NoError(t, err)
		assert.Equal(t, want, got, "help %v", words)

		flag, err := zmHelp(t, append(words, "--help")...)
		require.NoError(t, err)
		assert.Equal(t, want, flag, "%v --help", words)
	}

	abort, err := zmHelp(t, "help", "rotation", "abort")
	require.NoError(t, err)
	assert.Contains(t, abort, "--force")
	assert.Contains(t, abort, "--clear")
}
