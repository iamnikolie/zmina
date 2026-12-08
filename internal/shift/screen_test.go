package shift

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/registry"
)

func TestBlockedScreenIsToldOnce(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	require.NoError(t, f.s.Up("designer"))
	f.status("designer", "idle", *f.now)

	*f.now = f.now.Add(3 * time.Minute)
	f.tm.drafts["designer"] = "-"
	f.tm.screen = "╭──────╮\n Do you trust the files in this folder?\n ❯ 1. Yes, proceed\n   2. No, exit\n╰──────╯"

	f.s.Tick()
	assert.Empty(t, notesOf(f, "designer"), "not yet: it may be drawing")

	*f.now = f.now.Add(4 * time.Minute)
	f.s.Tick()
	require.Len(t, notesOf(f, "designer"), 1)
	assert.Contains(t, notesOf(f, "designer")[0], "designer: no input line on its screen for 4 min, waiting on: "+
		"Do you trust the files in this folder? / ❯ 1. Yes, proceed / 2. No, exit")

	f.s.State.Notes = nil
	*f.now = f.now.Add(10 * time.Minute)
	f.s.Tick()
	assert.Empty(t, notesOf(f, "designer"), "once per stretch")

	f.tm.drafts["designer"] = ""
	f.s.Tick()
	f.tm.drafts["designer"] = "-"
	*f.now = f.now.Add(5 * time.Minute)
	f.s.Tick()
	*f.now = f.now.Add(5 * time.Minute)
	f.s.Tick()
	assert.Len(t, notesOf(f, "designer"), 1, "a new stretch is told again")
}

func TestAPIErrorAndLimitAreToldOnce(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	require.NoError(t, f.s.Up("designer"))
	f.status("designer", "idle", *f.now)
	*f.now = f.now.Add(3 * time.Minute)

	f.rg.errors["sid-designer"] = "API Error: 529 overloaded."
	f.s.Tick()
	f.s.Tick()
	assert.Equal(t, []string{"designer: its last turn ended in an API error: API Error: 529 overloaded."},
		notesOf(f, "designer"))

	f.s.State.Notes = nil
	f.tm.screen = "❯ what does a usage limit reached screen look like?\n\n  ⎿  You've hit your limit · resets 9pm\n\n❯ "
	f.s.Tick()
	f.s.Tick()
	assert.Equal(t, []string{"designer: stopped by a usage limit: ⎿ You've hit your limit · resets 9pm"},
		notesOf(f, "designer"), "the notice, not the question about it")
}

func TestTypedLineThatDoesNotLand(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	require.NoError(t, f.s.Up("designer"))
	f.status("designer", "idle", *f.now)
	f.tm.onType = nil // this claude takes nothing

	*f.now = f.now.Add(3 * time.Minute)
	require.NoError(t, f.s.Queue("designer", "review the landing"))
	require.NoError(t, f.s.Queue("designer", "then the footer"))

	f.s.Tick()
	assert.Equal(t, []string{"review the landing"}, f.tm.typed["designer"])

	*f.now = f.now.Add(time.Minute)
	f.s.Tick()
	assert.Len(t, f.tm.typed["designer"], 1, "nothing new before the first line lands")

	// It sits in the input line: Enter was lost.
	f.tm.drafts["designer"] = "review the landing"
	*f.now = f.now.Add(time.Minute)
	f.s.Tick()
	assert.Equal(t, []string{"Enter"}, f.tm.keys["designer"])

	// Gone from the input with no status confirmation: inspect before any replay.
	f.tm.drafts["designer"] = ""
	*f.now = f.now.Add(2 * time.Minute)
	f.s.Tick()
	assert.Equal(t, []string{"review the landing", "then the footer"}, f.tm.typed["designer"])

	*f.now = f.now.Add(2 * time.Minute)
	f.s.Tick()
	*f.now = f.now.Add(2 * time.Minute)
	f.s.Tick()
	assert.NotEmpty(t, f.s.State.Role("designer").Failed, "unconfirmed: kept in zmina lines")
	assert.Contains(t, strings.Join(f.tm.typed["designer"], "|"), "then the footer", "the queue moves on")
}

