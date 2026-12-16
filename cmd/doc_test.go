package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/doc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDocSaveShowLogDiff(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	t.Setenv("ZMINA_ROLE", "dev")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "sess-1")

	out, _, err := zm(t, file, "task", "new", "dev", "write the plan")
	require.NoError(t, err)
	require.Contains(t, out, "T-1")

	out, _, err = zm(t, file, "doc", "save", "acme-plan", "--file", writeMD(t, "# Plan for acme\n\nfirst\n"))
	require.NoError(t, err)
	assert.Contains(t, out, "acme-plan r1 ")
	assert.Contains(t, out, "/doc/crew/acme-plan", "the cockpit page of the crew named by --crew")

	_, _, err = zm(t, file, "doc", "save", "acme-plan", "--file", writeMD(t, "# Plan for acme\n\nsecond\n"))
	require.ErrorContains(t, err, "--base")

	show, _, err := zm(t, file, "doc", "show", "acme-plan")
	require.NoError(t, err)
	assert.Contains(t, show, "acme-plan r1 ")
	assert.Contains(t, show, "dev · T-1", "the role's one active task is the revision's")
	assert.Contains(t, show, "first\n")

	r1, err := doc.Store{Dir: crew.Layout{Dir: filepath.Dir(file)}.Docs()}.Head("acme-plan")
	require.NoError(t, err)
	assert.Equal(t, "sess-1", r1.Session)

	out, _, err = zm(t, file, "doc", "save", "acme-plan", "--base", r1.Short(), "--note", "second pass",
		"--file", writeMD(t, "# Plan for acme\n\nsecond\n"))
	require.NoError(t, err)
	assert.Contains(t, out, "acme-plan r2 ")

	out, _, err = zm(t, file, "doc", "save", "acme-plan", "--base", "2", "--file", writeMD(t, "# Plan for acme\n\nsecond\n"))
	require.NoError(t, err)
	assert.Contains(t, out, "unchanged")

	raw, _, err := zm(t, file, "doc", "show", "acme-plan", "--rev", "1", "--raw")
	require.NoError(t, err)
	assert.Equal(t, "# Plan for acme\n\nfirst\n", raw)

	log, _, err := zm(t, file, "doc", "log", "acme-plan")
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(log), "\n")
	require.Len(t, lines, 2)
	assert.True(t, strings.HasPrefix(lines[0], "r2 "))
	assert.Contains(t, lines[0], "second pass")

	diff, _, err := zm(t, file, "doc", "diff", "acme-plan")
	require.NoError(t, err)
	assert.Contains(t, diff, "-first")
	assert.Contains(t, diff, "+second")

	ls, _, err := zm(t, file, "doc", "ls")
	require.NoError(t, err)
	assert.Contains(t, ls, "acme-plan")
	assert.Contains(t, ls, "unread")

	_, _, err = zm(t, file, "doc", "seen", "acme-plan")
	require.NoError(t, err)

	ls, _, err = zm(t, file, "doc", "ls", "--task", "T-1")
	require.NoError(t, err)
	assert.Contains(t, ls, " read ")

	ls, _, err = zm(t, file, "doc", "ls", "--task", "T-9")
	require.NoError(t, err)
	assert.Empty(t, ls)

	html, _, err := zm(t, file, "doc", "pdf", "acme-plan", "--html", "-o", filepath.Join(t.TempDir(), "p.html"))
	require.NoError(t, err)

	page, err := os.ReadFile(strings.TrimSpace(html))
	require.NoError(t, err)
	assert.Contains(t, string(page), "<p>second</p>")
}

func writeMD(t *testing.T, text string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "doc.md")
	require.NoError(t, os.WriteFile(p, []byte(text), 0o600))

	return p
}
