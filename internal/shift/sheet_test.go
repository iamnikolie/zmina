package shift

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
)

// seatRules is what a plain seat of a crew with nothing switched on hears after its boot: the role rules, then the sheet.
const seatRules = RoleRules + "\n\n" + CommandSheet

// Every role but the dispatcher hears the command sheet at boot, last; the dispatcher, who reads the whole reference, hears none.
func TestCommandSheetIsInTheBootOfEveryRoleButTheDispatchers(t *testing.T) {
	s, _, _, _ := fixture(t)
	r, err := s.Role("designer")
	require.NoError(t, err)
	r.Boot = "read AGENTS.md"

	boot := s.BootText(r)
	assert.Equal(t, 1, strings.Count(boot, CommandSheet))
	assert.Contains(t, boot, "\n\n"+CommandSheet+"\n\n"+BellRule, "after the owner, wait and crossing rules, before the doorbell rule")
	assert.Contains(t, s.bootText(r, false), CommandSheet, "the boot typed again after a /clear, too")

	r.Runtime = "codex"
	assert.Contains(t, s.BootText(r), CodexWaitRule+"\n\n"+CrossingRule+"\n\n"+CommandSheet, "a Codex role's, too")

	d := s.Crew.Roles[s.Crew.Dispatcher]
	assert.NotContains(t, s.BootText(d), "Command sheet", "the dispatcher")

	d.Runtime = "codex"
	assert.NotContains(t, s.BootText(d), "Command sheet", "a Codex dispatcher too")

	d.Runtime, r.Runtime, r.Boot = "", "", ""
	assert.NotContains(t, s.BootText(r), CommandSheet, "a role with no boot starts with no prompt, and hears none of the rules")
}

// The sheet comes after every other rule, whatever the crew switches on, so no other rule moves for it.
func TestCommandSheetComesAfterTheOtherRules(t *testing.T) {
	body := "read_guard: true\ncrossing: false\ndecide: true\nowner_lang: de\nlessons: {on: true}\n" + crewYAML
	f := fixtureWith(t, body)
	r := f.s.Crew.Roles["designer"]
	r.Boot = "read AGENTS.md"

	boot := f.s.BootText(r)
	require.Equal(t, 1, strings.Count(boot, CommandSheet))

	for _, rule := range []string{OwnerRules, WaitRule, DecideRule, OwnerLangRule("de"), ReadRule, LessonRule} {
		at := strings.Index(boot, rule)
		require.GreaterOrEqual(t, at, 0, rule)
		assert.Less(t, at, strings.Index(boot, CommandSheet), "%.40s…", rule)
	}

	assert.NotContains(t, boot, CrossingRule, "crossing: false leaves its sentence out, the sheet stays")
	assert.True(t, strings.HasSuffix(f.s.rulesText(r, "read AGENTS.md"), CommandSheet))
}

// The sheet is paid on every start of every role: it stays within its bound, in characters and in bytes, and doctor's
// rules size counts it.
func TestCommandSheetStaysShortAndIsCounted(t *testing.T) {
	assert.LessOrEqual(t, utf8.RuneCountInString(CommandSheet), CommandSheetMax)
	assert.LessOrEqual(t, len(CommandSheet), CommandSheetMax)
	assert.Equal(t, 1500, CommandSheetMax, "the bound is a decision: raise it only on purpose")

	withBoot := strings.Replace(crewYAML, "  designer:\n", "  designer:\n    boot: read the brief\n", 1)
	f := fixtureWith(t, withBoot)
	assert.Equal(t, len(seatRules)+2+len(BellRule)+2, f.s.RulesSize(f.s.Crew.Roles["designer"]), "a seat: its rules with the sheet")

	d := f.s.Crew.Roles["dispatcher"]
	assert.Less(t, f.s.RulesSize(d), len(RoleRules)+len(RemoteRule)+len(BellRule)+len(CommandSheet), "the dispatcher pays no sheet")
}

// Each line of the sheet is a command, " # ", and what it is for, so a role can run a line as it stands; the first line
// names the sheet and the last one the JSON of a checkpoint and a result.
func TestCommandSheetLinesAreCommandsWithAReason(t *testing.T) {
	lines := strings.Split(CommandSheet, "\n")
	require.Greater(t, len(lines), 10)
	assert.True(t, strings.HasPrefix(lines[0], "[zmina] Command sheet"))
	assert.True(t, strings.HasPrefix(lines[len(lines)-1], "Checkpoint and result JSON:"))

	for _, line := range lines[1 : len(lines)-1] {
		cmd, why, ok := strings.Cut(line, " # ")
		require.True(t, ok, line)
		assert.True(t, strings.HasPrefix(cmd, "zmina "), line)
		assert.NotEmpty(t, why, line)
	}

	// The sections the sheet names are the ones a crew without a handoff shape of its own is asked for.
	r := &crew.Role{}
	shape := (&crew.Crew{}).HandoffFor(r)

	var names []string
	for _, sec := range shape.Sections {
		names = append(names, sec.Name)
	}

	assert.Contains(t, CommandSheet, "default: "+strings.Join(names, ", "))
}
