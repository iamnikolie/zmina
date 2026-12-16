package cmd

import "github.com/iamnikolie/zmina/internal/screenview"

// The readers as the golden tests call them: by the embedded table, as a crew with no screen-rules.yaml reads. Production code
// builds a screenReader from its shift's table and never calls these.

func compactScreen(text string, n int) string { return screenview.Reader{}.CompactScreen(text, n) }

func footerAt(lines []string) int { return screenview.Reader{}.FooterAt(lines) }

func activeDialog(screen, question string) ([]screenview.DialogOption, bool) {
	return screenview.Reader{}.ActiveDialog(screen, question)
}

func dialogLines(screen string) []string { return screenview.Reader{}.DialogLines(screen) }

func onScreen(screen, want string, options ...string) bool {
	return screenview.Reader{}.OnScreen(screen, want, options...)
}
