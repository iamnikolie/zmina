package main

import (
	"os"
	"path/filepath"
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