func TestTypedLineLands(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	require.NoError(t, f.s.Up("designer"))
	f.status("designer", "idle", *f.now)

	*f.now = f.now.Add(3 * time.Minute)
	require.NoError(t, f.s.Queue("designer", "one"))
	require.NoError(t, f.s.Queue("designer", "two"))

	f.s.Tick()
	*f.now = f.now.Add(time.Minute)
	f.s.Tick()
	assert.Equal(t, []string{"one", "two"}, f.tm.typed["designer"], "its status changed: the next line goes")
	assert.Empty(t, f.tm.keys["designer"])
}

// notesOf are the waiting health notes about one role.
func notesOf(f fix, role string) []string {
	var out []string

	for _, n := range f.s.State.Notes {
		if strings.HasPrefix(n, role+":") {
			out = append(out, n)
		}
	}

	return out
}

func TestRolePathLeavesTempShimsOut(t *testing.T) {
	assert.Equal(t, "/Users/me/.local/bin:/opt/homebrew/bin:/usr/bin",
		RolePath("/var/folders/5s/x/T/cmux-cli-shims/F3CB:/Users/me/.local/bin:/tmp/x/bin:/opt/homebrew/bin::/usr/bin"))
}

func TestUpInAnotherDir(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	dir := t.TempDir()

	require.NoError(t, f.s.UpWith("designer#2", UpOptions{Dir: dir}))
	assert.Equal(t, dir, f.s.State.Role("designer#2").Dir)
	assert.Equal(t, dir, f.tm.dirs["designer#2"])

	for _, v := range f.s.Views() {
		if v.Role == "designer#2" {
			assert.Equal(t, dir, v.Dir)
		}
	}
}

func TestTrustAnsweredOnlyInItsOwnWorktree(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	wt := filepath.Join(f.s.Crew.Layout().Worktrees(), "api-T-3")
	f.tm.screen = " Accessing workspace:\n " + wt + "\n Quick safety check: Is this a project you created or one you trust?\n\n" +
		" ❯ No, exit\n   Yes, I trust this folder\n\n Enter to confirm · Esc to cancel"

	require.NoError(t, f.s.UpWith("designer#2", UpOptions{Dir: wt}))
	require.NoError(t, f.s.UpWith("designer#3", UpOptions{Dir: t.TempDir()}))
	f.tm.drafts["designer#2"], f.tm.drafts["designer#3"] = "-", "-"

	*f.now = f.now.Add(time.Minute)
	f.s.Tick()
	assert.Equal(t, []string{"Down", "Enter"}, f.tm.keys["designer#2"], "its own task worktree, without the boot grace")
	assert.Empty(t, f.tm.keys["designer#3"], "any other folder is a person's call")
	assert.True(t, f.ev.has("designer#2", "trusted"))

	f.s.Tick()
	assert.Len(t, f.tm.keys["designer#2"], 2, "once per start")
}

// A Claude role with a kit started in the dir its own dir: key names gets the trust question answered, once per start and
// logged with that dir; so does its instance there. Its instance started elsewhere, a kit role in the crew's dir, a role
// with no kit and a kit role whose dir is the home dir are left to a person.
func TestTrustAnsweredInAKitRolesOwnDir(t *testing.T) {
	own, home := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)

	f, _ := nativeFixture(t, `namespace: /ns
claude: claude
kit_from: [`+kitLibrary(t)+`]
roles:
  dispatcher:
    boot: read d and boot
  alex:
    dir: `+own+`
    kit: {skills: [review]}
    instances: 3
  sam:
    kit: {skills: [notes]}
  kim:
    dir: `+own+`
  lee:
    dir: `+home+`
    kit: {skills: [notes]}
`)
	f.tm.screen = " Accessing workspace:\n " + own + "\n Quick safety check: Is this a project you created or one you trust?\n\n" +
		" ❯ No, exit\n   Yes, I trust this folder\n\n Enter to confirm · Esc to cancel"

	require.NoError(t, f.s.Up("alex"))
	require.NoError(t, f.s.Up("alex#2"))
	require.NoError(t, f.s.UpWith("alex#3", UpOptions{Dir: t.TempDir()}))

	for _, name := range []string{"sam", "kim", "lee"} {
		require.NoError(t, f.s.Up(name))
	}

	for _, name := range []string{"alex", "alex#2", "alex#3", "sam", "kim", "lee"} {
		f.tm.drafts[name] = "-"
	}

	*f.now = f.now.Add(time.Minute)
	f.s.Tick()

	for _, name := range []string{"alex", "alex#2"} {
		assert.Equal(t, []string{"Down", "Enter"}, f.tm.keys[name], "%s: a kit role in its own dir", name)
		assert.True(t, f.ev.has(name, "trusted"), name)
	}

	assert.Empty(t, f.tm.keys["alex#3"], "started in another dir")
	assert.Empty(t, f.tm.keys["sam"], "the crew's dir is not the role's own")
	assert.Empty(t, f.tm.keys["kim"], "no kit")
	assert.Empty(t, f.tm.keys["lee"], "the home dir holds every folder")

	real, err := filepath.EvalSymlinks(own)
	require.NoError(t, err)

	for _, e := range f.ev.list {
		if e.Event == "trusted" {
			assert.Equal(t, real, e.Detail, "logged with the dir it answered for")
		}
	}

	f.s.Tick()
	assert.Len(t, f.tm.keys["alex"], 2, "once per start")
}

