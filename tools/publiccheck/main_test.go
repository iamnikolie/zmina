package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestSSHHosts(t *testing.T) {
	config := strings.Join([]string{
		"# Host commented-out",
		"Host alpha # a comment after the names",
		"  HostName localhost",
		"Host beta gamma#not-a-comment",
		`Host "quoted host" delta`,
		"Host 'single' 'two words'",
		`Host it\'s back\\slash sp\ ace "in\"side"`,
		`Host mid"dle"word`,
		"Host=epsilon",
		"Host = zeta",
		"host *.wild one? !negated eta",
		"Match host theta",
		`Host 'unclosed`,
		"",
		"\tHost\tiota",
	}, "\n")

	got := sshHosts(strings.NewReader(config))
	want := []string{"alpha", "beta", "gamma#not-a-comment", "quoted host", "delta", "single", "two words",
		"it's", `back\slash`, "sp ace", `in"side`, "middleword", "epsilon", "zeta", "eta", "iota"}

	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("hosts = %q, want %q", got, want)
	}
}

// A host alias written in quotes is the alias itself: a source line naming it bare is a finding.
func TestSSHQuotedHostIsBanned(t *testing.T) {
	for _, config := range []string{"Host 'alpha'\n HostName localhost\n", "Host \"alpha\"\n", "Host=alpha\n"} {
		home := writeHome(t, config)

		rules, err := banned(home, "HEAD")
		if err != nil {
			t.Fatal(err)
		}

		if hits := check(rules, "fixture:1", "ssh alpha"); len(hits) != 1 {
			t.Fatalf("%q: alias not protected: %v", config, hits)
		}

		if hits := check(rules, "fixture:2", "ssh 'alpha'"); len(hits) != 1 {
			t.Fatalf("%q: quoted use not found: %v", config, hits)
		}
	}
}

// Words of a comment after a Host line's names are not hosts: they would flag every line that uses them.
func TestSSHCommentIsNotAHost(t *testing.T) {
	home := writeHome(t, "Host review-example # inbox channel\n  HostName localhost\n")

	rules, err := banned(home, "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	if hits := check(rules, "fixture:1", "inbox channel"); len(hits) != 0 {
		t.Fatalf("comment words taken as hosts: %v", hits)
	}

	if hits := check(rules, "fixture:2", "ssh review-example"); len(hits) != 1 {
		t.Fatalf("the host itself: %v", hits)
	}
}

// A short lowercase host's all-caps spelling is another word: the unit GB is not the host gb.
func TestSSHHostCapsIsAnotherWord(t *testing.T) {
	home := writeHome(t, "Host gb\n  HostName localhost\n")

	rules, err := banned(home, "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	if hits := check(rules, "fixture:1", "sizes in MB under 1 GB, else GB"); len(hits) != 0 {
		t.Fatalf("the unit taken as the host: %v", hits)
	}

	for _, line := range []string{"ssh gb", "ssh Gb", "GB and gb", "GB gb"} {
		if hits := check(rules, "fixture:2", line); len(hits) != 1 {
			t.Fatalf("%q: host not found: %v", line, hits)
		}
	}

	// A longer name is no abbreviation: in capitals it is still the name.
	home = writeHome(t, "Host review-example\n  HostName localhost\n")

	if rules, err = banned(home, "HEAD"); err != nil {
		t.Fatal(err)
	}

	if hits := check(rules, "fixture:3", "ssh REVIEW-EXAMPLE"); len(hits) != 1 {
		t.Fatalf("a long name in capitals let through: %v", hits)
	}
}

// A machine with no crews, no mesh, no ssh config and no denylist bans nothing of its own, and fails nothing.
func TestNoLocalState(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ZMINA_PUBLIC_DENYLIST", filepath.Join(home, "missing"))
	t.Setenv("ZMINA_PUSH_DENYLIST", filepath.Join(home, "missing"))

	rules, err := banned(home, "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	if len(rules) != 0 {
		t.Fatalf("rules = %d, want none", len(rules))
	}

	if hits := check(rules, "fixture:1", "alex at acme on 127.0.0.1, /Users/alex/src"); len(hits) != 0 {
		t.Fatalf("neutral line flagged: %v", hits)
	}

	// Built here, so this file does not trip the check it tests.
	if hits := check(rules, "fixture:2", strings.Join([]string{"10", "1", "2", "3"}, ".")+" /"+"home/someone"); len(hits) != 2 {
		t.Fatalf("an address and a private path: %v", hits)
	}
}

