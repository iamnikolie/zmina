package space

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
)

// Finding is one secret the scan found: the rule that matched and the line it is on, never the text it matched.
type Finding struct {
	Rule string `json:"rule"`
	Line int    `json:"line"`
}

func (f Finding) String() string { return fmt.Sprintf("line %d: %s", f.Line, f.Rule) }

// The rules. The space's own, not the lessons' scanner: a shared file may hold emails, addresses and long hashes (a
// CSV of hosts, a list of checksums); what it may not hold is a key, a token or a password. Patterns cannot promise
// that none slips through.
var tokenRules = []struct {
	name string
	re   *regexp.Regexp
}{
	{"private key", regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----|PuTTY-User-Key-File-\d+:`)},
	{"aws key", regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)},
	{"github token", regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{36,}|\bgithub_pat_[A-Za-z0-9_]{20,}`)},
	{"gitlab token", regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}`)},
	{"anthropic key", regexp.MustCompile(`(?:^|[^A-Za-z0-9-])sk-ant-[A-Za-z0-9_-]{20,}`)},
	{"openai key", regexp.MustCompile(`(?:^|[^A-Za-z0-9-])sk-(?:proj-|svcacct-)?[A-Za-z0-9_-]{20,}`)},
	{"slack token", regexp.MustCompile(`\bxox[abeprs]-[A-Za-z0-9-]{10,}`)},
	{"stripe key", regexp.MustCompile(`\b[sr]k_(?:live|test)_[A-Za-z0-9]{16,}`)},
	{"telegram bot token", regexp.MustCompile(`\b\d{8,10}:AA[A-Za-z0-9_-]{33}\b`)},
	{"google key", regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}`)},
	{"npm token", regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}\b`)},
	{"jwt", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`)},
	{"url credentials", regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^\s/:@]+:[^\s/@]+@`)},
}

// assignRe is a name that says it holds a secret, then '=' or ':' (or ':=' or '=>'), then where its value starts.
var assignRe = regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9_])[A-Za-z0-9_.-]*(?:password|passwd|secret|token|api[_-]?key)[A-Za-z0-9_-]*["']?[ \t]*(?::=|=>|=|:)[ \t]*`)

// minValue is the shortest value an assignment's secret is taken to be.
const minValue = 8

// Scan is what the scan finds in data: a private key's header, a known provider's token, or a password, secret,
// token or API key given a value. Each line is reported once, by the first rule that matches it. It looks at the bytes
// as they are, text or not.
func Scan(data []byte) []Finding {
	var out []Finding

	for i, line := range bytes.Split(data, []byte{'\n'}) {
		if rule := scanLine(line); rule != "" {
			out = append(out, Finding{Rule: rule, Line: i + 1})
		}
	}

	return out
}

func scanLine(line []byte) string {
	for _, r := range tokenRules {
		if r.re.Match(line) {
			return r.name
		}
	}

	for _, m := range assignRe.FindAllIndex(line, -1) {
		if secretValue(line[m[1]:]) {
			return "password, secret or token assignment"
		}
	}

	return ""
}

// secretValue reports whether rest starts with a value that looks like a secret's: at least minValue characters; not
// a number, not code (a call, a dotted name) and not a placeholder. A quoted value is read through its closing quote
// (a backslash escapes the next character), spaces and all: a passphrase is a secret too; one the line does not close
// runs to the line's end. An unquoted one ends where a word does, and must end there.
func secretValue(rest []byte) bool {
	if len(rest) > 0 && (rest[0] == '"' || rest[0] == '\'' || rest[0] == '`') {
		v := quoted(rest[1:], rest[0])

		return len(v) >= minValue && !digits(v) && !placeholder(v)
	}

	n := 0
	for n < len(rest) && !stop(rest[n]) {
		n++
	}

	// What follows the value must end a word: a call, an index or an operator makes it code.
	if n < len(rest) && !strings.ContainsRune(" \t\r,;#", rune(rest[n])) {
		return false
	}

	v := string(rest[:n])

	return len(v) >= minValue && !digits(v) && !dottedName.MatchString(v) && !placeholder(v)
}

// quoted is the text up to the closing quote q, escapes taken out; without one, the rest of the line.
func quoted(rest []byte, q byte) string {
	var b strings.Builder

	for i := 0; i < len(rest); i++ {
		switch c := rest[i]; {
		case c == q:
			return b.String()
		case c == '\\' && q != '`' && i+1 < len(rest):
			i++
			b.WriteByte(rest[i])
		case c == '\r':
		default:
			b.WriteByte(c)
		}
	}

	return b.String()
}

// stop is a character an unquoted value does not hold.
func stop(c byte) bool {
	return c <= ' ' || strings.IndexByte("\"'`,;(){}[]<>=", c) >= 0
}

var dottedName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)+$`)

func digits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}

	return true
}

// placeholder reports whether v stands for a value rather than being one: a variable, a mask, a word of the docs.
func placeholder(v string) bool {
	if strings.ContainsAny(v[:1], "$%*<{") || strings.Trim(v, "xX*.-_ ") == "" {
		return true
	}

	switch strings.ToLower(v) {
	case "redacted", "required", "optional", "example", "undefined", "password", "placeholder":
		return true
	}

	return false
}