// trustScreen is Claude Code's folder-trust question, its cursor on "No, exit".
const trustScreen = " Quick safety check: Is this a project you created or one you trust?\n\n" +
	" ❯ No, exit\n   Yes, I trust this folder\n\n Enter to confirm · Esc to cancel"

// The kit trust answers for where the session runs, not for what the crew file says now: a role with no kit waiting on
// the question in the crew's dir, and a kit role waiting on it in the home dir, are not answered once the file is edited
// to give them a kit and a dir of their own while the question waits.
func TestKitTrustAnswersOnlyWhereTheSessionRuns(t *testing.T) {
	own, home := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)

	lib := kitLibrary(t)
	f, _ := nativeFixture(t, `namespace: /ns
claude: claude
kit_from: [`+lib+`]
roles:
  dispatcher:
    boot: read d and boot
  sam:
    boot: hi
  lee:
    dir: `+home+`
    kit: {skills: [notes]}
`)
	f.tm.screen = trustScreen

	for _, name := range []string{"sam", "lee"} {
		require.NoError(t, f.s.Up(name))
		f.tm.drafts[name] = "-"
	}

	*f.now = f.now.Add(time.Minute)
	f.s.Tick()
	require.Empty(t, f.tm.keys["sam"])
	require.Empty(t, f.tm.keys["lee"])

	raw, err := os.ReadFile(f.s.Crew.Path)
	require.NoError(t, err)

	edited := strings.Replace(string(raw), "    boot: hi\n", "    boot: hi\n    dir: "+own+"\n    kit: {skills: [notes]}\n", 1)
	edited = strings.Replace(edited, "    dir: "+home+"\n", "    dir: "+own+"\n", 1)
	require.NotEqual(t, string(raw), edited)
	require.NoError(t, os.WriteFile(f.s.Crew.Path, []byte(edited), 0o600))

	c, err := crew.Load(f.s.Crew.Path)
	require.NoError(t, err)
	f.s.Crew = c

	*f.now = f.now.Add(time.Minute)
	f.s.Tick()
	assert.Empty(t, f.tm.keys["sam"], "started without a kit in the crew's dir")
	assert.Empty(t, f.tm.keys["lee"], "started in the home dir")
	assert.False(t, f.ev.has("sam", "trusted"))
	assert.False(t, f.ev.has("lee", "trusted"))
}

// The never-home rule reads through links: a kit role whose dir: is a link to the home dir, or to a dir that holds it, is
// left to a person; one whose dir: links to a dir of its own is answered, logged with the dir the link leads to.
func TestKitTrustSeesThroughLinks(t *testing.T) {
	top := t.TempDir()
	home, own := filepath.Join(top, "home"), t.TempDir()
	require.NoError(t, os.Mkdir(home, 0o700))
	t.Setenv("HOME", home)

	links := t.TempDir()
	for link, to := range map[string]string{"to-home": home, "to-top": top, "to-own": own} {
		require.NoError(t, os.Symlink(to, filepath.Join(links, link)))
	}

	f, _ := nativeFixture(t, `namespace: /ns
claude: claude
kit_from: [`+kitLibrary(t)+`]
roles:
  dispatcher:
    boot: read d and boot
  alex:
    dir: `+filepath.Join(links, "to-home")+`
    kit: {skills: [notes]}
  sam:
    dir: `+filepath.Join(links, "to-top")+`
    kit: {skills: [notes]}
  kim:
    dir: `+filepath.Join(links, "to-own")+`
    kit: {skills: [notes]}
`)
	f.tm.screen = trustScreen

	for _, name := range []string{"alex", "sam", "kim"} {
		require.NoError(t, f.s.Up(name))
		f.tm.drafts[name] = "-"
	}

	*f.now = f.now.Add(time.Minute)
	f.s.Tick()
	assert.Empty(t, f.tm.keys["alex"], "a link to the home dir")
	assert.Empty(t, f.tm.keys["sam"], "a link to a dir that holds the home dir")
	assert.Equal(t, []string{"Down", "Enter"}, f.tm.keys["kim"], "a link to a dir of its own")

	real, err := filepath.EvalSymlinks(own)
	require.NoError(t, err)

	for _, e := range f.ev.list {
		if e.Event == "trusted" {
			assert.Equal(t, "kim", e.Role)
			assert.Equal(t, real, e.Detail)
		}
	}
}