func writeHome(t *testing.T, sshConfig string) string {
	t.Helper()

	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(home, ".ssh", "config"), []byte(sshConfig), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("ZMINA_PUBLIC_DENYLIST", filepath.Join(home, "missing"))

	return home
}

// The pre-push hook's denylist is read too: a word on it is found in any case, as a whole word, a phrase as well; a
// short word glued by a hyphen to the word before it ("n-qq") is part of that word, one with a hyphen after it is not.
func TestPushDenylist(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ZMINA_PUBLIC_DENYLIST", filepath.Join(home, "missing"))

	list := filepath.Join(home, "push-denylist")
	if err := os.WriteFile(list, []byte("Zorro\n\n  qq  \nfoo bar\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("ZMINA_PUSH_DENYLIST", list)

	rules, err := banned(home, "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	if len(rules) != 3 {
		t.Fatalf("rules = %d, want 3", len(rules))
	}

	for line, want := range map[string]int{
		"Zorro 12:40: the list":     1,
		"zorro's phone":             1,
		"ZORRO":                     1,
		"zorrox and xzorro":         0,
		"up to the n-qq message":    0,
		"the 4-qq line":             0,
		"qq-dev is up":              1,
		"-qq at the start":          1,
		"a qq here":                 1,
		"QQ in capitals":            1,
		"n-qq, then qq":             1,
		"a foo bar b":               1,
		"foo  bar, foobar, foo-bar": 0,
	} {
		if hits := check(rules, "fixture:1", line); len(hits) != want {
			t.Errorf("%q: %d hits, want %d: %v", line, len(hits), want, hits)
		}
	}

	// No list (CI, another machine): nothing of it is checked.
	t.Setenv("ZMINA_PUSH_DENYLIST", filepath.Join(home, "missing"))

	if rules, err = banned(home, "HEAD"); err != nil || len(rules) != 0 {
		t.Fatalf("rules = %d, %v; want none", len(rules), err)
	}
}

// A rule's hint only skips lines its pattern does not take: the check says the same with hints and without, a word
// written with the long s or the Kelvin sign is still found, and a word not all ASCII has no hint and is found in any
// case.
func TestHintsSkipOnlyWhatNoRuleTakes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ZMINA_PUBLIC_DENYLIST", filepath.Join(home, "missing"))

	list := filepath.Join(home, "push-denylist")
	if err := os.WriteFile(list, []byte("Kask\nsesame\nqq\n\u043a\u043b\u044e\u0447\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("ZMINA_PUSH_DENYLIST", list)

	rules, err := banned(home, "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	whole := make([]rule, len(rules))
	for i, r := range rules {
		r.hint = ""
		whole[i] = r
	}

	for line, want := range map[string]int{
		"a kask here":           1,
		"a \u212aas\u212a here": 1,
		"open \u017fe\u017fame": 1,
		"QQ and n-qq":           1,
		"the \u041a\u041b\u042e\u0427 in capitals": 1,
		"nothing named, \u2014 a dash":             0,
		"kas k, sesam e, q q":                      0,
		"invalid \xff\xfe utf-8 then sesame":       1,
	} {
		got, all := check(rules, "fixture:1", line), check(whole, "fixture:1", line)
		if strings.Join(got, ";") != strings.Join(all, ";") {
			t.Errorf("%q: %v with hints, %v without", line, got, all)
		}

		if len(got) != want {
			t.Errorf("%q: %d hits, want %d: %v", line, len(got), want, got)
		}
	}
}

// A git that does not answer fails the call at its deadline instead of holding the check.
func TestGitEndsWhenItDoesNotAnswer(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	keep := gitTimeout
	gitTimeout = 150 * time.Millisecond

	t.Cleanup(func() { gitTimeout = keep })

	start := time.Now()
	_, err := git("rev-list", "HEAD")

	if err == nil || !strings.Contains(err.Error(), "no answer in 150ms") {
		t.Fatalf("err = %v, want the deadline", err)
	}

	if time.Since(start) > 5*time.Second {
		t.Fatalf("the call took %s", time.Since(start))
	}
}

// A host named like an HTML element: the element in markup, Go strings and the CSS selectors the pre-push hook
// blanks is not the name; every other use still is, as in the hook.
func TestAnElementUsedAsMarkupIsNotTheName(t *testing.T) {
	home := writeHome(t, "Host td\n  HostName localhost\n")

	rules, err := banned(home, "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	for _, line := range []string{`<td class="dv">Do</td>`, `"<td>%s</td>"`, `td { text-align: left; }`,
		`.kicker, .tag, td {`, `table.dt.do td { color: red; }`, `tr > td>`, `case "td", "tr":`} {
		if hits := check(rules, "fixture:1", untag(line)); len(hits) != 0 {
			t.Errorf("%q: the element taken as the name: %v", line, hits)
		}
	}

	for _, line := range []string{"ssh td", "the td crew", "td-dev", "td.dv { color: red; }", "td:last-child {",
		"<tdx>td"} {
		if hits := check(rules, "fixture:2", untag(line)); len(hits) != 1 {
			t.Errorf("%q: the name let through: %v", line, hits)
		}
	}
}

// One index checks line after line as the scan does: a rule is looked at for a line that holds its hint, wherever
// in the line, and never for a line after it that does not; hints that share their first four letters, and short
// ones, each stand for their own rule.
func TestIndexAcrossLines(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ZMINA_PUBLIC_DENYLIST", filepath.Join(home, "missing"))

	list := filepath.Join(home, "push-denylist")
	if err := os.WriteFile(list, []byte("sesame\nsesamoid\nsesa\nqq\nzed\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("ZMINA_PUSH_DENYLIST", list)

	rules, err := banned(home, "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	whole := make([]rule, len(rules))
	for i, r := range rules {
		r.hint = ""
		whole[i] = r
	}

	x := newIndex(rules)

	for _, line := range []string{
		"open sesame", "a sesamoid bone", "nothing here", "SESA", "sesa", "sesam", "", "qq", "zed and sesame",
		"a b", "sesamoid sesame sesa qq zed", "Zed", "nothing again", "ends in sesamoi", "ſeſame",
	} {
		got, all := x.check("fixture:1", line), check(whole, "fixture:1", line)
		if strings.Join(got, ";") != strings.Join(all, ";") {
			t.Errorf("%q: %v by the index, %v by every rule", line, got, all)
		}
	}
}

// The scan reads every unpushed commit with one git process, not two a commit: hundreds unpushed took most of a
// minute. It still finds a name in a message, in an added line, and in a line a merge's conflict resolution adds.
func TestScanIsOneGitCall(t *testing.T) {
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}

	repo := t.TempDir()
	t.Chdir(repo)

	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL": filepath.Join(repo, "no-config"), "GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME": "alex", "GIT_AUTHOR_EMAIL": "alex@example.com",
		"GIT_COMMITTER_NAME": "alex", "GIT_COMMITTER_EMAIL": "alex@example.com",
	} {
		t.Setenv(k, v)
	}

	run := func(args ...string) string {
		t.Helper()

		out, err := exec.Command(realGit, args...).CombinedOutput()
		if err != nil && args[0] != "merge" {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}

		return strings.TrimSpace(string(out))
	}
	write := func(name, text string) {
		t.Helper()

		if err := os.WriteFile(filepath.Join(repo, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	run("init", "-q", "-b", "main")
	write("a.txt", "one\n")
	run("add", ".")
	run("commit", "-q", "-m", "base")
	base := run("rev-parse", "HEAD")

	run("checkout", "-q", "-b", "side")
	write("a.txt", "side\n")
	run("commit", "-q", "-am", "side")
	run("checkout", "-q", "main")
	write("a.txt", "main\n")
	write("b.txt", "plain\nzorro here\n")
	run("add", ".")
	run("commit", "-q", "-m", "add b\n\nfor zorro")
	run("merge", "-q", "side")
	write("a.txt", "Zorro resolved\n")
	run("commit", "-q", "-am", "merge side")

	home := t.TempDir()
	t.Setenv("ZMINA_PUBLIC_DENYLIST", filepath.Join(home, "missing"))

	list := filepath.Join(home, "push-denylist")
	if err := os.WriteFile(list, []byte("zorro\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("ZMINA_PUSH_DENYLIST", list)

	rules, err := banned(home, base)
	if err != nil {
		t.Fatal(err)
	}

	bin, calls := t.TempDir(), filepath.Join(home, "calls")
	shim := "#!/bin/sh\necho x >>'" + calls + "'\nexec '" + realGit + "' \"$@\"\n"

	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(shim), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	got, err := scan(base, rules)
	if err != nil {
		t.Fatal(err)
	}

	add, merge := short(run("rev-parse", "main~1")), short(run("rev-parse", "main"))
	want := []string{
		add + " message:3: push denylist word zorro",
		add + " b.txt:2: push denylist word zorro",
		merge + " a.txt:1: push denylist word zorro",
	}

	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("findings:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	raw, _ := os.ReadFile(calls)
	if n := strings.Count(string(raw), "x"); n != 1 {
		t.Errorf("the scan ran git %d times, want once", n)
	}
}

// attributionRepo is a temp repository with a main branch of one commit and git's own identity and config out of
// the way, as the scan reads it from the working directory. run is git in it; commit adds a commit with a message.
func attributionRepo(t *testing.T) (run func(args ...string) string, commit func(msg string) string) {
	t.Helper()

	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}

	repo := t.TempDir()
	t.Chdir(repo)

	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL": filepath.Join(repo, "no-config"), "GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME": "alex", "GIT_AUTHOR_EMAIL": "alex@example.com",
		"GIT_COMMITTER_NAME": "alex", "GIT_COMMITTER_EMAIL": "alex@example.com",
	} {
		t.Setenv(k, v)
	}

	run = func(args ...string) string {
		t.Helper()

		out, err := exec.Command(realGit, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}

		return strings.TrimSpace(string(out))
	}
	commit = func(msg string) string {
		t.Helper()

		run("commit", "-q", "--allow-empty", "-m", msg)

		return run("rev-parse", "HEAD")
	}

	run("init", "-q", "-b", "main")

	return run, commit
}

// A commit message in the unpushed range that credits an AI assistant fails the check, naming the commit and the
// line; the fixtures are commits of a temp repository made here, so this file holds no message of its own.
func TestAttributionLinesFail(t *testing.T) {
	_, commit := attributionRepo(t)
	base := commit("base")

	for _, c := range []struct{ kind, line string }{
		{"co-author trailer", "Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"},
		{"co-author trailer", "co-authored-by: Some Helper <noreply@anthropic.com>"},
		{"co-author trailer", "Co-authored-by: Copilot <copilot@users.noreply.github.com>"},
		{"co-author trailer", "Co-Authored-By: ChatGPT <noreply@openai.com>"},
		{"co-author trailer", "Co-Authored-By: Codex <codex@example.com>"},
		{"co-author trailer", "Co-Authored-By: Gemini CLI <gemini@example.com>"},
		{"co-author trailer", "Co-Authored-By: cursoragent <cursoragent@cursor.com>"},
		{"generated-with line", "\U0001F916 Generated with [Claude Code](https://claude.com/claude-code)"},
		{"generated-with line", "Generated with Claude"},
		{"generated-with line", "generated with claude code"},
		{"generated-with line", "Made with Claude"},
		{"session trailer", "Claude-Session: https://claude.ai/code/session_abc123"},
		{"session trailer", "claude-code-session-id: 8f2a"},
		{"session trailer", "Codex-Session: abc"},
		{"session trailer", "Session-Url: https://example.com/code/session_abc123"},
	} {
		sha := commit("Fix the parser\n\nA body line.\n\n" + c.line)

		got, err := scan(base, nil)
		if err != nil {
			t.Fatal(err)
		}

		want := short(sha) + " message:5: " + attributionFinding + " (" + c.kind + "): " + c.line
		if len(got) != 1 || got[0] != want {
			t.Errorf("%q:\n%s\nwant:\n%s", c.line, strings.Join(got, "\n"), want)
		}

		// Each fixture is judged alone: the next commit is the only one in the range.
		base = sha
	}
}

// A line of a message that only talks of an assistant, and a human's Co-Authored-By, are no attribution.
func TestAttributionProseAndHumansPass(t *testing.T) {
	_, commit := attributionRepo(t)
	base := commit("base")

	for _, msg := range []string{
		"fix the claude runtime adapter",
		"Raise the Claude Code release zmina was tried with to 2.1.345\n\nThe codex and gemini adapters read it too.",
		"Merge zmina-cli: claude Claude Code 2.1.345 is newer than the newest this zmina was tried with",
		"Add a codex-cli probe\n\ncodex-cli: reads the transcript\nclaude: reads the screen",
		"Co-Authored-By: Sam Rivera <sam@example.com>",
		"Fix it\n\nCo-authored-by: Claudette Moreau <claudette@example.org>\nSigned-off-by: Alex <alex@example.com>",
		"Explain how a model generated with a temperature of 0 answers",
		"Session: kept in the ledger\n\nthe session link is never stored",
	} {
		commit(msg)
	}

	got, err := scan(base, nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("scan = %v, %v; want no findings", got, err)
	}
}

// Only the unpushed range is judged: a pushed commit (at or before the base) that carries a line is left alone,
// and so is a clean one after it, while the next unpushed one with a line fails.
func TestAttributionOnlyInRange(t *testing.T) {
	_, commit := attributionRepo(t)
	commit("old work\n\nCo-Authored-By: Claude Opus <noreply@anthropic.com>\nClaude-Session: https://claude.ai/code/session_1")
	base := commit("pushed work\n\nGenerated with Claude Code")
	commit("new work, no credit")

	got, err := scan(base, nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("scan = %v, %v; want no findings", got, err)
	}

	sha := commit("later work\n\nMade with Claude")

	got, err = scan(base, nil)
	if err != nil {
		t.Fatal(err)
	}

	want := short(sha) + " message:3: " + attributionFinding + " (generated-with line): Made with Claude"
	if len(got) != 1 || got[0] != want {
		t.Fatalf("scan = %v, want [%s]", got, want)
	}
}

// The summary says what to do: a finding of an attribution line is counted apart from the names and tells to reword
// the commit, a name finding keeps its own line, and a run of both prints both.
func TestSummaryTellsWhatToDo(t *testing.T) {
	credit := "abc1234 message:3: " + attributionFinding + " (co-author trailer): Co-Authored-By: Claude <noreply@anthropic.com>"
	name := "abc1234 a.txt:1: crew name zorro"

	got := strings.Join(summary([]string{credit, credit}, "def5678"), "\n")
	for _, want := range []string{"2 commit message lines in def5678..HEAD", "reword the commit and drop the line",
		"git commit --amend", "git rebase -i"} {
		if !strings.Contains(got, want) {
			t.Errorf("summary lacks %q:\n%s", want, got)
		}
	}

	if strings.Contains(got, "neutral names") {
		t.Errorf("names advice for attribution lines only:\n%s", got)
	}

	got = strings.Join(summary([]string{name}, "def5678"), "\n")
	if !strings.Contains(got, "1 findings in def5678..HEAD: use neutral names") || strings.Contains(got, "reword") {
		t.Errorf("name finding summary:\n%s", got)
	}

	if got = strings.Join(summary([]string{name, credit, name}, "def5678"), "\n"); !strings.Contains(got, "2 findings") ||
		!strings.Contains(got, "1 commit message lines") {
		t.Errorf("both kinds:\n%s", got)
	}
}

// A commit whose full sha the known list holds is skipped by the attribution rule; another with the same message is
// not, and a listed commit is still checked for names.
func TestAttributionKnownCommitIsSkipped(t *testing.T) {
	_, commit := attributionRepo(t)
	base := commit("base")
	msg := "Fix the parser\n\nCo-Authored-By: Claude <noreply@anthropic.com>\n\nzorro"
	listed, unlisted := commit(msg), commit(msg)

	keep := attributionKnown

	t.Cleanup(func() { attributionKnown = keep })

	attributionKnown = shaSet("# landed before the rule\n\n  " + listed + "  \n")

	home := t.TempDir()
	t.Setenv("ZMINA_PUBLIC_DENYLIST", filepath.Join(home, "missing"))

	list := filepath.Join(home, "push-denylist")
	if err := os.WriteFile(list, []byte("zorro\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("ZMINA_PUSH_DENYLIST", list)

	rules, err := banned(home, base)
	if err != nil {
		t.Fatal(err)
	}

	got, err := scan(base, rules)
	if err != nil {
		t.Fatal(err)
	}

	want := []string{
		short(listed) + " message:5: push denylist word zorro",
		short(unlisted) + " message:3: " + attributionFinding + " (co-author trailer): Co-Authored-By: Claude <noreply@anthropic.com>",
		short(unlisted) + " message:5: push denylist word zorro",
	}

	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("findings:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// A short sha does not list a commit.
	attributionKnown = shaSet(short(listed))

	if got, err = scan(base, nil); err != nil || len(got) != 2 {
		t.Errorf("a short sha listed a commit: %v, %v", got, err)
	}
}

// The committed list is full shas only, each once: a typo or a short sha would skip nothing, or the wrong commit.
func TestAttributionKnownListIsFullShas(t *testing.T) {
	full := regexp.MustCompile(`^[0-9a-f]{40}$`)
	seen := map[string]bool{}

	for _, line := range strings.Split(attributionKnownFile, "\n") {
		if line = strings.TrimSpace(line); line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		if !full.MatchString(line) {
			t.Errorf("%q is not a full lower-case sha", line)
		}

		if seen[line] {
			t.Errorf("%s is listed twice", line)
		}

		seen[line] = true
	}

	if len(seen) == 0 {
		t.Error("the list holds no sha")
	}
}
