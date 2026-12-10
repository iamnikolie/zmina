// Package txt holds the small text helpers every part of zmina writes its lines with: a count's plural, a cut with an
// ellipsis, an age as 5m / 3h / 2d, a short commit or sum, a dash for nothing. No crew, no state, no clock.
package txt

import (
	"fmt"
	"strings"
	"time"
)

// Plural is one when n is 1, else many.
func Plural(n int, one, many string) string {
	if n == 1 {
		return one
	}

	return many
}

// Clip cuts s to at most n runes, an ellipsis marking the cut.
func Clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}

	return string(r[:n-1]) + "…"
}

// ClipRunes cuts s to at most n runes, an ellipsis marking the cut.
func ClipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}

	return strings.TrimSpace(string(r[:n-1])) + "…"
}

// Age is a duration as a short age: minutes under an hour, hours under two days, else days.
func Age(d time.Duration) string {
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

// OrNone is s, or "none" when it is empty.
func OrNone(s string) string {
	if s == "" {
		return "none"
	}

	return s
}

// Or is a, or b when a is empty or only spaces.
func Or(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}

	return b
}

// Short12 is the first 12 characters of a sum or commit.
func Short12(sum string) string {
	if len(sum) > 12 {
		return sum[:12]
	}

	return sum
}

// ShortSHA is the first 7 characters of a commit.
func ShortSHA(s string) string {
	if len(s) > 7 {
		return s[:7]
	}

	return s
}

// Dash is s, or "-" when it is empty.
func Dash(s string) string {
	if s == "" {
		return "-"
	}

	return s
}

// QuoteArg quotes a value for a shell command line: in single quotes, a single quote inside written as '"'"'.
func QuoteArg(v string) string { return "'" + strings.ReplaceAll(v, "'", "'\"'\"'") + "'" }

// Days is a whole number of days, as "7 days".
func Days(d time.Duration) string { return fmt.Sprintf("%d days", int(d/(24*time.Hour))) }

// IfEmpty is v, or fallback when v is empty (a v of spaces is kept; Or treats it as empty).
func IfEmpty(v, fallback string) string {
	if v == "" {
		return fallback
	}

	return v
}

// IfSet is prefix and s, or nothing when s is empty.
func IfSet(prefix, s string) string {
	if s == "" {
		return ""
	}

	return prefix + s
}