func TestNowLine(t *testing.T) {
	screen := strings.Join([]string{
		"⏺ Reading the crew file first.",
		"⏺ Bash(go test ./...)",
		"  ⎿  ok  github.com/x/y",
		"⏺ Tests pass. Now the page: rows, the todo first, then the crew, with the",
		"  stale rule from the decision.",
		"",
		"⏺ Update(cmd/ui.go)",
		"  ⎿  Added 4 lines",
		"⏺ Read 3 files (ctrl+o to expand)",
		"⏺ Running 4 shell commands…",
		"⏺ Making 1 edit +38, running 1 shell command…",
		"⏺ Agent \"renderer: play mode\"",
		"⏺ main ◯ general-purpose renderer: play mode · ↑ 950 tokens",
		"⏺ mcp__oko__shot (MCP)(path: \"x\")",
		"· Pondering… (3m 26s · ↓ 15.6k tokens)",
		"───",
		"❯ ",
	}, "\n")
	assert.Equal(t, "Tests pass. Now the page: rows, the todo first, then the crew, with the stale rule from the decision.",
		NowLine(screen), "the last words, joined across the wrap; tool calls skipped")
	assert.Empty(t, NowLine("⏺ Bash(ls)\n❯ "))
	assert.Empty(t, NowLine(""))
}

func TestViewsShowPromptAndNow(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	require.NoError(t, f.s.Up("designer"))
	f.status("designer", "busy", *f.now)
	f.tm.screen = "⏺ Checking the contrast of the new tokens.\n───\n❯ "

	f.s.Tick()

	started := *f.now
	*f.now = f.now.Add(5 * time.Minute)

	v := viewOf(f, "designer")
	assert.False(t, v.Prompt)
	assert.Equal(t, "Checking the contrast of the new tokens.", v.Now)
	assert.Equal(t, started, v.NowAt, "since the beat that first read it")

	f.tm.screen = "⏺ Contrast passes; writing DECISIONS.md.\n───\n❯ "
	assert.Equal(t, *f.now, viewOf(f, "designer").NowAt, "a line newer than the last beat: now")

	f.tm.drafts["designer"] = "-"
	f.tm.screen = " Do you want to proceed?\n ❯ 1. Yes\n   2. No"
	assert.True(t, viewOf(f, "designer").Prompt, "a dialog instead of the input line")
}

func TestBusyViewKeepsLastStatusAfterItScrollsAway(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	require.NoError(t, f.s.Up("designer"))
	f.status("designer", "busy", *f.now)
	f.tm.screen = "⏺ Checking the contrast.\n───\n❯ "
	f.s.Tick()
	started := *f.now

	*f.now = f.now.Add(time.Minute)
	f.tm.screen = "⏺ Bash(go test ./...)\n  ⎿  running\n───\n❯ "
	for range 2 {
		v := viewOf(f, "designer")
		assert.Equal(t, "busy", v.Status)
		assert.Equal(t, "Checking the contrast.", v.Now)
		assert.Equal(t, started, v.NowAt)
		f.s.Tick()
	}

	f.tm.screen = "⏺ Contrast passes.\n───\n❯ "
	v := viewOf(f, "designer")
	assert.Equal(t, "Contrast passes.", v.Now)
	assert.Equal(t, *f.now, v.NowAt)
}

