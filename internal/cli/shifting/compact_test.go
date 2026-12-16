package shifting

import (
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/stretchr/testify/assert"
)

// The default views are what an agent reads on every turn after it: they stay small however big the crew or the
// task, and the detail is one flag away. These tests pin the size.

// A seat that died on boot says so in the down line, and the wide view (zmina ls <role>) says how: its exit status, its last
// line or that it printed nothing, the screen kept. A session ended with /exit after a long run is no news.
func TestLsSaysHowADownSeatEnded(t *testing.T) {
	at := time.Date(2026, 12, 8, 10, 20, 52, 0, time.Local)
	early := shift.View{Role: "dispatcher", State: shift.PresenceDown,
		Ended: &shift.RoleEnd{At: at, Exit: "status 1", Screen: "screens/dispatcher-20261208-102052.txt", Early: true}}

	assert.Equal(t, " (ended 10:20 status 1)", downMarks(early))
	assert.Equal(t, "dispatcher ended 12-08 10:20 on boot, status 1, printed nothing, screen screens/dispatcher-20261208-102052.txt",
		endLine(early))

	said := shift.View{Role: "dev", Ended: &shift.RoleEnd{At: at, Exit: "signal 9", Last: "Error: no such flag"}}
	assert.Equal(t, `dev ended 12-08 10:20, signal 9, last line "Error: no such flag"`, endLine(said))

	quit := shift.View{Role: "dev", Ended: &shift.RoleEnd{At: at, Exit: "status 0", Last: "Resume this session with:"}}
	assert.Empty(t, downMarks(quit))
	assert.Empty(t, endLine(quit))
}

func TestCompactScreen(t *testing.T) {
	screen := strings.Join([]string{
		"⏺ Done: the fix is in.   ",
		"",
		"  - tests green",
		"",
		"✻ Baked for 2m",
		"──────────────────────── dev ──",
		"❯ a draft",
		"────────────────────────────────",
		"  ~/work (main) [Opus] ctx:44%",
		"  ⏵⏵ bypass permissions on (shift+tab to cycle) · ← 1 agent",
	}, "\n")

	assert.Equal(t, "⏺ Done: the fix is in.\n  - tests green\n✻ Baked for 2m\n❯ a draft", compactScreen(screen, 20))
	assert.Equal(t, "✻ Baked for 2m\n❯ a draft", compactScreen(screen, 2))

	inline := strings.Join([]string{
		"⏺ Which one?",
		"❯ 1. the first",
		"  2. the second",
		"────────────────────────────────",
		"❯ ",
		"────────────────────────────────",
		"  [Sonnet] ctx:10%",
		"  ? for shortcuts",
	}, "\n")
	assert.Equal(t, "⏺ Which one?\n❯ 1. the first\n  2. the second\n❯", compactScreen(inline, 20),
		"options above the input box are history; the box's own footer goes")

	draft := "──────\n❯ first line\n  second line\n──────\n  ~/work [Opus]\n  ⏸ plan mode on (shift+tab to cycle)"
	assert.Equal(t, "❯ first line\n  second line", compactScreen(draft, 20), "a draft on two lines stays whole")

	unknown := "──────\n❯ \n──────\n  something we do not know"
	assert.Equal(t, "❯\n  something we do not know", compactScreen(unknown, 20), "a line not known as footer stays")

	assert.Equal(t, "a\nb", compactScreen("a\n\n\nb\n", 20), "no input line: only blank lines go")
}

// A dialog on screen is never cut, whatever its shape and whatever input boxes the history above it holds: the
// question, every option and the confirm hint stay.
func TestCompactScreenKeepsDialogs(t *testing.T) {
	history := []string{
		"────────────────────────────────",
		"❯ previous request",
		"────────────────────────────────",
		"  ~/work (main) [Opus] ctx:44%",
		"  ⏵⏵ bypass permissions on (shift+tab to cycle)",
		"⏺ Working",
	}
	plain := []string{"Do you trust this folder?", "", "❯ 1. Yes, proceed", "  2. No, exit", "", "Enter to confirm"}
	boxed := []string{
		"╭──────────────────────────────╮",
		"│ Allow this command?          │",
		"│ ❯ 1. Yes                     │",
		"│   2. No, and tell Claude why │",
		"╰──────────────────────────────╯",
		"  Esc to cancel",
	}
	ruled := []string{
		"────────────────────────────────",
		" Bash command",
		"   rm -rf build",
		" Do you want to proceed?",
		" ❯ 1. Yes",
		"   2. Yes, and don't ask again",
		"   3. No (esc)",
		"────────────────────────────────",
		"  Esc to cancel · Tab to amend",
	}
	numbered := []string{
		"────────────────────────────────",
		"❯ 1. Keep the old name",
		"  2. Rename it",
		"────────────────────────────────",
		"  Enter to select · ↑/↓ to navigate",
	}
	cat := func(parts ...[]string) string {
		var all []string
		for _, p := range parts {
			all = append(all, p...)
		}

		return strings.Join(all, "\n")
	}

	cases := map[string]struct {
		screen string
		keep   []string
	}{
		"plain":                     {cat(plain), []string{"Do you trust this folder?", "2. No, exit", "Enter to confirm"}},
		"boxed":                     {cat(boxed), []string{"Allow this command?", "2. No, and tell Claude why", "Esc to cancel"}},
		"ruled":                     {cat(ruled), []string{"Do you want to proceed?", "3. No (esc)", "Esc to cancel"}},
		"numbered":                  {cat(numbered), []string{"1. Keep the old name", "2. Rename it", "Enter to select"}},
		"plain after history":       {cat(history, plain), []string{"Do you trust this folder?", "2. No, exit", "Enter to confirm"}},
		"boxed after history":       {cat(history, boxed), []string{"Allow this command?", "2. No, and tell Claude why", "Esc to cancel"}},
		"ruled after history":       {cat(history, ruled), []string{"Do you want to proceed?", "3. No (esc)", "Esc to cancel"}},
		"numbered after history":    {cat(history, numbered), []string{"1. Keep the old name", "2. Rename it", "Enter to select"}},
		"boxed after two histories": {cat(history, history, boxed), []string{"Allow this command?", "2. No, and tell Claude why", "Esc to cancel"}},
		"plain after two histories": {cat(history, history, plain), []string{"Do you trust this folder?", "2. No, exit", "Enter to confirm"}},
		"boxed after a bare history box": {cat([]string{"────", "❯ previous request", "────", "⏺ Working"}, boxed),
			[]string{"Allow this command?", "2. No, and tell Claude why", "Esc to cancel"}},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got := compactScreen(c.screen, 40)
			for _, k := range c.keep {
				assert.Contains(t, got, k)
			}
		})
	}
}
