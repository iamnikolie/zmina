package cmd

import "github.com/iamnikolie/zmina/internal/cli"

// The readers as the golden tests call them: by the embedded table, as a crew with no screen-rules.yaml reads. Production code
// builds a screenReader from its shift's table and never calls these.

func compactScreen(text string, n int) string { return cli.ScreenReader{}.CompactScreen(text, n) }

func footerAt(lines []string) int { return cli.ScreenReader{}.FooterAt(lines) }

func activeDialog(screen, question string) ([]cli.DialogOption, bool) {
	return cli.ScreenReader{}.ActiveDialog(screen, question)
}

func dialogLines(screen string) []string { return cli.ScreenReader{}.DialogLines(screen) }

func onScreen(screen, want string, options ...string) bool {
	return cli.ScreenReader{}.OnScreen(screen, want, options...)
}