func viewOf(f fix, role string) View {
	for _, v := range f.s.Views() {
		if v.Role == role {
			return v
		}
	}

	return View{}
}

const dispatcherOnly = "namespace: /ns\nclaude: claude\ntimezone: UTC\nroles:\n  dispatcher:\n    boot: read d and boot\n"

// A long line typed in one burst can land in Claude Code's input line with its Enter taken as part of a paste: the
// line is pressed again at once, and it goes.
func TestTypedLineWhoseEnterIsLostIsPressedAgain(t *testing.T) {
	f := fixtureWith(t, dispatcherOnly)
	require.NoError(t, f.s.Up("dispatcher"))
	f.status("dispatcher", "idle", *f.now)
	*f.now = f.now.Add(3 * time.Minute)
	f.tm.enterLost = map[string]int{"dispatcher": 1}

	_, err := f.s.NoteSent("remote box/ops", "«the dump is ready»", f.now.Add(-time.Minute))
	require.NoError(t, err)
	f.s.Tick()

	assert.Equal(t, []string{"[zmina] remote box/ops: «the dump is ready» (sent 12:02)"}, f.tm.typed["dispatcher"])
	assert.Equal(t, []string{"Enter"}, f.tm.keys["dispatcher"], "pressed again")
	assert.Empty(t, f.tm.drafts["dispatcher"], "sent")
	assert.Empty(t, f.s.State.Signals)
	assert.Empty(t, f.s.State.SignalSent)
}

// A line whose Enter never sends it is not left in the input line: cleared, and it waits for the next beat.
func TestTypedLineThatStaysIsClearedNotLeft(t *testing.T) {
	f := fixtureWith(t, dispatcherOnly)
	require.NoError(t, f.s.Up("dispatcher"))
	f.status("dispatcher", "idle", *f.now)
	*f.now = f.now.Add(3 * time.Minute)
	f.tm.enterLost = map[string]int{"dispatcher": 10}

	_, err := f.s.Note("mr-watch", "!35 merged", false)
	require.NoError(t, err)
	f.s.Tick()

	assert.Equal(t, []string{"Enter", "Enter", "C-e", "C-u"}, f.tm.keys["dispatcher"])
	assert.Empty(t, f.tm.drafts["dispatcher"], "never left typed")
	assert.Equal(t, []string{"mr-watch: !35 merged"}, f.s.State.Signals, "still waits")
	assert.Nil(t, f.s.State.Role("dispatcher").Sent)
}

// The failure of 1 Nov: a remote line sat typed in the dispatcher's input line for hours. Its status moved (the
// owner wrote through Remote Control) and a background shell kept it off idle, so the line counted as landed, the
// draft held every later line back, and Enter was never pressed again. A line zmina typed that still sits in the
// input line is zmina's own: it gets Enter, and the queue moves on.
func TestOwnLineLeftInInputLineIsPressedNotWaitedOn(t *testing.T) {
	f := fixtureWith(t, dispatcherOnly)
	require.NoError(t, f.s.Up("dispatcher"))
	f.status("dispatcher", "idle", *f.now)
	*f.now = f.now.Add(3 * time.Minute)

	stuck := "[zmina] remote box/ops: «shop P1 is up, MR !3» (sent 11:55)"
	d := f.s.State.Role("dispatcher")
	d.Sent = &Sent{Line: stuck, At: *f.now}
	f.tm.drafts["dispatcher"] = stuck
	f.tm.enterLost = map[string]int{}

	// The owner writes through Remote Control: the status moves, the line stays put; a background shell keeps
	// the status busy after the turn ends.
	*f.now = f.now.Add(time.Minute)
	f.status("dispatcher", "busy", *f.now)
	f.rg.ended = map[string]bool{"sid-dispatcher": true}

	_, err := f.s.NoteSent("remote box/ops", "«deploy is done»", f.now.Add(-9*time.Hour))
	require.NoError(t, err)

	f.s.Tick()
	assert.Empty(t, f.tm.keys["dispatcher"], "inside confirmAfter: still given time")
	assert.Empty(t, f.tm.typed["dispatcher"])

	*f.now = f.now.Add(time.Minute)
	f.s.Tick()
	assert.Equal(t, []string{"Enter"}, f.tm.keys["dispatcher"], "its own line gets Enter")
	assert.Empty(t, f.tm.drafts["dispatcher"])

	*f.now = f.now.Add(time.Minute)
	f.s.Tick()
	require.Len(t, f.tm.typed["dispatcher"], 1, "the queue moves on")
	assert.Equal(t, "[zmina] remote box/ops: «deploy is done» (sent 03:04, delivered 12:06, 9h late, stale)",
		f.tm.typed["dispatcher"][0])
}

func TestLateness(t *testing.T) {
	now := time.Date(2026, 11, 1, 21, 11, 0, 0, time.UTC)

	for sent, want := range map[time.Time]string{
		{}:                                       "",
		now.Add(-2 * time.Minute):                " (sent 21:09)",
		now.Add(-40 * time.Minute):               " (sent 20:31, delivered 21:11, 40m late)",
		now.Add(-(9*time.Hour + 16*time.Minute)): " (sent 11:55, delivered 21:11, 9h late, stale)",
		now.Add(-50 * time.Hour):                 " (sent Fri 30 Oct 19:11, delivered 21:11, 2d late, stale)",
	} {
		assert.Equal(t, want, Lateness(sent, now, time.UTC))
	}
}

func TestQueuedFailureImmediatelyNamesTaskToDispatcher(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	require.NoError(t, f.s.Up("designer"))
	*f.now = f.now.Add(bootPause)
	f.status("designer", "idle", *f.now)
	require.NoError(t, f.s.Queue("designer", "[zmina T-1] read the packet"))
	f.tm.enterLost = map[string]int{"designer": submitTries + 1} // its Enter never sends it: errUnsent
	f.s.deliverInbox("designer", *f.now)
	require.Len(t, f.s.State.Notes, 1)
	assert.Contains(t, f.s.State.Notes[0], "designer: delivery failed (T-1)")
	assert.Contains(t, f.s.State.Notes[0], "Enter did not send")
	assert.Empty(t, f.s.State.Role("designer").Failed, "alert before retries are exhausted")
	f.s.deliverInbox("designer", *f.now)
	assert.Len(t, f.s.State.Notes, 1, "same failure coalesces while queued")
}

// The dispatcher is told which of the two a blocked role waits on when the session file says; a file that does not
// say leaves the note as it was.
func TestBlockedNoteSaysWhatTheRoleWaitsOn(t *testing.T) {
	for name, tc := range map[string]struct {
		waitingFor string
		want       string
	}{
		"a question":          {"input needed", "no input line on its screen for 4 min, waiting on a question: "},
		"a permission prompt": {"permission prompt", "no input line on its screen for 4 min, waiting on a permission prompt: "},
		"the file is silent":  {"", "no input line on its screen for 4 min, waiting on: "},
	} {
		t.Run(name, func(t *testing.T) {
			f := fixtureWith(t, crewYAML)
			require.NoError(t, f.s.Up("designer"))
			f.rg.byPID[f.tm.up["designer"]] = &registry.Session{Status: "waiting", WaitingFor: tc.waitingFor,
				StatusUpdatedAt: f.now.UnixMilli(), SessionID: "sid-designer"}

			*f.now = f.now.Add(3 * time.Minute)
			f.tm.drafts["designer"] = "-"
			f.tm.screen = "Which screen first?\n❯ 1. Home\n  2. Talk"

			f.s.Tick()
			*f.now = f.now.Add(4 * time.Minute)
			f.s.Tick()

			require.Len(t, notesOf(f, "designer"), 1)
			assert.Contains(t, notesOf(f, "designer")[0], "designer: "+tc.want+"Which screen first?")
		})
	}
}

// A dialog that holds a boot is named by what the session file says it is, too.
func TestBootNoteSaysWhatHoldsTheBoot(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	require.NoError(t, f.s.Up("designer"))
	f.rg.byPID[f.tm.up["designer"]] = &registry.Session{Status: "waiting", WaitingFor: "permission prompt",
		StatusUpdatedAt: f.now.UnixMilli(), SessionID: "sid-designer"}
	f.tm.drafts["designer"] = "-"
	f.tm.screen = "Allow this?\n❯ 1. Yes\n  2. No"

	*f.now = f.now.Add(time.Minute)
	notes := f.s.watchScreen("designer", *f.now)
	require.Len(t, notes, 1)
	assert.Contains(t, notes[0], "designer: up 60 s and still no input line, a permission prompt holds its boot")
}
